package service

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nvr/backend/internal/httpdigest"
)

// Прямой обратный аудиоканал по RTSP.
//
// Зачем свой клиент вместо go2rtc. go2rtc умеет backchannel, но открывает
// сессию к камере только когда у потока уже есть активный потребитель или
// источник. Публикация звука в отдельный путь принимается, однако на камеру
// ничего не уходит: в журнале go2rtc поток остаётся с `medias: None`, а
// динамик молчит. Ошибка со стороны не видна — выглядит как «камера не слышит».
//
// Протокол прост и проверен на живой камере (Majestic/OpenIPC): DESCRIBE с
// заголовком `Require: www.onvif.org/ver20/backchannel` возвращает в SDP
// дополнительную дорожку `m=audio ... sendonly`; после SETUP по TCP и PLAY
// достаточно писать RTP-пакеты с G.711.
//
// Такой путь заодно снимает зависимость от ffmpeg для публикации: звук уже
// приведён к G.711 на нашей стороне.

// Backchannel — открытая сессия отправки звука на камеру.
type Backchannel struct {
	conn    net.Conn
	reader  *bufio.Reader
	baseURL string
	session string

	// channel — номер interleaved-канала в TCP-соединении. Камера отдаёт
	// согласованный номер в ответе на SETUP, но G.711 sendonly дорожка
	// занимает первую пару — 0.
	channel byte
	// payloadType и clockRate берутся из SDP: 0 — PCMU, 8 — PCMA.
	payloadType byte
	clockRate   int
	// mulaw — какой из двух законов сжатия ждёт камера.
	mulaw bool

	seq  uint16
	ts   uint32
	ssrc uint32

	cseq int
}

// ErrBackchannelUnsupported — камера не объявила дорожку приёма звука.
var ErrBackchannelUnsupported = fmt.Errorf("камера не объявила обратный аудиоканал")

// OpenBackchannel поднимает сессию отправки звука на камеру.
//
// Адрес — прямой RTSP-адрес камеры с учётными данными (DirectStreamURL).
// Вернётся ошибка, если камера не поддерживает обратный канал: вызывающий
// код по ней отличает «нет динамика» от «камера недоступна».
func OpenBackchannel(ctx context.Context, rawURL string) (*Backchannel, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("адрес камеры: %w", err)
	}
	host := parsed.Host
	if !strings.Contains(host, ":") {
		host += ":554"
	}

	dialer := net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, fmt.Errorf("подключиться к камере %s: %w", host, err)
	}

	bc := &Backchannel{
		conn:        conn,
		reader:      bufio.NewReader(conn),
		baseURL:     rawURL,
		channel:     0,
		payloadType: 0,
		clockRate:   8000,
		mulaw:       true,
		ssrc:        0x4E565254, // «NVRT» — чтобы в дампе трафика было видно, чьё это
	}

	user, pass := "", ""
	if parsed.User != nil {
		user = parsed.User.Username()
		pass, _ = parsed.User.Password()
	}

	if err := bc.describe(ctx, user, pass); err != nil {
		conn.Close()
		return nil, err
	}
	if bc.payloadType == 255 {
		conn.Close()
		return nil, ErrBackchannelUnsupported
	}
	if err := bc.setup(ctx, user, pass); err != nil {
		conn.Close()
		return nil, err
	}
	if err := bc.play(ctx, user, pass); err != nil {
		conn.Close()
		return nil, err
	}
	return bc, nil
}

// Mulaw сообщает, в каком законе сжатия нужно отдавать звук.
func (b *Backchannel) Mulaw() bool { return b.mulaw }

// describe запрашивает SDP с обратным каналом и запоминает параметры
// дорожки приёма звука.
func (b *Backchannel) describe(ctx context.Context, user, pass string) error {
	head, body, err := b.request(ctx, "DESCRIBE", b.baseURL, map[string]string{
		"Accept":  "application/sdp",
		"Require": "www.onvif.org/ver20/backchannel",
	}, user, pass)
	if err != nil {
		return err
	}
	if !strings.Contains(head, " 200 ") {
		return fmt.Errorf("камера отклонила DESCRIBE: %s", firstLine(head))
	}

	control, pt, rate, ok := parseBackchannelSDP(body)
	if !ok {
		b.payloadType = 255
		return ErrBackchannelUnsupported
	}
	b.payloadType = pt
	b.clockRate = rate
	b.mulaw = pt == 0
	// Камера может отдать относительный control («audio-backchannel») —
	// тогда его надо склеить с адресом камеры.
	if strings.HasPrefix(control, "rtsp://") {
		b.baseURL = control
	} else if control != "" {
		b.baseURL = strings.TrimSuffix(b.baseURL, "/") + "/" + control
	}
	return nil
}

// setup согласует передачу звука в том же TCP-соединении.
//
// Именно TCP: interleaved-канал не требует отдельных портов и проходит там,
// где UDP между сервером и камерой режется (проверено на стенде).
func (b *Backchannel) setup(ctx context.Context, user, pass string) error {
	head, _, err := b.request(ctx, "SETUP", b.baseURL, map[string]string{
		"Transport": "RTP/AVP/TCP;unicast;interleaved=0-1",
	}, user, pass)
	if err != nil {
		return err
	}
	if !strings.Contains(head, " 200 ") {
		return fmt.Errorf("камера отклонила SETUP: %s", firstLine(head))
	}
	b.session = headerValue(head, "Session")
	return nil
}

// play запускает сессию.
func (b *Backchannel) play(ctx context.Context, user, pass string) error {
	extra := map[string]string{"Range": "npt=0.000-"}
	if b.session != "" {
		extra["Session"] = b.session
	}
	head, _, err := b.request(ctx, "PLAY", b.baseURL, extra, user, pass)
	if err != nil {
		return err
	}
	if !strings.Contains(head, " 200 ") {
		return fmt.Errorf("камера отклонила PLAY: %s", firstLine(head))
	}
	return nil
}

// Write отправляет порцию G.711 на камеру.
//
// Размер порции приводится к 160 байтам — это 20 мс при 8 кГц, стандартный
// кадр RTP для G.711. Камера иначе собирает пакеты с рывками.
func (b *Backchannel) Write(payload []byte) error {
	for len(payload) > 0 {
		n := len(payload)
		if n > 160 {
			n = 160
		}
		if err := b.writePacket(payload[:n]); err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

func (b *Backchannel) writePacket(chunk []byte) error {
	hdr := make([]byte, 12)
	hdr[0] = 0x80 // версия 2
	hdr[1] = b.payloadType
	binary.BigEndian.PutUint16(hdr[2:], b.seq)
	binary.BigEndian.PutUint32(hdr[4:], b.ts)
	binary.BigEndian.PutUint32(hdr[8:], b.ssrc)
	b.seq++
	b.ts += uint32(len(chunk) * (b.clockRate / 8000))

	packet := make([]byte, 4+len(hdr)+len(chunk))
	packet[0] = '$'
	packet[1] = b.channel
	binary.BigEndian.PutUint16(packet[2:], uint16(len(hdr)+len(chunk)))
	copy(packet[4:], hdr)
	copy(packet[4+len(hdr):], chunk)

	_ = b.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := b.conn.Write(packet)
	return err
}

// Close завершает сессию и закрывает соединение.
func (b *Backchannel) Close() {
	if b == nil || b.conn == nil {
		return
	}
	if b.session != "" {
		// TEARDOWN не обязателен, но без него камера держит сессию до
		// таймаута и не пускает следующую — на этом уже спотыкались.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _, _ = b.request(ctx, "TEARDOWN", b.baseURL, map[string]string{
			"Session": b.session,
		}, "", "")
		cancel()
	}
	_ = b.conn.Close()
	b.conn = nil
}

// request отправляет RTSP-запрос и читает ответ.
//
// Аутентификация повторяется один раз по вызову: камера сначала отвечает
// 401 с заголовком WWW-Authenticate, и только вторая попытка (с
// Authorization) получает данные. Basic и Digest поддержаны оба — разные
// прошивки ведут себя по-разному.
func (b *Backchannel) request(ctx context.Context, method, target string, extra map[string]string, user, pass string) (string, string, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = b.conn.SetDeadline(deadline)
	} else {
		_ = b.conn.SetDeadline(time.Now().Add(10 * time.Second))
	}

	head, body, err := b.exchange(method, target, extra, "")
	if err != nil {
		return "", "", err
	}
	if !strings.Contains(head, " 401 ") || user == "" {
		return head, body, nil
	}

	challenge := headerValue(head, "WWW-Authenticate")
	if challenge == "" {
		return head, body, nil
	}

	var auth string
	if strings.HasPrefix(strings.ToLower(challenge), "basic") {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	} else {
		// Digest считает тот же пакет, что и HTTP: метод, адрес и challenge.
		auth = httpdigest.Authorize(method, target, user, pass, challenge)
	}
	return b.exchange(method, target, extra, auth)
}

func (b *Backchannel) exchange(method, target string, extra map[string]string, auth string) (string, string, error) {
	b.cseq++
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s RTSP/1.0\r\n", method, target)
	fmt.Fprintf(&sb, "CSeq: %d\r\n", b.cseq)
	sb.WriteString("User-Agent: nvr-backend\r\n")
	if auth != "" {
		fmt.Fprintf(&sb, "Authorization: %s\r\n", auth)
	}
	if _, ok := extra["Session"]; !ok && b.session != "" && method != "DESCRIBE" {
		fmt.Fprintf(&sb, "Session: %s\r\n", b.session)
	}
	for k, v := range extra {
		fmt.Fprintf(&sb, "%s: %s\r\n", k, v)
	}
	sb.WriteString("\r\n")

	if _, err := io.WriteString(b.conn, sb.String()); err != nil {
		return "", "", fmt.Errorf("отправить %s: %w", method, err)
	}

	return b.readResponse()
}

// readResponse читает заголовки и тело ответа RTSP.
//
// Между ответами камера может вставлять interleaved-пакеты (`$`), которые
// к ответу не относятся, — их пропускаем, иначе разбор сдвигается и сессия
// «ломается» на ровном месте.
func (b *Backchannel) readResponse() (string, string, error) {
	var head strings.Builder
	for {
		b0, err := b.reader.ReadByte()
		if err != nil {
			return "", "", fmt.Errorf("прочитать ответ: %w", err)
		}
		if b0 == '$' {
			// Начало interleaved-пакета: байт канала и длина, затем данные.
			// Камера может присылать их между ответами, и без пропуска
			// разбор теряет границу заголовка.
			null := make([]byte, 3)
			if _, err := io.ReadFull(b.reader, null); err != nil {
				return "", "", fmt.Errorf("прочитать interleaved-пакет: %w", err)
			}
			if _, err := b.reader.Discard(int(binary.BigEndian.Uint16(null[1:]))); err != nil {
				return "", "", fmt.Errorf("пропустить interleaved-пакет: %w", err)
			}
			continue
		}
		line, err := b.reader.ReadString('\n')
		if err != nil {
			return "", "", fmt.Errorf("прочитать ответ: %w", err)
		}
		line = string(b0) + line
		if line == "\r\n" || line == "\n" {
			break
		}
		head.WriteString(line)
	}

	h := head.String()
	length := 0
	if v := headerValue(h, "Content-Length"); v != "" {
		length, _ = strconv.Atoi(strings.TrimSpace(v))
	}
	if length <= 0 {
		return h, "", nil
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(b.reader, buf); err != nil {
		return h, "", fmt.Errorf("прочитать тело ответа: %w", err)
	}
	return h, string(buf), nil
}

// parseBackchannelSDP находит в SDP дорожку приёма звука камерой.
//
// Признак обратного канала — `a=sendonly` у аудиодорожки: обычное аудио
// камеры приходит с `recvonly`, и перепутать их значит отправить звук в
// никуда.
func parseBackchannelSDP(sdp string) (control string, payloadType byte, clockRate int, ok bool) {
	lines := strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n")

	inAudio, sendonly := false, false
	var pt byte
	var rate int
	var ctrl string

	finish := func() bool {
		if inAudio && sendonly && ctrl != "" {
			return true
		}
		return false
	}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "m=audio"):
			if finish() {
				return ctrl, pt, rate, true
			}
			inAudio, sendonly = true, false
			ctrl, pt, rate = "", 0, 8000
			// «m=audio 0 RTP/AVP 0 8» — первый номер и есть основной кодек.
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				if v, err := strconv.Atoi(fields[3]); err == nil {
					pt = byte(v)
				}
			}
		case strings.HasPrefix(line, "m="):
			if finish() {
				return ctrl, pt, rate, true
			}
			inAudio, sendonly = false, false
		case strings.HasPrefix(line, "a=rtpmap:"):
			if !inAudio {
				continue
			}
			// «a=rtpmap:0 PCMU/8000»
			rest := strings.TrimPrefix(line, "a=rtpmap:")
			parts := strings.Fields(rest)
			if len(parts) == 2 {
				if codecRate := strings.Split(parts[1], "/"); len(codecRate) >= 2 {
					if v, err := strconv.Atoi(codecRate[1]); err == nil {
						rate = v
					}
				}
			}
		case line == "a=sendonly":
			if inAudio {
				sendonly = true
			}
		case strings.HasPrefix(line, "a=control:"):
			if inAudio {
				ctrl = strings.TrimPrefix(line, "a=control:")
			}
		}
	}
	if finish() {
		return ctrl, pt, rate, true
	}
	return "", 0, 0, false
}

func headerValue(head, name string) string {
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < len(name)+1 {
			continue
		}
		if strings.EqualFold(line[:len(name)+1], name+":") {
			value := strings.TrimSpace(line[len(name)+1:])
			// У Session бывает суффикс «;timeout=60» — он не нужен.
			if i := strings.Index(value, ";"); i >= 0 {
				value = value[:i]
			}
			return value
		}
	}
	return ""
}
