package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/repository/postgres"
	"github.com/rs/zerolog/log"
)

// Трансляция камеры на внешние площадки: YouTube, VK Видео, Rutube и любой
// другой RTMP-приёмник.
//
// Публикует ffmpeg, запущенный сервером: он берёт поток камеры из go2rtc
// (то же единственное подключение к камере, что и у остальных потребителей)
// и отправляет его по RTMP на адрес площадки. Браузер и нативный клиент в
// трансляции не участвуют — она идёт, даже когда никто не смотрит.
//
// Площадки отличаются только адресом приёма и ключом потока, поэтому
// «платформа» здесь — подсказка с готовым адресом, а не своя ветка кода:
// если площадка сменит адрес, оператор поправит поле «Адрес RTMP».
//
// Перекодирование обязательно: камеры отдают H.264, но со своим профилем,
// звук — Opus или G.711, а площадкам нужны H.264 с ключевым кадром раз в
// две секунды и AAC. Копировать поток как есть нельзя.

const (
	BroadcastPlatformYouTube = "youtube"
	BroadcastPlatformVK      = "vk"
	BroadcastPlatformRutube  = "rutube"
	BroadcastPlatformCustom  = "custom"

	// broadcastKeyMask — то, что видит интерфейс вместо ключа потока.
	//
	// Ключ — это пароль от трансляции: кто его знает, тот может вещать от
	// имени владельца канала. Наружу его не отдаём; если оператор оставил
	// маску как есть, используется сохранённый ключ.
	broadcastKeyMask = "*****"

	// broadcastSettingsKey — ключ в settings камеры, где лежат настройки
	// трансляции (платформа, адрес, ключ, признак «должна идти»).
	broadcastSettingsKey = "broadcast"

	// broadcastStderrLimit — сколько последних байт вывода ffmpeg храним
	// для объяснения отказа.
	broadcastStderrLimit = 2000
)

// BroadcastPlatform — площадка, куда можно отправить трансляцию.
type BroadcastPlatform struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Server — адрес приёма по умолчанию, без ключа потока.
	Server string `json:"server"`
	// Hint — подсказка, где взять ключ потока.
	Hint string `json:"hint"`
}

// BroadcastState — состояние трансляции камеры для карточки камеры.
type BroadcastState struct {
	CameraID string `json:"camera_id"`
	Platform string `json:"platform"`
	// Server — адрес приёма. Пустой допустим: тогда у платформы берётся
	// адрес по умолчанию.
	Server string `json:"server"`
	// Key — ключ потока: маска, если он задан, иначе пусто. Сам ключ наружу
	// не отдаём (см. broadcastKeyMask).
	Key       string     `json:"key"`
	Running   bool       `json:"running"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	// Error — причина, по которой трансляция не идёт (последний отказ).
	Error     string              `json:"error,omitempty"`
	Platforms []BroadcastPlatform `json:"platforms"`
}

// BroadcastRequest — что оператор выбрал в карточке камеры.
type BroadcastRequest struct {
	Platform string `json:"platform"`
	Server   string `json:"server"`
	Key      string `json:"key"`
}

// broadcastSettings — то, что хранится в settings камеры.
type broadcastSettings struct {
	Platform string `json:"platform"`
	Server   string `json:"server"`
	Key      string `json:"key"`
	// Enabled — трансляция должна идти. По нему она поднимается заново
	// после перезапуска сервера: оператор включил её не для того, чтобы
	// ночью её снял перезапуск контейнера.
	Enabled bool `json:"enabled"`
}

// broadcastSession — один работающий ffmpeg.
type broadcastSession struct {
	cameraID uuid.UUID
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	started  time.Time
	// target — адрес публикации без ключа: его можно писать в журнал.
	target string

	mu     sync.Mutex
	stderr *tailBuffer
}

// BroadcastService запускает и останавливает трансляции камер.
type BroadcastService struct {
	repo *postgres.CameraRepo
	// go2rtcRTSP — адрес RTSP медиасервера без схемы: «localhost:8554».
	// Источник — внутренний поток камеры в go2rtc, а не сама камера: у
	// камер ограничено число сессий (см. external_rtsp_service.go).
	go2rtcRTSP string

	mu       sync.Mutex
	sessions map[uuid.UUID]*broadcastSession
	// errors — причина последнего отказа по камере. Живёт до следующего
	// запуска: после падения ffmpeg сессии уже нет, а объяснить оператору,
	// почему трансляция не идёт, нужно.
	errors map[uuid.UUID]string
}

// NewBroadcastService создаёт сервис трансляций.
func NewBroadcastService(repo *postgres.CameraRepo, go2rtcRTSP string) *BroadcastService {
	return &BroadcastService{
		repo:       repo,
		go2rtcRTSP: strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(go2rtcRTSP), "rtsp://"), "/"),
		sessions:   make(map[uuid.UUID]*broadcastSession),
		errors:     make(map[uuid.UUID]string),
	}
}

// Platforms — список площадок с адресами приёма по умолчанию.
//
// Адреса проверяются на живых трансляциях у площадок; если площадка
// сменит адрес, оператору не придётся ждать обновления клиента — поле
// «Адрес RTMP» в карточке редактируемое.
func (s *BroadcastService) Platforms() []BroadcastPlatform {
	return []BroadcastPlatform{
		{
			ID:     BroadcastPlatformYouTube,
			Title:  "YouTube",
			Server: "rtmp://a.rtmp.youtube.com/live2",
			Hint:   "Ключ потока: YouTube Studio → Трансляции → Настройки потока → «Ключ потока».",
		},
		{
			ID:     BroadcastPlatformVK,
			Title:  "VK Видео",
			Server: "rtmp://ovsu.mycdn.me/input",
			Hint:   "Ключ потока: Управление → Видео → Прямые трансляции → «Ключ потока». Адрес для публикации VK выдаёт вместе с ключом — если он отличается, вставьте его в поле «Адрес RTMP».",
		},
		{
			ID:     BroadcastPlatformRutube,
			Title:  "Rutube",
			Server: "rtmp://rtmp.rutube.ru/live_push",
			Hint:   "Ключ потока: Rutube Студия → Трансляция → «Ключ потока». Если студия выдала полный адрес вида rtmp://…, вставьте его в поле «Ключ потока» — адрес подставится сам.",
		},
		{
			ID:     BroadcastPlatformCustom,
			Title:  "Свой RTMP-сервер",
			Server: "",
			Hint:   "Любой RTMP-приёмник: адрес вида rtmp://хост/путь и ключ потока (или полный адрес в поле ключа).",
		},
	}
}

// platformServer возвращает адрес приёма по умолчанию для площадки.
func platformServer(platform string, platforms []BroadcastPlatform) string {
	for _, p := range platforms {
		if p.ID == platform {
			return p.Server
		}
	}
	return ""
}

func knownPlatform(platform string, platforms []BroadcastPlatform) bool {
	for _, p := range platforms {
		if p.ID == platform {
			return true
		}
	}
	return false
}

func broadcastSettingsFrom(settings map[string]any) broadcastSettings {
	var out broadcastSettings
	if settings == nil {
		return out
	}
	raw, ok := settings[broadcastSettingsKey].(map[string]any)
	if !ok {
		return out
	}
	out.Platform, _ = raw["platform"].(string)
	out.Server, _ = raw["server"].(string)
	out.Key, _ = raw["key"].(string)
	out.Enabled, _ = raw["enabled"].(bool)
	return out
}

// State отдаёт состояние трансляции камеры.
func (s *BroadcastService) State(ctx context.Context, cameraID uuid.UUID) (*BroadcastState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	stored := broadcastSettingsFrom(cam.Settings)
	return s.stateFor(cameraID, stored), nil
}

func (s *BroadcastService) stateFor(cameraID uuid.UUID, stored broadcastSettings) *BroadcastState {
	platforms := s.Platforms()

	platform := stored.Platform
	if platform == "" || !knownPlatform(platform, platforms) {
		platform = BroadcastPlatformCustom
	}
	server := stored.Server
	if server == "" {
		server = platformServer(platform, platforms)
	}

	st := &BroadcastState{
		CameraID:  cameraID.String(),
		Platform:  platform,
		Server:    server,
		Platforms: platforms,
	}
	if stored.Key != "" {
		st.Key = broadcastKeyMask
	}

	s.mu.Lock()
	session := s.sessions[cameraID]
	lastErr := s.errors[cameraID]
	s.mu.Unlock()

	if session != nil {
		started := session.started
		st.Running = true
		st.StartedAt = &started
		st.Error = ""
	} else {
		st.Error = lastErr
	}
	return st
}

// Start начинает трансляцию (или перезапускает идущую с новыми настройками).
func (s *BroadcastService) Start(ctx context.Context, cameraID uuid.UUID, req BroadcastRequest) (*BroadcastState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	platforms := s.Platforms()
	stored := broadcastSettingsFrom(cam.Settings)

	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	if platform == "" {
		platform = stored.Platform
	}
	if platform == "" {
		platform = BroadcastPlatformCustom
	}
	if !knownPlatform(platform, platforms) {
		return nil, fmt.Errorf("неизвестная площадка: %s", platform)
	}

	server := strings.TrimSpace(req.Server)
	if server == "" {
		server = stored.Server
	}
	if server == "" {
		server = platformServer(platform, platforms)
	}

	key := strings.TrimSpace(req.Key)
	// Маска означает «ключ не менялся»: берём сохранённый.
	if key == "" || key == broadcastKeyMask {
		key = stored.Key
	}
	if key == "" {
		return nil, errors.New("нужен ключ потока из личного кабинета площадки")
	}

	target, err := buildBroadcastTarget(server, key)
	if err != nil {
		return nil, err
	}

	next := broadcastSettings{Platform: platform, Server: server, Key: key, Enabled: true}
	if err := s.repo.UpdateSettingsKey(ctx, cameraID, broadcastSettingsKey, next); err != nil {
		return nil, fmt.Errorf("настройки трансляции не сохранены: %w", err)
	}

	// Идущую трансляцию останавливаем: оператор мог поменять площадку или
	// ключ, и продолжать вещать на старый адрес нельзя.
	s.stopSession(cameraID)

	if err := s.beginSession(cameraID, target); err != nil {
		s.mu.Lock()
		s.errors[cameraID] = err.Error()
		s.mu.Unlock()
		return s.stateFor(cameraID, next), err
	}

	return s.stateFor(cameraID, next), nil
}

// Stop останавливает трансляцию и снимает признак «должна идти».
func (s *BroadcastService) Stop(ctx context.Context, cameraID uuid.UUID) (*BroadcastState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	stored := broadcastSettingsFrom(cam.Settings)
	s.stopSession(cameraID)

	s.mu.Lock()
	delete(s.errors, cameraID)
	s.mu.Unlock()

	stored.Enabled = false
	if err := s.repo.UpdateSettingsKey(ctx, cameraID, broadcastSettingsKey, stored); err != nil {
		return nil, fmt.Errorf("настройки трансляции не сохранены: %w", err)
	}
	return s.stateFor(cameraID, stored), nil
}

// beginSession запускает ffmpeg на адрес площадки.
func (s *BroadcastService) beginSession(cameraID uuid.UUID, target string) error {
	// Прежний процесс на эту камеру обязательно снимаем: иначе при
	// восстановлении после перезапуска или повторном пуске на площадку ушло
	// бы два потока, а лишний ffmpeg остался бы без присмотра.
	s.stopSession(cameraID)

	source := fmt.Sprintf("rtsp://%s/%s", s.go2rtcRTSP, cameraID)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "ffmpeg", broadcastFFmpegArgs(source, target)...)

	tail := newTailBuffer(broadcastStderrLimit)
	cmd.Stderr = tail

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("не удалось запустить ffmpeg: %w", err)
	}

	session := &broadcastSession{
		cameraID: cameraID,
		cmd:      cmd,
		cancel:   cancel,
		started:  time.Now(),
		target:   maskBroadcastTarget(target),
		stderr:   tail,
	}

	s.mu.Lock()
	s.sessions[cameraID] = session
	delete(s.errors, cameraID)
	s.mu.Unlock()

	log.Info().Str("camera_id", cameraID.String()[:8]).
		Str("target", session.target).
		Msg("трансляция камеры начата")

	go s.watch(cameraID, session, ctx)
	return nil
}

// watch ждёт завершения ffmpeg и объясняет отказ.
func (s *BroadcastService) watch(cameraID uuid.UUID, session *broadcastSession, ctx context.Context) {
	err := session.cmd.Wait()

	s.mu.Lock()
	current, ok := s.sessions[cameraID]
	// Сессию могла сменить другая (повторный пуск, восстановление): тогда её
	// ошибка — уже история, и показывать её в карточке нельзя.
	replaced := ok && current != session
	if ok && current == session {
		delete(s.sessions, cameraID)
	}
	// Остановка по нашей команде — не отказ: причину в карточке не показываем.
	stopped := ctx.Err() != nil
	if !stopped && !replaced {
		reason := session.stderr.String()
		if reason == "" && err != nil {
			reason = err.Error()
		}
		s.errors[cameraID] = explainBroadcastFailure(reason)
	}
	s.mu.Unlock()

	if stopped {
		log.Info().Str("camera_id", cameraID.String()[:8]).
			Str("target", session.target).Msg("трансляция камеры остановлена")
		return
	}

	log.Warn().Err(err).Str("camera_id", cameraID.String()[:8]).
		Str("target", session.target).
		Dur("elapsed", time.Since(session.started)).
		Str("ffmpeg", session.stderr.String()).
		Msg("трансляция камеры завершилась")
}

// stopSession останавливает ffmpeg камеры, если он идёт.
func (s *BroadcastService) stopSession(cameraID uuid.UUID) {
	s.mu.Lock()
	session := s.sessions[cameraID]
	delete(s.sessions, cameraID)
	s.mu.Unlock()

	if session == nil {
		return
	}
	session.cancel()
	if session.cmd.Process != nil {
		_ = session.cmd.Process.Kill()
	}
}

// RestoreAll поднимает трансляции, которые шли до перезапуска сервера.
//
// Не ошибка, если камера или ключ уже не годятся: отказ останется в
// состоянии камеры, и оператор увидит его в карточке.
func (s *BroadcastService) RestoreAll(ctx context.Context) {
	cameras, err := s.repo.List(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("трансляции не восстановлены: список камер не прочитан")
		return
	}
	for _, cam := range cameras {
		stored := broadcastSettingsFrom(cam.Settings)
		if !stored.Enabled || stored.Key == "" {
			continue
		}
		platforms := s.Platforms()
		server := stored.Server
		if server == "" {
			server = platformServer(stored.Platform, platforms)
		}
		target, err := buildBroadcastTarget(server, stored.Key)
		if err != nil {
			s.mu.Lock()
			s.errors[cam.ID] = err.Error()
			s.mu.Unlock()
			continue
		}
		if err := s.beginSession(cam.ID, target); err != nil {
			log.Warn().Err(err).Str("camera_id", cam.ID.String()[:8]).
				Msg("трансляция камеры не восстановлена")
		}
	}
}

// buildBroadcastTarget собирает адрес публикации.
//
// Ключ потока иногда выдают полным адресом (VK и Rutube так и делают):
// тогда он и есть адрес, а поле «Адрес RTMP» не нужно.
func buildBroadcastTarget(server, key string) (string, error) {
	key = strings.TrimSpace(key)
	lowerKey := strings.ToLower(key)
	if strings.HasPrefix(lowerKey, "rtmp://") || strings.HasPrefix(lowerKey, "rtmps://") {
		return key, nil
	}

	server = strings.TrimSpace(server)
	if server == "" {
		return "", errors.New("не задан адрес RTMP площадки")
	}
	lowerServer := strings.ToLower(server)
	if !strings.HasPrefix(lowerServer, "rtmp://") && !strings.HasPrefix(lowerServer, "rtmps://") {
		return "", errors.New("адрес RTMP должен начинаться с rtmp:// или rtmps://")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("в ключе потока не должно быть пробелов")
	}
	return strings.TrimRight(server, "/") + "/" + strings.TrimLeft(key, "/"), nil
}

// maskBroadcastTarget прячет ключ потока в адресе: журнал читают люди, а
// ключ — это пароль от канала.
func maskBroadcastTarget(target string) string {
	i := strings.LastIndex(target, "/")
	if i < 0 || i == len(target)-1 {
		return target
	}
	rest := target[i+1:]
	if len(rest) <= 4 {
		return target[:i+1] + broadcastKeyMask
	}
	return target[:i+1] + broadcastKeyMask + rest[len(rest)-4:]
}

// explainBroadcastFailure переводит отказ ffmpeg на язык оператора.
//
// Самая частая причина — неверный или просроченный ключ: площадка отвечает
// отказом на публикацию, и в выводе ffmpeg об этом только «Server error»
// без объяснения.
func explainBroadcastFailure(stderr string) string {
	text := strings.TrimSpace(stderr)
	if text == "" {
		return "ffmpeg завершился без сообщения"
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "connection refused") || strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "failed to resolve") || strings.Contains(lower, "name or service not known"):
		return "площадка недоступна: " + firstLine(text)
	case strings.Contains(lower, "server error") || strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "403") || strings.Contains(lower, "401"):
		return "площадка отклонила трансляцию: проверьте ключ потока и адрес RTMP (" + firstLine(text) + ")"
	case strings.Contains(lower, "input/output error") || strings.Contains(lower, "connection reset"):
		return "поток оборвался: " + firstLine(text)
	}
	return firstLine(text)
}

// broadcastFFmpegArgs — аргументы публикации.
//
// Перекодирование обязательно: площадки принимают только H.264 с ключевым
// кадром раз в две секунды и AAC для звука, а камеры отдают свои профили,
// а часто — Opus или G.711. Выше 1080p не поднимаем: 4K площадки
// перекодируют сами, а нам это лишний процессор и канал.
func broadcastFFmpegArgs(source, target string) []string {
	return []string{
		"-hide_banner",
		"-loglevel", "warning",
		"-nostdin",
		// TCP: по UDP в сети с камерами теряются пакеты, и картинка
		// рассыпается квадратами — площадка такое не примет.
		"-rtsp_transport", "tcp",
		"-i", source,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-tune", "zerolatency",
		"-pix_fmt", "yuv420p",
		"-g", "50",
		"-vf", "scale='min(1920,iw)':-2",
		"-b:v", "2500k",
		"-maxrate", "3000k",
		"-bufsize", "5000k",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-f", "flv",
		target,
	}
}

// tailBuffer хранит последние байты вывода процесса.
//
// Раньше для такого же разбора (передача звука на камеру) копился весь
// вывод ffmpeg в строку: на час работы это мегабайты, которые никому не
// нужны. Здесь остаётся только хвост — по нему и видно причину отказа.
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func newTailBuffer(max int) *tailBuffer {
	return &tailBuffer{max: max}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if len(b.data) > b.max {
		b.data = b.data[len(b.data)-b.max:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}
