// Package switchdrv — драйверы управляемых коммутаторов, которые не
// входят в семейство SSC PoE.
//
// Зачем отдельный пакет. Подсистема коммутаторов исторически умела одно
// семейство устройств: SSC PoE, со своим UDP-протоколом и управлением
// питанием портов. В парке появились другие коммутаторы — на OpenWrt (опрос
// по SSH) и с веб-интерфейсом на CGI-страницах. У них нет ни PoE, ни
// серийного номера в нашем смысле, но польза для оператора та же: видеть,
// какая камера на каком порту и что с линком.
//
// Драйвер отвечает на два вопроса — «что сейчас с портами» и «какие
// MAC-адреса видно на каком порту» — и ничего не знает ни про базу, ни про
// HTTP. Поэтому его можно проверить на живом устройстве отдельно от
// сервера.
package switchdrv

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/nvr/backend/internal/domain"
)

// Target — куда и под кем обращаться к устройству.
type Target struct {
	IP       string
	Username string
	Password string
	// Timeout — предел на одну операцию. Ноль означает разумное умолчание.
	Timeout time.Duration
}

// Port — состояние порта так, как его понимает сервер.
type Port struct {
	// Number — номер порта на корпусе: то, что видит оператор.
	Number int
	// Name — обозначение у устройства (lan5, «Port 5»). Нужно журналам и
	// диагностике: расхождение номера и имени — первая причина ошибок.
	Name string
	// Enabled — порт не выключен административно.
	Enabled bool

	LinkUp    bool
	SpeedMbps int
	// RxBytes, TxBytes — счётчики за время работы устройства.
	RxBytes uint64
	TxBytes uint64
}

// MacEntry — запись таблицы MAC.
type MacEntry struct {
	// MAC в нижнем регистре без разделителей — в том виде, в котором его
	// сравнивают с адресами камер.
	MAC  string
	Port int
	VLAN int
	// Uplink — адрес виден через порт, за которым стоит другой коммутатор.
	// Для этих драйверов признак не вычисляется: сведений о топологии нет.
	Uplink bool
}

// Snapshot — состояние устройства на момент опроса.
type Snapshot struct {
	Model    string
	Firmware string
	MAC      string
	Uptime   time.Duration
	Ports    []Port
	// Detail — то, что показать в карточке: произвольный набор полей.
	Detail map[string]any
}

// Driver — опрос одного вида коммутаторов.
type Driver interface {
	// Kind — вид коммутатора, которым управляет драйвер.
	Kind() domain.SwitchKind
	// Poll читает состояние портов.
	Poll(ctx context.Context, t Target) (*Snapshot, error)
	// MacTable читает таблицу MAC. Пустой список — не ошибка: устройство
	// может быть только что включено и ещё ничего не выучило.
	MacTable(ctx context.Context, t Target) ([]MacEntry, error)
}

// ErrUnsupported означает, что устройство не отвечает так, как ждёт
// драйвер. Используется при определении вида по адресу.
var ErrUnsupported = errors.New("устройство не отвечает как ожидалось")

// ByKind возвращает драйвер для вида коммутатора.
//
// nil означает «этим видом занимается старый код SSC»: он остаётся на
// месте, потому что менять работающий протокол ради единообразия — риск
// без пользы.
func ByKind(kind domain.SwitchKind) Driver {
	switch kind {
	case domain.SwitchKindOpenWrt:
		return &OpenWrt{}
	case domain.SwitchKindWebCGI:
		return &WebCGI{}
	default:
		return nil
	}
}

// detectTimeout — сколько ждать ответа при определении вида.
const detectTimeout = 4 * time.Second

// Detect определяет вид коммутатора по адресу.
//
// Порядок проверок выбран по скорости: веб-интерфейс отвечает за доли
// секунды и опознаётся по заголовку страницы входа, SSH — дольше.
// Возвращает ErrUnsupported, если ни один драйвер не признал устройство.
func Detect(ctx context.Context, t Target) (domain.SwitchKind, error) {
	if strings.TrimSpace(t.IP) == "" {
		return "", errors.New("не указан адрес коммутатора")
	}
	if t.Timeout <= 0 {
		t.Timeout = detectTimeout
	}

	var errs []string
	web := &WebCGI{}
	if err := web.probe(ctx, t); err == nil {
		return domain.SwitchKindWebCGI, nil
	} else {
		errs = append(errs, "веб-интерфейс: "+err.Error())
	}

	ow := &OpenWrt{}
	if err := ow.probe(ctx, t); err == nil {
		return domain.SwitchKindOpenWrt, nil
	} else {
		errs = append(errs, "SSH: "+err.Error())
	}

	return "", errors.Join(ErrUnsupported, errors.New(strings.Join(errs, "; ")))
}

// hostOnly отбрасывает порт из адреса: устройства живут на стандартных
// портах, а лишний «:80» в конфигурации — частая опечатка оператора.
func hostOnly(addr string) string {
	addr = strings.TrimSpace(addr)
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// normalizeMAC приводит адрес к 12 hex-символам в нижнем регистре.
func normalizeMAC(mac string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(mac) {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) != 12 {
		return ""
	}
	return out
}
