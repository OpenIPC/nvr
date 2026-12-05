package switchdrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/nvr/backend/internal/domain"
)

// OpenWrt — коммутатор под управлением OpenWrt.
//
// Такой коммутатор — обычный Linux с DSA-драйвером: порты видны как
// сетевые интерфейсы lan1…lanN, состояние линка и скорость лежат в
// /sys/class/net, счётчики — в /proc/net/dev, таблица MAC — в FDB моста.
// Никакого специального протокола не нужно, поэтому поддержка сводится к
// одной SSH-сессии на опрос.
//
// Проверено на XikeStor SKS8300-8X (Realtek RTL9303, OpenWrt 25.12.6):
// восемь портов 10G, порты объединены в мост switch.
type OpenWrt struct{}

// Kind — вид коммутатора.
func (d *OpenWrt) Kind() domain.SwitchKind { return domain.SwitchKindOpenWrt }

// sshTimeout — предел на всю операцию опроса.
//
// Даже если устройство ответило, команды могут подвиснуть: коммутатор —
// слабый процессор, и занятая сессия упирается в лимит процессов. Пять
// секунд хватает на всё, что мы спрашиваем.
const sshTimeout = 5 * time.Second

// runScript — одна команда на весь опрос.
//
// Одна сессия вместо пяти: каждая установка SSH-соединения на таком
// устройстве занимает сотни миллисекунд, а опрос идёт раз в минуту с
// каждого коммутатора.
//
// Разделители «@@» — чтобы разбор не зависел от формата вывода: секции
// размечаются на устройстве, а не угадываются по тексту.
const runScript = `echo '@@board'; ubus call system board 2>/dev/null
echo '@@release'; cat /etc/openwrt_release 2>/dev/null
echo '@@uptime'; cat /proc/uptime 2>/dev/null
echo '@@mac'; cat /sys/class/net/switch/address 2>/dev/null || cat /sys/class/net/br-lan/address 2>/dev/null
echo '@@ports'
for p in /sys/class/net/lan*; do
  n=${p##*/}
  c=$(cat $p/carrier 2>/dev/null || echo 0)
  s=$(cat $p/speed 2>/dev/null || echo -1)
  echo "$n $c $s"
done
echo '@@stats'
grep -E '^\s*(lan[0-9]+|switch)\s*:' /proc/net/dev 2>/dev/null
echo '@@fdb'
for br in $(brctl show 2>/dev/null | awk 'NR==2{print $1}'); do
  brctl showmacs "$br" 2>/dev/null
done
`

// probe проверяет, что устройство — OpenWrt с SSH.
func (d *OpenWrt) probe(ctx context.Context, t Target) error {
	out, err := d.exec(ctx, t, "cat /etc/openwrt_release 2>/dev/null")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "OpenWrt") {
		return ErrUnsupported
	}
	return nil
}

// Poll читает состояние портов.
func (d *OpenWrt) Poll(ctx context.Context, t Target) (*Snapshot, error) {
	out, err := d.exec(ctx, t, runScript)
	if err != nil {
		return nil, err
	}

	sections := splitSections(out)
	if _, ok := sections["ports"]; !ok {
		return nil, errors.New("устройство не вернуло список портов")
	}

	snap := &Snapshot{Detail: map[string]any{"driver": "openwrt"}}

	// Модель и версия прошивки: имя модели приходит из ubus, версия — из
	// /etc/openwrt_release. Оба источника необязательные: на сборке без
	// ubus модель заменяется именем хоста.
	var board struct {
		Hostname string `json:"hostname"`
		Model    string `json:"model"`
		System   string `json:"system"`
	}
	if raw := sections["board"]; raw != "" {
		if json.Unmarshal([]byte(raw), &board) == nil {
			snap.Model = strings.TrimSpace(board.Model)
			if snap.Model == "" {
				snap.Model = board.Hostname
			}
			if board.System != "" {
				snap.Detail["system"] = board.System
			}
			if board.Hostname != "" {
				snap.Detail["hostname"] = board.Hostname
			}
		}
	}
	if raw := sections["release"]; raw != "" {
		for _, line := range strings.Split(raw, "\n") {
			if v, ok := strings.CutPrefix(line, "DISTRIB_DESCRIPTION="); ok {
				snap.Firmware = strings.Trim(strings.TrimSpace(v), "'")
			}
			if v, ok := strings.CutPrefix(line, "DISTRIB_RELEASE="); ok && snap.Firmware == "" {
				snap.Firmware = "OpenWrt " + strings.Trim(strings.TrimSpace(v), "'")
			}
		}
	}
	if raw := sections["mac"]; raw != "" {
		if mac := normalizeMAC(raw); mac != "" {
			snap.MAC = strings.ToUpper(mac[:2] + ":" + mac[2:4] + ":" + mac[4:6] + ":" +
				mac[6:8] + ":" + mac[8:10] + ":" + mac[10:12])
		}
	}
	if raw := sections["uptime"]; raw != "" {
		if f := strings.Fields(raw); len(f) > 0 {
			if secs, err := strconv.ParseFloat(f[0], 64); err == nil {
				snap.Uptime = time.Duration(secs * float64(time.Second))
			}
		}
	}

	snap.Ports = parseOpenWrtPorts(sections["ports"], sections["stats"])
	if len(snap.Ports) == 0 {
		return nil, errors.New("ни одного порта не найдено")
	}
	snap.Detail["port_count"] = len(snap.Ports)
	return snap, nil
}

// parseOpenWrtPorts собирает порты из строк «lanN carrier speed» и
// счётчиков /proc/net/dev.
func parseOpenWrtPorts(portSection, statsSection string) []Port {
	stats := parseProcNetDev(statsSection)
	ports := make([]Port, 0, 8)

	for _, line := range strings.Split(strings.TrimSpace(portSection), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		name := f[0]
		number, ok := portNumberFromName(name)
		if !ok {
			continue
		}
		carrier, _ := strconv.Atoi(f[1])
		speed, _ := strconv.Atoi(f[2])
		if speed < 0 {
			// -1 означает «линка нет»: так ядро сообщает скорость
			// выключенного интерфейса. Ноль, чтобы интерфейс не рисовал
			// «-1 Мбит/с».
			speed = 0
		}
		p := Port{
			Number:    number,
			Name:      name,
			Enabled:   true,
			LinkUp:    carrier == 1,
			SpeedMbps: speed,
		}
		if st, ok := stats[name]; ok {
			p.RxBytes, p.TxBytes = st[0], st[1]
		}
		ports = append(ports, p)
	}

	sort.Slice(ports, func(i, j int) bool { return ports[i].Number < ports[j].Number })
	return ports
}

// portNumberFromName вытаскивает номер из имени интерфейса (lan5 → 5).
func portNumberFromName(name string) (int, bool) {
	idx := strings.IndexAny(name, "0123456789")
	if idx <= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(name[idx:])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// parseProcNetDev разбирает /proc/net/dev: имя → (принято, передано) байт.
func parseProcNetDev(section string) map[string][2]uint64 {
	out := make(map[string][2]uint64, 16)
	for _, line := range strings.Split(section, "\n") {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out[strings.TrimSpace(name)] = [2]uint64{rx, tx}
	}
	return out
}

// MacTable читает FDB моста.
//
// Отдельный запрос, а не часть опроса: таблица нужна только при открытии
// карточки и при поиске привязок, а тянется она дольше состояния портов.
func (d *OpenWrt) MacTable(ctx context.Context, t Target) ([]MacEntry, error) {
	out, err := d.exec(ctx, t, runScript)
	if err != nil {
		return nil, err
	}
	sections := splitSections(out)
	return parseBrctlShowmacs(sections["fdb"]), nil
}

// parseBrctlShowmacs разбирает вывод `brctl showmacs`.
//
// Формат: «  1  00:12:34:9d:39:8b  no  25.65» — порт, адрес, локальный ли,
// время до старения. Заголовок и строки-разделители пропускаются: их вид
// зависит от версии busybox.
func parseBrctlShowmacs(section string) []MacEntry {
	entries := make([]MacEntry, 0, 64)
	seen := make(map[string]bool, 64)

	for _, line := range strings.Split(section, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		port, err := strconv.Atoi(f[0])
		if err != nil || port <= 0 {
			continue
		}
		mac := normalizeMAC(f[1])
		if mac == "" {
			continue
		}
		// Локальные адреса — это адреса самого моста и его портов. Они не
		// помогают привязать камеру, а в списке занимают место.
		if len(f) > 2 && strings.EqualFold(f[2], "yes") {
			continue
		}
		if seen[mac] {
			continue
		}
		seen[mac] = true
		entries = append(entries, MacEntry{MAC: mac, Port: port})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Port != entries[j].Port {
			return entries[i].Port < entries[j].Port
		}
		return entries[i].MAC < entries[j].MAC
	})
	return entries
}

// exec выполняет команду на устройстве по SSH.
func (d *OpenWrt) exec(ctx context.Context, t Target, cmd string) (string, error) {
	host := hostOnly(t.IP)
	if host == "" {
		return "", errors.New("не указан адрес коммутатора")
	}
	user := t.Username
	if user == "" {
		user = "root"
	}
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = sshTimeout
	}

	cfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{
			ssh.Password(t.Password),
			// Часть прошивок отвечает keyboard-interactive вместо password:
			// пароль уходит тем же ответом, что и в обычном запросе.
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = t.Password
				}
				return answers, nil
			}),
		},
		// Ключ хоста не проверяем: коммутаторы в локальной сети, а
		// отпечаток меняется при каждой перепрошивке. Проверка здесь
		// защищала бы от подмены устройства в той же подсети — сценарий,
		// который для этих сетей не рассматривается, — и ломала бы
		// работу после обновления прошивки.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec
		Timeout:         timeout,
	}

	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, "22"))
	if err != nil {
		return "", fmt.Errorf("SSH %s: %w", host, err)
	}
	defer conn.Close()

	// Предел на всю сессию: соединение может установиться, а команда —
	// зависнуть на занятом устройстве.
	deadline := time.Now().Add(timeout)
	_ = conn.SetDeadline(deadline)

	clientConn, chans, reqs, err := ssh.NewClientConn(conn, net.JoinHostPort(host, "22"), cfg)
	if err != nil {
		return "", fmt.Errorf("SSH %s: %w", host, err)
	}
	client := ssh.NewClient(clientConn, chans, reqs)
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("SSH-сессия: %w", err)
	}
	defer session.Close()

	var out strings.Builder
	session.Stdout = &out
	if err := session.Run(cmd); err != nil {
		// Ненулевой код возврата у части команд — норма (например,
		// grep без совпадений). Ошибку отдаём только если вывода нет
		// вовсе, иначе теряли бы полезные данные.
		if out.Len() == 0 {
			return "", fmt.Errorf("команда на коммутаторе: %w", err)
		}
	}
	return out.String(), nil
}

// splitSections разбивает вывод команды по маркерам «@@имя».
func splitSections(out string) map[string]string {
	sections := make(map[string]string, 8)
	current := ""
	var buf strings.Builder

	flush := func() {
		if current != "" {
			// Перевод строки в конце не нужен: разбор идёт построчно и
			// лишняя пустая строка только мешает.
			sections[current] = strings.TrimRight(buf.String(), "\n")
		}
		buf.Reset()
	}

	for _, line := range strings.Split(out, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "@@"); ok {
			flush()
			current = name
			continue
		}
		if current == "" {
			continue
		}
		buf.WriteString(line)
		buf.WriteString("\n")
	}
	flush()
	return sections
}
