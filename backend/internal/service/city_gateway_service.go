package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/repository/postgres"
	"github.com/rs/zerolog/log"
)

// Городской шлюз — раздача потоков камер в городские системы видеонаблюдения
// (ГИС «ЕЦХД» Москвы, ГМЦ Санкт-Петербурга).
//
// В отличие от трансляции на площадки (broadcast_service.go), где сервер сам
// отправляет поток, город забирает его сам: центр подключается к нам по RTSP
// с публичного адреса и открытого порта. Схема:
//
//	камера → go2rtc → ffmpeg (профиль «город») → mediaMTX (порт 9785) → центр
//
// Почему отдельный шлюз (mediaMTX), а не общий внешний RTSP на 9784: городу
// нужны свои учётные данные, белый список адресов (центр даёт список своих
// адресов, которые мы вносим) и знание того, кто и сколько забирает. mediaMTX
// спрашивает разрешение у нас по HTTP при каждом подключении, поэтому учётки и
// белый список правятся из интерфейса и действуют без перезапуска шлюза.
//
// Требования ЕЦХД к потоку сторонней камеры (по руководству для подключения):
// H.264 Baseline, не менее 1280×720, не менее 15 к/с, не менее 1 Мбит/с на
// камеру. Камеры OpenIPC отдают H.264, но профилем main/high и нередко 2K/4K,
// а субпотоки — меньше 720p, поэтому по умолчанию поток нормируется: H.264
// Baseline, 720p, 15 к/с, 2 Мбит/с, без звука. Если камера уже отдаёт Baseline
// в допустимом разрешении, поток можно копировать как есть (режим copy) и не
// тратить процессор.

const (
	// cityGatewaySettingsKey — ключ в server_settings с общими настройками
	// шлюза (включён, публичный адрес, белый список, учётка центра).
	cityGatewaySettingsKey = "city_gateway"

	// cityCameraSettingsKey — ключ в settings камеры: участие в раздаче,
	// режим и профиль потока.
	cityCameraSettingsKey = "city"

	// cityGatewayPort — порт RTSP шлюза. Должен совпадать с rtspAddress в
	// city-gateway/mediamtx.yml: этот порт вписывается в форму подключения к
	// ЕЦХД, поэтому он один на весь сервер, а не отдельный параметр.
	cityGatewayPort = 9785

	// cityGatewayAPI — контрольный API mediaMTX. Только петля: слушает его
	// сам шлюз на 127.0.0.1, наружу он не нужен.
	cityGatewayAPI = "http://127.0.0.1:9997"

	// cityPathPrefix — начало имени потока в шлюзе: city/<id камеры>.
	cityPathPrefix = "city/"

	// cityPublisherUser — логин, под которым публикует наш же ffmpeg.
	cityPublisherUser = "publisher"

	// cityMask — то, что видит интерфейс вместо пароля.
	cityMask = "*****"

	// cityJournalLimit — сколько последних попыток подключения помним.
	cityJournalLimit = 100

	// cityPasswordMinLen — минимальная длина пароля для центра.
	cityPasswordMinLen = 8
)

// CityProfile — профиль нормированного потока для города.
type CityProfile struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FPS      int    `json:"fps"`
	BitrateK int    `json:"bitrate_kbps"`
	// level — уровень H.264, который нужен этому разрешению и частоте кадров:
	// для 720p@15 хватает 3.1, для 1080p@25 нужен 4.0. Без явного уровня
	// x264 в профиле baseline ставит свой и у 720p переполняет 3.1.
	level string
}

// cityProfiles — готовые профили: инженеру центра не нужно объяснять, что
// такое битрейт, — он видит «720p, 15 к/с, 2 Мбит/с».
var cityProfiles = []CityProfile{
	{ID: "720p15", Title: "720p, 15 к/с, 2 Мбит/с", Width: 1280, Height: 720, FPS: 15, BitrateK: 2000, level: "3.1"},
	{ID: "1080p25", Title: "1080p, 25 к/с, 3,5 Мбит/с", Width: 1920, Height: 1080, FPS: 25, BitrateK: 3500, level: "4.0"},
}

func cityProfileByID(id string) CityProfile {
	for _, p := range cityProfiles {
		if p.ID == id {
			return p
		}
	}
	return cityProfiles[0]
}

// CityGatewayState — общие настройки шлюза и то, что сейчас происходит.
type CityGatewayState struct {
	Enabled bool `json:"enabled"`
	// Addr — публичный адрес нашего сервера (домен или IP), который
	// вписывается в форму подключения. Без схемы и порта.
	Addr string `json:"addr"`
	Port int    `json:"port"`
	// Allow — белый список адресов центра (отдельные адреса и сети CIDR).
	Allow []string `json:"allow"`
	// User — логин, выданный центру.
	User string `json:"user"`
	// Password — маска, если пароль задан; сам пароль наружу не отдаём.
	Password    string            `json:"password,omitempty"`
	HasPassword bool              `json:"has_password"`
	Cameras     []CityCameraState `json:"cameras"`
	Journal     []CityAuthEvent   `json:"journal"`
}

// CityGatewaySettings — то, что пришло из интерфейса при сохранении.
type CityGatewaySettings struct {
	Enabled  bool     `json:"enabled"`
	Addr     string   `json:"addr"`
	Allow    []string `json:"allow"`
	User     string   `json:"user"`
	Password string   `json:"password"`
}

// cityStoredSettings — то, что лежит в server_settings.
//
// PublisherPassword — внутренний пароль нашего же ffmpeg: его не видит
// интерфейс и не показывает API, он нужен только для авторизации публикации в
// шлюзе.
type cityStoredSettings struct {
	Enabled           bool     `json:"enabled"`
	Addr              string   `json:"addr"`
	Allow             []string `json:"allow"`
	User              string   `json:"user"`
	Password          string   `json:"password,omitempty"`
	PublisherPassword string   `json:"publisher_password,omitempty"`
}

// CityCameraRequest — что оператор выбрал для камеры.
type CityCameraRequest struct {
	// Mode — transcode (перекодировать в Baseline) или copy (камера уже
	// отдаёт Baseline — копировать поток как есть).
	Mode string `json:"mode"`
	// Profile — профиль перекодирования (720p15, 1080p25).
	Profile string `json:"profile"`
}

// CityCameraState — состояние участия камеры в городской раздаче.
type CityCameraState struct {
	CameraID    string     `json:"camera_id"`
	Name        string     `json:"name,omitempty"`
	Enabled     bool       `json:"enabled"`
	Mode        string     `json:"mode"`
	Profile     string     `json:"profile"`
	Running     bool       `json:"running"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	Error       string     `json:"error,omitempty"`
	Path        string     `json:"path"`
	URL         string     `json:"url,omitempty"`
	Readers     int        `json:"readers"`
	ReaderAddrs []string   `json:"reader_addrs,omitempty"`
	BytesSent   int64      `json:"bytes_sent"`
	// FormText — готовые строки для формы подключения к ЕЦХД: их копируют в
	// заявку, чтобы не собирать параметры потока вручную.
	FormText string        `json:"form_text,omitempty"`
	Profiles []CityProfile `json:"profiles,omitempty"`
	// GatewayEnabled и HasPassword — общие настройки, нужные интерфейсу
	// камеры, чтобы объяснить, почему включить раздачу нельзя.
	GatewayEnabled bool `json:"gateway_enabled"`
	HasPassword    bool `json:"has_password"`
	AllowEmpty     bool `json:"allow_empty"`
}

// CityAuthRequest — запрос авторизации от шлюза mediaMTX (authHTTPAddress).
type CityAuthRequest struct {
	User     string `json:"user"`
	Password string `json:"password"`
	IP       string `json:"ip"`
	Action   string `json:"action"`
	Path     string `json:"path"`
	Protocol string `json:"protocol"`
	ID       string `json:"id"`
	Query    string `json:"query"`
}

// CityAuthEvent — одна попытка подключения к шлюзу (успешная или нет).
type CityAuthEvent struct {
	At      time.Time `json:"at"`
	Action  string    `json:"action"`
	User    string    `json:"user"`
	IP      string    `json:"ip"`
	Path    string    `json:"path"`
	Allowed bool      `json:"allowed"`
	Reason  string    `json:"reason,omitempty"`
}

// cityReader — кто сейчас забирает поток (из API шлюза).
type cityReader struct {
	Addr      string
	Since     time.Time
	BytesSent int64
}

// cityPathLoad — читатели одного потока.
type cityPathLoad struct {
	Readers   []cityReader
	BytesSent int64
}

// citySession — один работающий ffmpeg публикации в шлюз.
type citySession struct {
	cameraID uuid.UUID
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	started  time.Time
	// target — адрес публикации с маскированным паролем: только для журнала.
	target string
	stderr *tailBuffer
}

// CityGatewayService publishes normalized camera streams into the city gateway
// and decides who is allowed to read them.
type CityGatewayService struct {
	repo       *postgres.CameraRepo
	db         *pgxpool.Pool
	go2rtcRTSP string
	client     *http.Client

	mu       sync.Mutex
	sessions map[uuid.UUID]*citySession
	// errors — причина последнего отказа по камере. Живёт до следующего
	// запуска: после падения ffmpeg сессии уже нет, а объяснить оператору,
	// почему поток не уходит в город, нужно.
	errors map[uuid.UUID]string

	journalMu sync.Mutex
	journal   []CityAuthEvent
}

// NewCityGatewayService создаёт службу городского шлюза.
func NewCityGatewayService(repo *postgres.CameraRepo, db *pgxpool.Pool, go2rtcRTSP string) *CityGatewayService {
	return &CityGatewayService{
		repo:       repo,
		db:         db,
		go2rtcRTSP: strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(go2rtcRTSP), "rtsp://"), "/"),
		// Таймаут маленький: ответ на авторизацию mediaMTX ждёт синхронно, и
		// зависший запрос подвесил бы подключение центра.
		client:   &http.Client{Timeout: 2 * time.Second},
		sessions: make(map[uuid.UUID]*citySession),
		errors:   make(map[uuid.UUID]string),
	}
}

// ---------------------------------------------------------------------------
// Настройки шлюза (server_settings)

func cityDefaultSettings() cityStoredSettings {
	return cityStoredSettings{User: "city"}
}

func (s *CityGatewayService) loadSettings(ctx context.Context) (cityStoredSettings, error) {
	st := cityDefaultSettings()
	if s == nil || s.db == nil {
		return st, nil
	}
	var raw []byte
	err := s.db.QueryRow(ctx,
		`SELECT value FROM server_settings WHERE key = $1`, cityGatewaySettingsKey,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &st); err != nil {
			return st, fmt.Errorf("разбор настроек городского шлюза: %w", err)
		}
	}
	if strings.TrimSpace(st.User) == "" {
		st.User = cityDefaultSettings().User
	}
	return st, nil
}

func (s *CityGatewayService) storeSettings(ctx context.Context, st cityStoredSettings) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO server_settings (key, value, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()
	`, cityGatewaySettingsKey, raw)
	return err
}

// State отдаёт настройки шлюза, участвующие камеры и журнал подключений.
func (s *CityGatewayService) State(ctx context.Context) (*CityGatewayState, error) {
	st, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	cameras, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	loads := s.readersByPath()

	out := &CityGatewayState{
		Enabled: st.Enabled,
		Addr:    st.Addr,
		Port:    cityGatewayPort,
		Allow:   st.Allow,
		User:    st.User,
		Cameras: []CityCameraState{},
		Journal: s.journalList(),
	}
	if out.Allow == nil {
		out.Allow = []string{}
	}
	if st.Password != "" {
		out.Password = cityMask
		out.HasPassword = true
	}
	for i := range cameras {
		cam := cameras[i]
		cfg := cityCameraSettingsFrom(cam.Settings)
		if !cfg.Enabled {
			continue
		}
		out.Cameras = append(out.Cameras, s.cameraStateFor(st, cam, cfg, loads))
	}
	return out, nil
}

// SaveSettings сохраняет общие настройки шлюза.
//
// Пустой пароль означает «не менять»: интерфейс не отдаёт сохранённый пароль
// обратно, и сохранение формы без правки поля не должно его стирать.
func (s *CityGatewayService) SaveSettings(ctx context.Context, in CityGatewaySettings) (*CityGatewayState, error) {
	st, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}

	st.Enabled = in.Enabled

	addr := strings.TrimSpace(in.Addr)
	addr = strings.TrimSuffix(strings.TrimPrefix(addr, "rtsp://"), "/")
	if addr != "" && strings.ContainsAny(addr, " \t") {
		return nil, errors.New("адрес сервера — без пробелов, например 203.0.113.7 или nvr.example.ru")
	}
	st.Addr = addr

	allow := make([]string, 0, len(in.Allow))
	for _, raw := range in.Allow {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if err := validateCityAllowItem(item); err != nil {
			return nil, err
		}
		allow = append(allow, item)
	}
	st.Allow = allow

	if u := strings.TrimSpace(in.User); u != "" {
		if strings.ContainsAny(u, " :@/") {
			return nil, errors.New("логин для центра — без пробелов и символов : @ /")
		}
		st.User = u
	}

	if p := strings.TrimSpace(in.Password); p != "" && p != cityMask {
		if len(p) < cityPasswordMinLen {
			return nil, fmt.Errorf("пароль для центра — не короче %d символов", cityPasswordMinLen)
		}
		if strings.ContainsAny(p, " @/") {
			return nil, errors.New("в пароле не должно быть пробелов и символов @ /")
		}
		st.Password = p
	}

	if st.Enabled && st.PublisherPassword == "" {
		st.PublisherPassword = randomCityPassword()
	}

	if err := s.storeSettings(ctx, st); err != nil {
		return nil, fmt.Errorf("настройки шлюза не сохранены: %w", err)
	}

	// Включили — поднимаем потоки уже участвующих камер, выключили — снимаем
	// все: раздача выключена, и держать перекодирование незачем.
	if st.Enabled {
		s.startEnabledCameras(ctx, st)
	} else {
		s.stopAllSessions()
	}

	return s.State(ctx)
}

// CityAuthorizeResult — что делать обработчику вебхука.
func (s *CityGatewayService) Authorize(ctx context.Context, req CityAuthRequest) bool {
	st, err := s.loadSettings(ctx)

	allowed := false
	reason := ""
	if err != nil {
		reason = "настройки шлюза не прочитаны"
	} else {
		switch req.Action {
		case "publish":
			// Публикует наш же ffmpeg: он ходит по петле и знает внутренний
			// пароль, которого нет ни в интерфейсе, ни в API.
			if req.User == cityPublisherUser && st.PublisherPassword != "" &&
				subtle.ConstantTimeCompare([]byte(req.Password), []byte(st.PublisherPassword)) == 1 &&
				strings.HasPrefix(req.Path, cityPathPrefix) {
				allowed = true
			} else {
				reason = "неверный логин или пароль публикатора"
			}
		case "read":
			switch {
			case !st.Enabled:
				reason = "городской шлюз выключен"
			case !strings.HasPrefix(req.Path, cityPathPrefix):
				reason = "поток не для города"
			case st.Password == "" || req.User != st.User ||
				subtle.ConstantTimeCompare([]byte(req.Password), []byte(st.Password)) != 1:
				reason = "неверный логин или пароль"
			case !cityIPAllowed(st.Allow, req.IP):
				reason = "адрес не в белом списке"
			default:
				allowed = true
			}
		default:
			reason = "действие не разрешено"
		}
	}

	s.recordEvent(req, allowed, reason)
	if allowed {
		log.Info().Str("action", req.Action).Str("ip", req.IP).Str("path", req.Path).
			Msg("городской шлюз: доступ разрешён")
	} else {
		log.Warn().Str("action", req.Action).Str("user", req.User).Str("ip", req.IP).
			Str("path", req.Path).Str("reason", reason).
			Msg("городской шлюз: доступ запрещён")
	}
	return allowed
}

// ---------------------------------------------------------------------------
// Камера: состояние и управление

// CameraState отдаёт состояние участия камеры в городской раздаче.
func (s *CityGatewayService) CameraState(ctx context.Context, cameraID uuid.UUID) (*CityCameraState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	st, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg := cityCameraSettingsFrom(cam.Settings)
	out := s.cameraStateFor(st, *cam, cfg, s.readersByPath())
	return &out, nil
}

// StartCamera включает камеру в городскую раздачу (или меняет её профиль).
func (s *CityGatewayService) StartCamera(ctx context.Context, cameraID uuid.UUID, req CityCameraRequest) (*CityCameraState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	st, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}

	// Проверяем общие настройки до сохранения: иначе камера оказалась бы
	// «включённой», а поток в город не шёл бы, и разбираться пришлось бы по
	// журналу шлюза.
	if !st.Enabled {
		return nil, errors.New("городской шлюз выключен: сначала включите его в настройках шлюза")
	}
	if st.Password == "" {
		return nil, errors.New("не задан пароль для центра: без него шлюз никого не пустит")
	}
	if len(st.Allow) == 0 {
		return nil, errors.New("белый список адресов пуст: центр не сможет подключиться")
	}

	cfg := cityCameraSettingsFrom(cam.Settings)
	cfg.Enabled = true
	if m := strings.ToLower(strings.TrimSpace(req.Mode)); m == "copy" || m == "transcode" {
		cfg.Mode = m
	}
	if cfg.Mode == "" {
		cfg.Mode = "transcode"
	}
	if p := strings.TrimSpace(req.Profile); p != "" {
		cfg.Profile = cityProfileByID(p).ID
	}
	if cfg.Profile == "" {
		cfg.Profile = cityProfiles[0].ID
	}

	if err := s.repo.UpdateSettingsKey(ctx, cameraID, cityCameraSettingsKey, cfg); err != nil {
		return nil, fmt.Errorf("настройки камеры не сохранены: %w", err)
	}
	if err := s.ensurePublisherPassword(ctx, &st); err != nil {
		return nil, err
	}

	// Прежний процесс снимаем: оператор мог сменить профиль или режим, и
	// второй поток на тот же адрес шлюз не примет.
	s.stopSession(cameraID)
	if err := s.beginSession(cameraID, st, cityProfileByID(cfg.Profile), cfg.Mode == "copy"); err != nil {
		s.mu.Lock()
		s.errors[cameraID] = err.Error()
		s.mu.Unlock()
	}

	return s.CameraState(ctx, cameraID)
}

// StopCamera выключает камеру из городской раздачи.
func (s *CityGatewayService) StopCamera(ctx context.Context, cameraID uuid.UUID) (*CityCameraState, error) {
	cam, err := s.repo.GetByID(ctx, cameraID)
	if err != nil {
		return nil, err
	}
	cfg := cityCameraSettingsFrom(cam.Settings)
	cfg.Enabled = false
	if err := s.repo.UpdateSettingsKey(ctx, cameraID, cityCameraSettingsKey, cfg); err != nil {
		return nil, fmt.Errorf("настройки камеры не сохранены: %w", err)
	}
	s.stopSession(cameraID)
	s.mu.Lock()
	delete(s.errors, cameraID)
	s.mu.Unlock()
	return s.CameraState(ctx, cameraID)
}

// RestoreAll поднимает раздачу после перезапуска сервера: камеры, которые
// оператор включил, должны продолжить отдаваться центру без его участия.
func (s *CityGatewayService) RestoreAll(ctx context.Context) {
	st, err := s.loadSettings(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("городской шлюз: настройки не прочитаны, раздача не восстановлена")
		return
	}
	if !st.Enabled {
		return
	}
	s.startEnabledCameras(ctx, st)
}

func (s *CityGatewayService) startEnabledCameras(ctx context.Context, st cityStoredSettings) {
	cameras, err := s.repo.List(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("городской шлюз: список камер не прочитан")
		return
	}
	if err := s.ensurePublisherPassword(ctx, &st); err != nil {
		log.Warn().Err(err).Msg("городской шлюз: пароль публикатора не сохранён")
		return
	}
	for i := range cameras {
		cam := cameras[i]
		cfg := cityCameraSettingsFrom(cam.Settings)
		if !cfg.Enabled {
			continue
		}
		if err := s.beginSession(cam.ID, st, cityProfileByID(cfg.Profile), cfg.Mode == "copy"); err != nil {
			log.Warn().Err(err).Str("camera_id", cam.ID.String()[:8]).
				Msg("городской шлюз: поток камеры не восстановлен")
		}
	}
}

// ensurePublisherPassword заводит внутренний пароль публикатора, если его ещё
// нет, и сохраняет настройки.
func (s *CityGatewayService) ensurePublisherPassword(ctx context.Context, st *cityStoredSettings) error {
	if st.PublisherPassword != "" {
		return nil
	}
	st.PublisherPassword = randomCityPassword()
	if err := s.storeSettings(ctx, *st); err != nil {
		return fmt.Errorf("внутренний пароль шлюза не сохранён: %w", err)
	}
	return nil
}

func (s *CityGatewayService) cameraStateFor(st cityStoredSettings, cam domain.Camera, cfg cityCameraSettings, loads map[string]cityPathLoad) CityCameraState {
	prof := cityProfileByID(cfg.Profile)
	path := cityPathPrefix + cam.ID.String()

	out := CityCameraState{
		CameraID:       cam.ID.String(),
		Name:           cam.Name,
		Enabled:        cfg.Enabled,
		Mode:           cfg.Mode,
		Profile:        prof.ID,
		Path:           path,
		Profiles:       cityProfiles,
		GatewayEnabled: st.Enabled,
		HasPassword:    st.Password != "",
		AllowEmpty:     len(st.Allow) == 0,
	}
	if out.Mode != "copy" {
		out.Mode = "transcode"
	}

	s.mu.Lock()
	sess := s.sessions[cam.ID]
	lastErr := s.errors[cam.ID]
	s.mu.Unlock()

	if sess != nil {
		started := sess.started
		out.Running = true
		out.StartedAt = &started
	} else if cfg.Enabled {
		out.Error = lastErr
	}

	if load, ok := loads[path]; ok {
		out.Readers = len(load.Readers)
		out.BytesSent = load.BytesSent
		for _, r := range load.Readers {
			out.ReaderAddrs = append(out.ReaderAddrs, r.Addr)
		}
	}

	if st.Addr != "" {
		out.URL = fmt.Sprintf("rtsp://%s:%s@%s:%d/%s", st.User, cityMask, st.Addr, cityGatewayPort, path)
	}
	out.FormText = cityFormText(cam.Name, st, prof, out.Mode, path)
	return out
}

// cityFormText — готовый текст для формы подключения к ЕЦХД.
func cityFormText(camName string, st cityStoredSettings, prof CityProfile, mode, path string) string {
	host := st.Addr
	if host == "" {
		host = "<публичный адрес сервера>"
	}
	user := st.User
	if user == "" {
		user = "city"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Камера: %s\n", camName)
	fmt.Fprintf(&b, "Адрес: rtsp://%s:%d/%s\n", host, cityGatewayPort, path)
	fmt.Fprintf(&b, "Логин: %s\n", user)
	b.WriteString("Пароль: выдаётся отдельно\n")
	b.WriteString("Протокол: RTSP, транспорт TCP\n")
	if mode == "copy" {
		b.WriteString("Кодек: H.264 Baseline (поток камеры без перекодирования)\n")
		b.WriteString("Разрешение и частота кадров: параметры камеры\n")
	} else {
		b.WriteString("Кодек: H.264 Baseline\n")
		fmt.Fprintf(&b, "Разрешение: %d×%d\n", prof.Width, prof.Height)
		fmt.Fprintf(&b, "Частота кадров: %d к/с\n", prof.FPS)
		fmt.Fprintf(&b, "Битрейт: %.1f Мбит/с (CBR)\n", float64(prof.BitrateK)/1000)
	}
	b.WriteString("Звук: нет\n")
	b.WriteString("Ключевые кадры: каждые 2 с\n")
	return b.String()
}

// ---------------------------------------------------------------------------
// Публикация потока в шлюз

func (s *CityGatewayService) beginSession(cameraID uuid.UUID, st cityStoredSettings, prof CityProfile, copyVideo bool) error {
	// Прежний процесс на эту камеру обязательно снимаем: второй поток в тот
	// же путь шлюз не примет, а лишний ffmpeg остался бы без присмотра.
	s.stopSession(cameraID)

	source := fmt.Sprintf("rtsp://%s/%s", s.go2rtcRTSP, cameraID)
	path := cityPathPrefix + cameraID.String()
	target := fmt.Sprintf("rtsp://%s:%s@127.0.0.1:%d/%s",
		cityPublisherUser, st.PublisherPassword, cityGatewayPort, path)

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "ffmpeg", cityFFmpegArgs(source, target, prof, copyVideo)...)
	tail := newTailBuffer(broadcastStderrLimit)
	cmd.Stderr = tail

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("не удалось запустить ffmpeg: %w", err)
	}

	session := &citySession{
		cameraID: cameraID,
		cmd:      cmd,
		cancel:   cancel,
		started:  time.Now(),
		target:   maskCityTarget(target),
		stderr:   tail,
	}

	s.mu.Lock()
	s.sessions[cameraID] = session
	delete(s.errors, cameraID)
	s.mu.Unlock()

	log.Info().Str("camera_id", cameraID.String()[:8]).Str("target", session.target).
		Bool("copy", copyVideo).Msg("городской шлюз: поток опубликован")

	go s.watch(cameraID, session, ctx)
	return nil
}

func (s *CityGatewayService) watch(cameraID uuid.UUID, session *citySession, ctx context.Context) {
	err := session.cmd.Wait()

	s.mu.Lock()
	current, ok := s.sessions[cameraID]
	// Сессию могла сменить другая (смена профиля, восстановление): её ошибка
	// уже история, и показывать её в карточке нельзя.
	replaced := ok && current != session
	if ok && current == session {
		delete(s.sessions, cameraID)
	}
	stopped := ctx.Err() != nil
	if !stopped && !replaced {
		reason := session.stderr.String()
		if reason == "" && err != nil {
			reason = err.Error()
		}
		s.errors[cameraID] = explainCityFailure(reason)
	}
	s.mu.Unlock()

	if stopped {
		log.Info().Str("camera_id", cameraID.String()[:8]).Str("target", session.target).
			Msg("городской шлюз: публикация остановлена")
		return
	}
	log.Warn().Err(err).Str("camera_id", cameraID.String()[:8]).Str("target", session.target).
		Dur("elapsed", time.Since(session.started)).Str("ffmpeg", session.stderr.String()).
		Msg("городской шлюз: публикация завершилась")
}

func (s *CityGatewayService) stopSession(cameraID uuid.UUID) {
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

func (s *CityGatewayService) stopAllSessions() {
	s.mu.Lock()
	ids := make([]uuid.UUID, 0, len(s.sessions))
	for id := range s.sessions {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.stopSession(id)
	}
}

// cityFFmpegArgs — аргументы публикации нормированного потока в шлюз.
//
// Профиль обязателен: ЕЦХД просит H.264 Baseline, а камеры отдают main/high и
// нередко 2K/4K. Ограничения профиля: без B-кадров (baseline их не допускает),
// ключевой кадр раз в две секунды, постоянный битрейт — центр считает нагрузку
// по заявленному битрейту.
func cityFFmpegArgs(source, target string, prof CityProfile, copyVideo bool) []string {
	args := []string{
		"-hide_banner",
		"-loglevel", "warning",
		"-nostdin",
		// TCP: по UDP в сети с камерами теряются пакеты, и поток до города
		// доходит с квадратами.
		"-rtsp_transport", "tcp",
		"-i", source,
	}
	if copyVideo {
		// Камера уже отдаёт Baseline в допустимом разрешении: копируем поток
		// как есть, процессор не тратится.
		args = append(args, "-c:v", "copy", "-an")
	} else {
		args = append(args,
			"-vf", fmt.Sprintf("scale=%d:%d", prof.Width, prof.Height),
			"-r", strconv.Itoa(prof.FPS),
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-profile:v", "baseline",
			"-level", prof.level,
			"-pix_fmt", "yuv420p",
			"-g", strconv.Itoa(prof.FPS*2),
			"-b:v", fmt.Sprintf("%dk", prof.BitrateK),
			"-minrate", fmt.Sprintf("%dk", prof.BitrateK),
			"-maxrate", fmt.Sprintf("%dk", prof.BitrateK),
			"-bufsize", fmt.Sprintf("%dk", prof.BitrateK*2),
			// Звук в город не идёт: требования ЕЦХД — только видео, а Opus и
			// G.711 городские декодеры не понимают.
			"-an",
		)
	}
	args = append(args, "-f", "rtsp", "-rtsp_transport", "tcp", target)
	return args
}

// maskCityTarget скрывает пароль публикатора в адресе для журнала.
func maskCityTarget(target string) string {
	scheme := "://"
	i := strings.Index(target, scheme)
	if i < 0 {
		return target
	}
	rest := target[i+len(scheme):]
	at := strings.Index(rest, "@")
	if at < 0 {
		return target
	}
	colon := strings.Index(rest[:at], ":")
	if colon < 0 {
		return target
	}
	return target[:i+len(scheme)] + rest[:colon+1] + cityMask + rest[at:]
}

func explainCityFailure(stderr string) string {
	text := strings.TrimSpace(stderr)
	if text == "" {
		return "ffmpeg завершился без сообщения"
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "connection refused"):
		return "шлюз недоступен (порт 9785 закрыт?): " + firstLine(text)
	case strings.Contains(lower, "unauthorized") || strings.Contains(lower, "401"):
		return "шлюз не принял публикацию: " + firstLine(text)
	case strings.Contains(lower, "already publishing") || strings.Contains(lower, "already exists"):
		return "этот поток уже публикуется в шлюз: " + firstLine(text)
	}
	return firstLine(text)
}

// ---------------------------------------------------------------------------
// Читатели потока (из API шлюза)

// readersByPath опрашивает API шлюза и возвращает, кто сейчас забирает потоки.
//
// Ошибки не считаются отказом: шлюз может быть ещё не запущен или выключен —
// тогда просто нет читателей, и карточка показывает «никто не забирает».
func (s *CityGatewayService) readersByPath() map[string]cityPathLoad {
	out := map[string]cityPathLoad{}
	if s == nil || s.client == nil {
		return out
	}
	resp, err := s.client.Get(cityGatewayAPI + "/v3/rtspsessions/list")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	var payload struct {
		Items []struct {
			Created    string `json:"created"`
			RemoteAddr string `json:"remoteAddr"`
			State      string `json:"state"`
			Path       string `json:"path"`
			BytesSent  int64  `json:"bytesSent"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return out
	}
	for _, it := range payload.Items {
		if it.State != "read" || it.Path == "" {
			continue
		}
		addr := it.RemoteAddr
		if host, _, err := net.SplitHostPort(it.RemoteAddr); err == nil {
			addr = host
		}
		since, _ := time.Parse(time.RFC3339Nano, it.Created)
		load := out[it.Path]
		load.Readers = append(load.Readers, cityReader{Addr: addr, Since: since, BytesSent: it.BytesSent})
		load.BytesSent += it.BytesSent
		out[it.Path] = load
	}
	return out
}

// ---------------------------------------------------------------------------
// Журнал подключений

func (s *CityGatewayService) recordEvent(req CityAuthRequest, allowed bool, reason string) {
	// Пустой логин — это не попытка подключения, а первый заход RTSP-клиента
	// без учётных данных: сервер сам предлагает представиться. В журнал не
	// пишем, иначе он весь был бы из таких строк.
	if strings.TrimSpace(req.User) == "" {
		return
	}
	ev := CityAuthEvent{
		At:      time.Now(),
		Action:  req.Action,
		User:    req.User,
		IP:      req.IP,
		Path:    req.Path,
		Allowed: allowed,
		Reason:  reason,
	}
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	// Свежее — сверху.
	s.journal = append([]CityAuthEvent{ev}, s.journal...)
	if len(s.journal) > cityJournalLimit {
		s.journal = s.journal[:cityJournalLimit]
	}
}

func (s *CityGatewayService) journalList() []CityAuthEvent {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	out := make([]CityAuthEvent, len(s.journal))
	copy(out, s.journal)
	return out
}

// ---------------------------------------------------------------------------
// Вспомогательное

type cityCameraSettings struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	Profile string `json:"profile"`
}

func cityCameraSettingsFrom(settings map[string]any) cityCameraSettings {
	var out cityCameraSettings
	if settings == nil {
		return out
	}
	raw, ok := settings[cityCameraSettingsKey].(map[string]any)
	if !ok {
		return out
	}
	out.Enabled, _ = raw["enabled"].(bool)
	out.Mode, _ = raw["mode"].(string)
	out.Profile, _ = raw["profile"].(string)
	return out
}

// cityIPAllowed — входит ли адрес в белый список. В списке встречаются и
// отдельные адреса, и сети (CIDR): центр обычно приходит из своей сети.
func cityIPAllowed(allow []string, rawIP string) bool {
	ip := net.ParseIP(strings.TrimSpace(rawIP))
	if ip == nil {
		return false
	}
	for _, item := range allow {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(ip) {
				return true
			}
			continue
		}
		if allowed := net.ParseIP(item); allowed != nil && allowed.Equal(ip) {
			return true
		}
	}
	return false
}

func validateCityAllowItem(item string) error {
	if strings.Contains(item, "/") {
		if _, _, err := net.ParseCIDR(item); err != nil {
			return fmt.Errorf("адрес %q не похож на сеть вида 10.0.0.0/24", item)
		}
		return nil
	}
	if net.ParseIP(item) == nil {
		return fmt.Errorf("адрес %q не похож на IP (например 203.0.113.7) или сеть 203.0.113.0/24", item)
	}
	return nil
}

// randomCityPassword — внутренний пароль публикатора (48 шестнадцатеричных
// символов). Он не показывается людям, поэтому его можно не запоминать.
func randomCityPassword() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		// Крайне маловероятно; лучше слабый пароль, чем неработающий шлюз.
		return fmt.Sprintf("pub%dx", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
