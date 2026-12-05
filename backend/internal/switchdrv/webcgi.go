package switchdrv

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nvr/backend/internal/domain"
)

// WebCGI — коммутатор с веб-интерфейсом на CGI-страницах.
//
// Такой интерфейс встречается у недорогих управляемых коммутаторов
// (проверено на LG-SG4T2, прошивка V200.1.11): вход по форме с MD5 от
// логина и пароля, а всё остальное — обычные HTML-страницы. API нет, но
// данные на страницах лежат в таблицах с постоянной структурой, и этого
// достаточно: нам нужны состояние портов и таблица MAC.
//
// Две особенности, без которых не работает ничего:
//   - сервер отдаёт страницы только браузерному User-Agent (без него —
//     404, хотя login.cgi отвечает), поэтому UA задаётся явно;
//   - сессия — это cookie admin=<md5>, выставляемая не сервером, а
//     javascript'ом страницы входа. Значение считаем сами.
type WebCGI struct{}

// Kind — вид коммутатора.
func (d *WebCGI) Kind() domain.SwitchKind { return domain.SwitchKindWebCGI }

// browserUA — обязательный заголовок: без «браузерного» UA устройство
// отвечает 404 на все страницы, кроме страницы входа.
const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// webTimeout — предел на один запрос.
const webTimeout = 6 * time.Second

// probe проверяет, что по адресу живёт такой веб-интерфейс.
func (d *WebCGI) probe(ctx context.Context, t Target) error {
	host := hostOnly(t.IP)
	if host == "" {
		return fmt.Errorf("не указан адрес коммутатора")
	}
	client := &http.Client{Timeout: detectTimeout}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, "80")+"/", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", browserUA)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	page := string(body)
	// Признаки именно этого семейства: переадресация на login.cgi и
	// заголовок с пометкой (WEB). Обычный ONVIF- или NVR-интерфейс так
	// себя не ведёт, поэтому проверка не путает устройства.
	if strings.Contains(page, "login.cgi") || strings.Contains(page, "(WEB)") {
		return nil
	}
	return ErrUnsupported
}

// Poll читает состояние портов.
func (d *WebCGI) Poll(ctx context.Context, t Target) (*Snapshot, error) {
	sess, err := d.login(ctx, t)
	if err != nil {
		return nil, err
	}

	info, err := sess.get(ctx, "/info.cgi")
	if err != nil {
		return nil, err
	}
	stats, err := sess.get(ctx, "/port.cgi?page=stats")
	// Статистика необязательна: на части прошивок страницы нет, а линк и
	// скорость уже есть на главной.
	if err != nil {
		stats = ""
	}

	snap := &Snapshot{Detail: map[string]any{"driver": "webcgi"}}

	// Пары «подпись → значение» идут не по одной в строке: на главной
	// странице их по две («Device Model | … | Firmware Version | …»),
	// поэтому перебираем ячейки парами, а не по индексам 0 и 1.
	for _, row := range tableRows(info) {
		for i := 0; i+1 < len(row); i += 2 {
			label, value := row[i], strings.TrimSpace(row[i+1])
			switch {
			case strings.Contains(label, "Device Model"):
				snap.Model = value
			case strings.Contains(label, "Firmware Version"):
				snap.Firmware = value
			case strings.Contains(label, "MAC Address"):
				snap.MAC = value
			case strings.Contains(label, "Sys Uptime"):
				snap.Uptime = parseVendorUptime(value)
			}
		}
	}
	if snap.MAC != "" {
		if mac := normalizeMAC(snap.MAC); mac != "" {
			snap.MAC = strings.ToUpper(mac[:2] + ":" + mac[2:4] + ":" + mac[4:6] + ":" +
				mac[6:8] + ":" + mac[8:10] + ":" + mac[10:12])
		}
	}

	snap.Ports = parseWebCGIPorts(info, stats)
	if len(snap.Ports) == 0 {
		return nil, fmt.Errorf("не удалось разобрать состояние портов")
	}
	snap.Detail["port_count"] = len(snap.Ports)
	return snap, nil
}

// parseWebCGIPorts собирает порты из двух страниц.
//
// Главная даёт линк, дуплекс и скорость; страница статистики — состояние
// администратора и счётчики. Источники независимы: чего нет в одном,
// берём из другого, и порт всё равно попадает в список.
func parseWebCGIPorts(info, stats string) []Port {
	type acc struct {
		port  Port
		found bool
	}
	byNum := make(map[int]*acc, 8)

	get := func(n int, name string) *acc {
		if a, ok := byNum[n]; ok {
			return a
		}
		a := &acc{port: Port{Number: n, Name: name, Enabled: true}}
		byNum[n] = a
		return a
	}

	// Главная: «Port 1 | Link Up | Full Duplex | 10G | Off».
	for _, row := range tableRows(info) {
		if len(row) < 4 || !strings.HasPrefix(strings.TrimSpace(row[0]), "Port ") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(row[0]), "Port ")))
		if err != nil {
			continue
		}
		p := get(n, strings.TrimSpace(row[0]))
		p.found = true
		p.port.LinkUp = strings.Contains(strings.ToLower(row[1]), "link up")
		p.port.SpeedMbps = parseWebSpeed(row[3])
	}

	// Статистика: «Port 1 | Enable | Link Down | ... | ...».
	for _, row := range tableRows(stats) {
		if len(row) < 3 || !strings.HasPrefix(strings.TrimSpace(row[0]), "Port ") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(row[0]), "Port ")))
		if err != nil {
			continue
		}
		p := get(n, strings.TrimSpace(row[0]))
		p.found = true
		p.port.Enabled = !strings.Contains(strings.ToLower(row[1]), "disable")
		if strings.Contains(strings.ToLower(row[2]), "link up") {
			p.port.LinkUp = true
		}
		if len(row) >= 7 {
			p.port.TxBytes = parseCounter(row[5])
			p.port.RxBytes = parseCounter(row[6])
		}
	}

	// Номера портов не обязаны идти подряд: у части конфигураций
	// выключенные или несуществующие порты в выдаче отсутствуют, и обход
	// «1..N» терял бы порты с большими номерами.
	nums := make([]int, 0, len(byNum))
	for n, a := range byNum {
		if a.found {
			nums = append(nums, n)
		}
	}
	sort.Ints(nums)

	ports := make([]Port, 0, len(nums))
	for _, n := range nums {
		ports = append(ports, byNum[n].port)
	}
	return ports
}

// parseWebSpeed переводит подпись скорости в Мбит/с: «10G», «2.5G»,
// «1000M», «100M», «Auto» (0 — скорость неизвестна).
func parseWebSpeed(s string) int {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" || strings.HasPrefix(s, "AUTO") {
		return 0
	}
	switch {
	case strings.HasSuffix(s, "G"):
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "G"), 64); err == nil {
			return int(v * 1000)
		}
	case strings.HasSuffix(s, "M"):
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "M"), 64); err == nil {
			return int(v)
		}
	}
	return 0
}

// parseCounter разбирает счётчик вида «0-1384307»: устройство отдаёт пару
// «служебное-рабочее», и нам нужно второе число (суммарное).
func parseCounter(s string) uint64 {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "-"); i >= 0 {
		s = s[i+1:]
	}
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// parseVendorUptime разбирает «0Day16Hour35Minute32Second».
func parseVendorUptime(s string) time.Duration {
	re := regexp.MustCompile(`(\d+)\s*Day\s*(\d+)\s*Hour\s*(\d+)\s*Minute\s*(\d+)\s*Second`)
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	d, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	mi, _ := strconv.Atoi(m[3])
	sec, _ := strconv.Atoi(m[4])
	return time.Duration(d)*24*time.Hour + time.Duration(h)*time.Hour +
		time.Duration(mi)*time.Minute + time.Duration(sec)*time.Second
}

// MacTable читает таблицу MAC.
//
// Страница по умолчанию отдаёт десять записей; параметр perpage поднимает
// предел, и вся таблица приходит одним ответом. Без этого пришлось бы
// ходить по страницам, а их число зависит от числа устройств в сети.
func (d *WebCGI) MacTable(ctx context.Context, t Target) ([]MacEntry, error) {
	sess, err := d.login(ctx, t)
	if err != nil {
		return nil, err
	}

	body, err := sess.post(ctx, "/mac.cgi?page=fwd_tbl",
		url.Values{"perpage": {"200"}, "pageidx": {"1"}, "cmd": {"perpage"}})
	if err != nil {
		return nil, err
	}

	entries := make([]MacEntry, 0, 64)
	seen := make(map[string]bool, 64)
	for _, row := range tableRows(body) {
		if len(row) < 3 {
			continue
		}
		mac := normalizeMAC(row[0])
		if mac == "" || seen[mac] {
			continue
		}
		port, err := strconv.Atoi(strings.TrimSpace(row[2]))
		if err != nil {
			continue
		}
		vlan, _ := strconv.Atoi(strings.TrimSpace(row[3]))
		seen[mac] = true
		entries = append(entries, MacEntry{MAC: mac, Port: port, VLAN: vlan})
	}
	return entries, nil
}

// webSession — авторизованная сессия устройства.
type webSession struct {
	base   string
	cookie string
	client *http.Client
}

// login выполняет вход и возвращает сессию.
func (d *WebCGI) login(ctx context.Context, t Target) (*webSession, error) {
	host := hostOnly(t.IP)
	if host == "" {
		return nil, fmt.Errorf("не указан адрес коммутатора")
	}
	user := t.Username
	if user == "" {
		user = "admin"
	}

	sum := md5.Sum([]byte(user + t.Password))
	token := hex.EncodeToString(sum[:])

	sess := &webSession{
		base:   "http://" + net.JoinHostPort(host, "80"),
		cookie: token,
		client: &http.Client{Timeout: webTimeout},
	}

	form := url.Values{
		"username": {user},
		"password": {t.Password},
		"Response": {token},
		"language": {"EN"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.base+"/login.cgi",
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "admin", Value: token})

	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("вход на коммутатор: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))

	// Неверный пароль устройство показывает текстом на той же странице:
	// кода ответа для этого у него нет.
	if strings.Contains(string(body), "error") && strings.Contains(string(body), "password") {
		if strings.Contains(strings.ToLower(string(body)), "error") {
			return nil, ErrBadCredentials
		}
	}
	return sess, nil
}

// ErrBadCredentials — устройство отклонило логин или пароль.
var ErrBadCredentials = fmt.Errorf("коммутатор отклонил логин или пароль")

// get запрашивает страницу устройства.
func (s *webSession) get(ctx context.Context, path string) (string, error) {
	return s.do(ctx, http.MethodGet, path, nil)
}

// post отправляет форму.
func (s *webSession) post(ctx context.Context, path string, form url.Values) (string, error) {
	return s.do(ctx, http.MethodPost, path, form)
}

// do выполняет запрос с обязательными для этого семейства заголовками.
func (s *webSession) do(ctx context.Context, method, path string, form url.Values) (string, error) {
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, bodyReader)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	// Без Referer устройство отвечает 404: оно считает запрос «не из
	// интерфейса».
	req.Header.Set("Referer", s.base+"/")
	req.AddCookie(&http.Cookie{Name: "admin", Value: s.cookie})
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("%s: страница не найдена", path)
	}
	return string(data), nil
}

// tableRows вытаскивает строки таблиц страницы: для каждого <tr> —
// текстовое содержимое ячеек.
//
// Разбор регулярным выражением, а не полноценным HTML-парсером: страницы
// генерирует сама прошивка, разметка в них не вложенная, а битых тегов,
// на которых парсер спотыкается (в info.cgi «<th>…</td>»), здесь сколько
// угодно. Преимущество парсера — терпимость к разметке — здесь не нужно.
func tableRows(page string) [][]string {
	rowRe := regexp.MustCompile(`(?is)<tr[^>]*>(.*?)</tr>`)
	cellRe := regexp.MustCompile(`(?is)<t[hd][^>]*>(.*?)</t[hd]>`)

	rows := make([][]string, 0, 16)
	for _, m := range rowRe.FindAllStringSubmatch(page, -1) {
		cells := cellRe.FindAllStringSubmatch(m[1], -1)
		if len(cells) == 0 {
			continue
		}
		row := make([]string, 0, len(cells))
		for _, c := range cells {
			row = append(row, stripTags(c[1]))
		}
		rows = append(rows, row)
	}
	return rows
}

// tagRe — теги внутри ячейки.
var tagRe = regexp.MustCompile(`(?s)<[^>]*>`)

// stripTags убирает теги и лишние пробелы.
func stripTags(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	s = strings.ReplaceAll(s, "&amp;", "&")
	return strings.Join(strings.Fields(s), " ")
}
