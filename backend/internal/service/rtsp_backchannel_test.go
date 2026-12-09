package service

import "testing"

// Реальный SDP камеры с обратным каналом (OpenIPC/Majestic 192.168.1.121).
// Такая строка стоит в отчёте описания устройства, поэтому тест ловит и
// смену поведения прошивкой.
const backchannelSample = "v=0\r\n" +
	"o=OpenIPC 0 0 IN IP4 0.0.0.0\r\n" +
	"s=Majestic\r\n" +
	"c=IN IP4 0.0.0.0\r\n" +
	"t=0 0\r\n" +
	"m=video 0 RTP/AVP 96\r\n" +
	"a=control:video\r\n" +
	"a=rtpmap:96 H264/90000\r\n" +
	"m=audio 0 RTP/AVP 98\r\n" +
	"a=control:audio\r\n" +
	"a=rtpmap:98 opus/48000/2\r\n" +
	"m=application 0 RTP/AVP 107\r\n" +
	"a=control:metadata\r\n" +
	"m=audio 0 RTP/AVP 0\r\n" +
	"a=rtpmap:0 PCMU/8000\r\n" +
	"a=sendonly\r\n" +
	"a=control:audio-backchannel\r\n"

func TestParseBackchannelSDP(t *testing.T) {
	control, pt, rate, ok := parseBackchannelSDP(backchannelSample)
	if !ok {
		t.Fatal("обратный канал не найден в SDP камеры")
	}
	if control != "audio-backchannel" {
		t.Fatalf("control = %q, ожидалось audio-backchannel", control)
	}
	if pt != 0 {
		t.Fatalf("payload type = %d, ожидалось 0 (PCMU)", pt)
	}
	if rate != 8000 {
		t.Fatalf("частота = %d, ожидалось 8000", rate)
	}
}

func TestParseBackchannelSDPNoBackchannel(t *testing.T) {
	// Камера без динамика: аудио только в нашу сторону (recvonly).
	sdp := "v=0\r\nm=video 0 RTP/AVP 96\r\na=control:video\r\n" +
		"m=audio 0 RTP/AVP 98\r\na=control:audio\r\na=rtpmap:98 opus/48000/2\r\n"
	if _, _, _, ok := parseBackchannelSDP(sdp); ok {
		t.Fatal("дорожка приёма звука найдена там, где её нет")
	}
}

func TestParseBackchannelSDPAlaw(t *testing.T) {
	// PCMA на другой частоте: закон сжатия должен определяться по номеру
	// полезной нагрузки, иначе камера получит «не тот» G.711 и промолчит.
	sdp := "v=0\r\nm=audio 0 RTP/AVP 8\r\na=rtpmap:8 PCMA/8000\r\na=sendonly\r\n" +
		"a=control:trackID=2\r\n"
	control, pt, _, ok := parseBackchannelSDP(sdp)
	if !ok {
		t.Fatal("обратный канал PCMA не найден")
	}
	if control != "trackID=2" || pt != 8 {
		t.Fatalf("control = %q, pt = %d", control, pt)
	}
}
