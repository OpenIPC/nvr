package switchdrv

import (
	"testing"
)

// TestParseBrctlShowmacs проверяет разбор таблицы MAC с OpenWrt.
//
// Формат — реальный вывод busybox `brctl showmacs` с XikeStor SKS8300-8X:
// заголовок, записи с разным числом пробелов и локальные адреса моста.
func TestParseBrctlShowmacs(t *testing.T) {
	out := `port no mac addr                is local?       ageing timer
  1     00:02:c9:57:18:ec       no                 1.61
  1     00:02:d1:4f:61:ae       no                47.37
  8     00:12:34:ec:b8:3a       no                11.92
  2     1C:2A:A3:31:D4:22       no                32.72
  0     d0:aa:5f:01:8d:23       yes                0.00
  1     00:02:c9:57:18:ec       no                 2.10
`
	entries := parseBrctlShowmacs(out)

	if len(entries) != 4 {
		t.Fatalf("ожидалось 4 записи (без локального адреса и повтора), получено %d: %+v",
			len(entries), entries)
	}

	byMAC := map[string]MacEntry{}
	for _, e := range entries {
		byMAC[e.MAC] = e
	}
	if e, ok := byMAC["0002c95718ec"]; !ok || e.Port != 1 {
		t.Errorf("запись 0002c95718ec должна быть на порту 1, получено %+v", e)
	}
	// Адрес, записанный в верхнем регистре с разделителями, обязан
	// сравниваться с адресами камер — то есть приводиться к 12 hex.
	if e, ok := byMAC["1c2aa331d422"]; !ok || e.Port != 2 {
		t.Errorf("адрес в верхнем регистре не нормализован: %+v", e)
	}
}

// TestParseOpenWrtPorts проверяет сборку портов из /sys и /proc/net/dev.
func TestParseOpenWrtPorts(t *testing.T) {
	ports := `lan1 1 10000
lan2 0 -1
lan8 1 10000
`
	stats := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
  lan1: 1048576 100 0 0 0 0 0 0 2097152 200 0 0 0 0 0 0
  lan9:       0       0 0 0 0 0 0 0        0       0 0 0 0     0       0          0
`

	got := parseOpenWrtPorts(ports, stats)
	if len(got) != 3 {
		t.Fatalf("ожидалось 3 порта, получено %d: %+v", len(got), got)
	}
	if got[0].Number != 1 || !got[0].LinkUp || got[0].SpeedMbps != 10000 {
		t.Errorf("порт 1 разобран неверно: %+v", got[0])
	}
	// Счётчики в /proc/net/dev идут «принято … передано», перепутать их
	// значит показать оператору поток в обратную сторону.
	if got[0].RxBytes != 1048576 || got[0].TxBytes != 2097152 {
		t.Errorf("счётчики перепутаны: rx=%d tx=%d", got[0].RxBytes, got[0].TxBytes)
	}
	// Порт без линка: скорость -1 из ядра превращается в 0, иначе
	// интерфейс показал бы «-1 Мбит/с».
	if got[1].LinkUp || got[1].SpeedMbps != 0 {
		t.Errorf("порт 2 без линка разобран неверно: %+v", got[1])
	}
	if got[2].Number != 8 {
		t.Errorf("порядок портов должен быть по номеру, получено %+v", got[2])
	}
}

// TestParseWebCGIInfo проверяет разбор главной страницы веб-коммутатора.
//
// Разметка повторяет реальную страницу LG-SG4T2: в строке по две пары
// «подпись → значение», а теги закрыты не всегда парно.
func TestParseWebCGIInfo(t *testing.T) {
	page := `<html><body>
<table class="infotbl">
<tr>
  <th>Device Name:</td><td>LG-SG4T2(WEB)</td>
  <th>Sys Uptime:</td><td>0Day16Hour35Minute32Second</td>
</tr>
<tr>
  <th>Device Model:</td><td>LG-SG4T2(WEB)</td>
  <th>Firmware Version:</td><td>V200.1.11</td>
</tr>
<tr>
  <th>MAC Address:</td><td>1C:2A:A3:31:D4:22</td>
</tr>
</table>
<table>
<tr><th>Port</th><th>Link Status</th><th>Duplex Status</th><th>Nego Speed Status</th></tr>
<tr><td>Port 1</td><td>Link Down</td><td>Auto</td><td>Auto</td></tr>
<tr><td>Port 5</td><td>Link Up</td><td>Full Duplex</td><td>10G</td></tr>
</table>
</body></html>`

	stats := `<table>
<tr><th>Port</th><th>State</th><th>Link Status</th><th>TxGoodPkt</th><th>RxGoodPkt</th><th>TxGoodBytes</th><th>RxGoodBytes</th></tr>
<tr><td>Port 1</td><td>Enable</td><td>Link Down</td><td>0-0</td><td>0-0</td><td>0-0</td><td>0-0</td></tr>
<tr><td>Port 5</td><td>Enable</td><td>Link Up</td><td>0-4267</td><td>0-1204848</td><td>0-1384307</td><td>0-144286156</td></tr>
</table>`

	var model, firmware, mac string
	for _, row := range tableRows(page) {
		for i := 0; i+1 < len(row); i += 2 {
			switch {
			case row[i] == "Device Model:":
				model = row[i+1]
			case row[i] == "Firmware Version:":
				firmware = row[i+1]
			case row[i] == "MAC Address:":
				mac = row[i+1]
			}
		}
	}
	if model != "LG-SG4T2(WEB)" || firmware != "V200.1.11" || mac != "1C:2A:A3:31:D4:22" {
		t.Fatalf("шапка устройства разобрана неверно: model=%q firmware=%q mac=%q",
			model, firmware, mac)
	}

	ports := parseWebCGIPorts(page, stats)
	if len(ports) != 2 {
		t.Fatalf("ожидалось 2 порта, получено %d: %+v", len(ports), ports)
	}
	// Порт 1 административно включён, но линка нет: это разные признаки,
	// и путать их нельзя — «выключен» и «кабель не воткнут» требуют
	// разных действий.
	if ports[0].Number != 1 || ports[0].LinkUp || !ports[0].Enabled {
		t.Errorf("порт 1 разобран неверно: %+v", ports[0])
	}
	if ports[1].Number != 5 || !ports[1].LinkUp || ports[1].SpeedMbps != 10000 {
		t.Errorf("порт 5 разобран неверно: %+v", ports[1])
	}
	// Счётчик приходит парой «служебное-суммарное»: нужно второе число.
	if ports[1].TxBytes != 1384307 || ports[1].RxBytes != 144286156 {
		t.Errorf("счётчики разобраны неверно: tx=%d rx=%d", ports[1].TxBytes, ports[1].RxBytes)
	}
}

// TestParseWebSpeed проверяет подписи скоростей.
func TestParseWebSpeed(t *testing.T) {
	cases := map[string]int{
		"10G":   10000,
		"2.5G":  2500,
		"1G":    1000,
		"100M":  100,
		"Auto":  0,
		"":      0,
		"10G  ": 10000,
	}
	for in, want := range cases {
		if got := parseWebSpeed(in); got != want {
			t.Errorf("parseWebSpeed(%q) = %d, ожидалось %d", in, got, want)
		}
	}
}

// TestParseVendorUptime проверяет формат «0Day16Hour35Minute32Second».
func TestParseVendorUptime(t *testing.T) {
	got := parseVendorUptime("0Day16Hour35Minute32Second")
	want := 16*3600 + 35*60 + 32
	if int(got.Seconds()) != want {
		t.Fatalf("uptime разобран неверно: %v, ожидалось %d с", got, want)
	}
	if parseVendorUptime("мусор") != 0 {
		t.Error("на нераспознанной строке ожидался ноль")
	}
}

// TestSplitSections проверяет разбиение вывода по маркерам.
func TestSplitSections(t *testing.T) {
	out := "@@board\n{json}\n@@ports\nlan1 1 10000\n"
	sections := splitSections(out)
	if sections["board"] != "{json}" {
		t.Errorf("секция board: %q", sections["board"])
	}
	if sections["ports"] != "lan1 1 10000" {
		t.Errorf("секция ports: %q", sections["ports"])
	}
}

// TestNormalizeMAC проверяет приведение адреса к сравнимому виду.
func TestNormalizeMAC(t *testing.T) {
	cases := map[string]string{
		"00:12:34:EC:B8:3A": "001234ecb83a",
		"00-12-34-ec-b8-3a": "001234ecb83a",
		"001234ecb83a":      "001234ecb83a",
		"00:12:34":          "",
		"":                  "",
	}
	for in, want := range cases {
		if got := normalizeMAC(in); got != want {
			t.Errorf("normalizeMAC(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}
