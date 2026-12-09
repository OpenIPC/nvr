package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/nvr/backend/internal/domain"
)

// PTZAutoSettings — авто-возврат камеры в домашний пресет.
//
// Это первая ступень слежения: даже без ведения цели камера перестаёт
// «смотреть не туда». Настройки лежат в cameras.settings.ptz_auto, чтобы
// не менять схему ради двух полей.
type PTZAutoSettings struct {
	Enabled bool `json:"enabled"`
	// HomePreset — токен пресета, в который возвращаемся.
	HomePreset string `json:"home_preset"`
	// ReturnDelaySec — сколько секунд ждать после последнего движения.
	ReturnDelaySec int `json:"return_delay_sec"`
	// RememberHome — снять текущее положение камеры как домашнее.
	//
	// Без явного флага сохранение любых настроек перезаписывало бы дом
	// текущим положением: владелец меняет задержку, а камера в этот
	// момент смотрит в сторону, и «дом» уезжает вместе с ней.
	RememberHome bool `json:"remember_home,omitempty"`
	// HasHome — в настройках сохранены координаты дома.
	//
	// Возврат по координатам — основной путь: на Vivotek SD9364 список
	// пресетов то пуст, то содержит один токен, а пресет, сохранённый
	// через ONVIF, камера может хранить под другим именем. GetStatus же
	// и AbsoluteMove работают всегда.
	HasHome  bool    `json:"has_home,omitempty"`
	HomePan  float64 `json:"home_pan,omitempty"`
	HomeTilt float64 `json:"home_tilt,omitempty"`
	HomeZoom float64 `json:"home_zoom,omitempty"`
}

// ErrBadPreset — домашний пресет не существует на камере. Отдельная
// ошибка нужна, чтобы API ответил 400, а не 502: это ошибка настроек,
// а не сбой камеры.
var ErrBadPreset = errors.New("домашний пресет не найден")

// retryBackoff — пауза между попытками возврата, если камера отвергла
// пресет. Пять секунд из основного тика тут не годятся: ошибка не в
// связи, а в настройках, и повтор каждые 5 секунд ничего не изменит.
const retryBackoff = 60 * time.Second

// PTZAutoState — настройки и текущее состояние для интерфейса.
type PTZAutoState struct {
	Settings PTZAutoSettings `json:"settings"`
	// LastActivity — когда камеру последний раз двигали (в этом процессе).
	LastActivity *time.Time `json:"last_activity,omitempty"`
	AtHome       bool       `json:"at_home"`
}

type ptzAutoCameraState struct {
	lastActivity time.Time
	atHome       bool
	// retryAfter — пауза после неудачного возврата. Без неё камера без
	// пресетов (или с неверным токеном) получала бы GotoPreset каждые
	// 5 секунд и засыпала журнал одинаковыми ошибками, но так и не
	// вернулась бы на место.
	retryAfter time.Time
}

// PTZAutoService возвращает камеру в домашний пресет после простоя.
type PTZAutoService struct {
	cameras *CameraService
	// track — слежение за человеком. Занятую камеру авто-возврат не
	// трогает: иначе она уедет домой прямо посреди ведения цели.
	track *PTZTrackService

	mu    sync.Mutex
	state map[uuid.UUID]*ptzAutoCameraState
	// tickEvery — период проверки. Пять секунд достаточно: возврат не
	// обязан быть мгновенным, а частые команды дёргали бы механику.
	tickEvery time.Duration
}

// SetTrack связывает авто-возврат с трекером. Вызывается один раз при
// сборке сервисов, до запуска циклов.
func (s *PTZAutoService) SetTrack(track *PTZTrackService) {
	s.track = track
}

// NewPTZAutoService создаёт сервис.
func NewPTZAutoService(cameras *CameraService) *PTZAutoService {
	return &PTZAutoService{
		cameras:   cameras,
		state:     make(map[uuid.UUID]*ptzAutoCameraState),
		tickEvery: 5 * time.Second,
	}
}

// Run запускает цикл возврата. Останавливается вместе с процессом.
func (s *PTZAutoService) Run(ctx context.Context) {
	// При старте останавливаем все PTZ-камеры: после падения бэкенда
	// ContinuousMove мог оставить камеру в движении, и таймер остановки
	// умер вместе с процессом.
	s.stopAllPTZ(ctx)

	ticker := time.NewTicker(s.tickEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

// stopAllPTZ отправляет Stop всем камерам с признаком PTZ.
func (s *PTZAutoService) stopAllPTZ(ctx context.Context) {
	cams, err := s.cameras.repo.List(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("ptz auto: не удалось прочитать камеры для остановки")
		return
	}
	for _, cam := range cams {
		if !cameraSupportsPTZ(cam) {
			continue
		}
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.cameras.PTZStop(stopCtx, cam.ID)
		cancel()
		if err != nil {
			log.Debug().Err(err).Str("camera", cam.Name).
				Msg("ptz auto: стоп при старте не прошёл")
		}
	}
}

// tick возвращает домой камеры, которые давно не двигали.
func (s *PTZAutoService) tick(ctx context.Context) {
	cams, err := s.cameras.repo.List(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("ptz auto: не удалось прочитать камеры")
		return
	}

	now := time.Now()
	for _, cam := range cams {
		settings := ptzAutoSettingsFromCamera(cam)
		if !settings.Enabled {
			continue
		}
		// Без координат и без пресета возвращаться некуда.
		if !settings.HasHome && strings.TrimSpace(settings.HomePreset) == "" {
			continue
		}

		st := s.cameraState(cam.ID)
		s.mu.Lock()
		// Первое наблюдение камеры: считаем, что её только что трогали,
		// иначе после старта сервера она поехала бы домой без причины.
		if st.lastActivity.IsZero() {
			st.lastActivity = now
		}
		atHome := st.atHome
		last := st.lastActivity
		retryAfter := st.retryAfter
		s.mu.Unlock()

		if atHome {
			continue
		}
		if now.Before(retryAfter) {
			continue
		}
		// Камера ведёт цель: авто-возврат молчит. Таймер простоя в этот
		// момент не имеет смысла — камера работает не сама по себе.
		if s.track != nil && s.track.Busy(cam.ID) {
			continue
		}
		delay := time.Duration(settings.ReturnDelaySec) * time.Second
		if delay <= 0 {
			delay = 15 * time.Second
		}
		if now.Sub(last) < delay {
			continue
		}

		gotoCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		usedPreset, err := s.returnHome(gotoCtx, cam, settings)
		cancel()
		if err != nil {
			s.mu.Lock()
			// Через минуту пробуем снова: камеру могли перезагрузить
			// или пресет могли создать только сейчас.
			st.retryAfter = now.Add(retryBackoff)
			s.mu.Unlock()
			log.Warn().Err(err).Str("camera", cam.Name).Str("preset", settings.HomePreset).
				Msg("ptz auto: не удалось вернуть камеру в домашний пресет " +
					"(проверьте, что пресет существует: у некоторых камер список пресетов пуст, " +
					"и токен в настройках недействителен)")
			continue
		}

		s.mu.Lock()
		st.atHome = true
		st.retryAfter = time.Time{}
		s.mu.Unlock()
		// Камера иногда хранит пресет под другим токеном, чем вернула при
		// сохранении (Vivotek: вернула i1, хранит i0). Запоминаем тот, что
		// действительно сработал, чтобы не повторять поиск каждый раз.
		if usedPreset != "" && usedPreset != settings.HomePreset {
			settings.HomePreset = usedPreset
			if saveErr := s.cameras.repo.UpdateSettingsKey(ctx, cam.ID, "ptz_auto", settings); saveErr != nil {
				log.Warn().Err(saveErr).Str("camera", cam.Name).
					Msg("ptz auto: не удалось сохранить найденный токен пресета")
			} else {
				log.Info().Str("camera", cam.Name).Str("preset", usedPreset).
					Msg("ptz auto: в настройки записан действующий токен пресета")
			}
		}
	}
}

// MarkActivity сообщает, что камеру двигали вручную.
func (s *PTZAutoService) MarkActivity(id uuid.UUID) {
	st := s.cameraState(id)
	s.mu.Lock()
	st.lastActivity = time.Now()
	st.atHome = false
	s.mu.Unlock()
}

// MarkHome отмечает, что камера уже в домашней позиции.
func (s *PTZAutoService) MarkHome(id uuid.UUID) {
	st := s.cameraState(id)
	s.mu.Lock()
	st.atHome = true
	s.mu.Unlock()
}

// State отдаёт настройки и состояние камеры.
func (s *PTZAutoService) State(ctx context.Context, id uuid.UUID) (*PTZAutoState, error) {
	cam, err := s.cameras.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	st := s.cameraState(id)
	s.mu.Lock()
	last := st.lastActivity
	atHome := st.atHome
	s.mu.Unlock()

	out := &PTZAutoState{
		Settings: ptzAutoSettingsFromCamera(*cam),
		AtHome:   atHome,
	}
	if !last.IsZero() {
		out.LastActivity = &last
	}
	return out, nil
}

// SetSettings сохраняет настройки авто-возврата.
func (s *PTZAutoService) SetSettings(ctx context.Context, id uuid.UUID, in PTZAutoSettings) (*PTZAutoSettings, error) {
	in.HomePreset = strings.TrimSpace(in.HomePreset)
	if in.ReturnDelaySec <= 0 {
		in.ReturnDelaySec = 15
	}
	if in.ReturnDelaySec < 5 {
		in.ReturnDelaySec = 5
	}
	if in.ReturnDelaySec > 3600 {
		in.ReturnDelaySec = 3600
	}

	// Проверяем пресет, но не блокируем сохранение: у Vivotek SD9364
	// GetPresets отдаёт то пустой список, то один токен, и запрет на
	// сохранение из-за этого лишил бы владельца возможности включить
	// возврат вообще. Возврат всё равно идёт по координатам.
	if in.Enabled && in.HomePreset != "" {
		if err := s.checkPreset(ctx, id, in.HomePreset); err != nil {
			log.Warn().Err(err).Str("camera_id", id.String()[:8]).
				Msg("ptz auto: пресет не подтверждён, работаю по координатам")
		}
	}

	// Координаты дома снимаем только по явному запросу: камера смотрит
	// туда, куда владелец её поставил, и это и есть дом. При обычном
	// сохранении настроек оставляем прежние координаты.
	//
	// Исключение — «запомнить дом»: его владелец нажимает именно тогда,
	// когда возврат может быть ещё выключен (сначала выставил вид, потом
	// включит). Раньше условие требовало Enabled, и запись молча
	// пропускалась: интерфейс показывал «сохранено», а дом оставался
	// старым, и камера уезжала в прежнюю точку.
	rememberHome := in.RememberHome
	if !rememberHome {
		if cam, camErr := s.cameras.repo.GetByID(ctx, id); camErr == nil {
			prev := ptzAutoSettingsFromCamera(*cam)
			in.HasHome = prev.HasHome
			in.HomePan = prev.HomePan
			in.HomeTilt = prev.HomeTilt
			in.HomeZoom = prev.HomeZoom
		}
	}
	if rememberHome || (in.Enabled && !in.HasHome) {
		// PTZStableStatus, а не PTZStatus: камера может ещё ехать после
		// команды поворота, и тогда в дом попадёт промежуточная точка.
		statusCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		status, stErr := s.cameras.PTZStableStatus(statusCtx, id)
		cancel()
		switch {
		case stErr != nil || status == nil || !status.Supports:
			if rememberHome {
				// Молча «сохранить» неверную точку хуже, чем отказать:
				// владелец уверен, что дом записан, а камера поедет не туда.
				return nil, fmt.Errorf("не удалось прочитать положение камеры: %v", stErr)
			}
			log.Warn().Err(stErr).Str("camera_id", id.String()[:8]).
				Msg("ptz auto: не удалось снять координаты дома, останется пресет")
		default:
			in.HasHome = true
			in.HomePan = status.Pan
			in.HomeTilt = status.Tilt
			in.HomeZoom = status.Zoom
			log.Info().Str("camera_id", id.String()[:8]).
				Float64("pan", in.HomePan).Float64("tilt", in.HomeTilt).
				Msg("ptz auto: домашнее положение записано")
		}
	}
	in.RememberHome = false

	if err := s.cameras.repo.UpdateSettingsKey(ctx, id, "ptz_auto", in); err != nil {
		return nil, err
	}

	// Новые настройки — новое состояние: если включили возврат, таймер
	// начинается сейчас, а не с прошлого движения.
	s.MarkActivity(id)
	if !in.Enabled || rememberHome {
		// Камера уже стоит в домашней точке — она только что её и задала.
		s.MarkHome(id)
	}
	return &in, nil
}

// returnHome ставит камеру в домашнюю точку.
//
// Сначала — по сохранённым координатам: это срабатывает на любой камере
// и не зависит от того, отдаёт ли она список пресетов. Пресет остаётся
// запасным путём для камер, у которых координаты снять не удалось.
// Возвращает токен пресета, если возврат шёл через него.
func (s *PTZAutoService) returnHome(ctx context.Context, cam domain.Camera, settings PTZAutoSettings) (string, error) {
	if settings.HasHome {
		if err := s.cameras.PTZAbsoluteMove(ctx, cam.ID, settings.HomePan, settings.HomeTilt, settings.HomeZoom, 0.5); err == nil {
			log.Info().Str("camera", cam.Name).Float64("pan", settings.HomePan).
				Float64("tilt", settings.HomeTilt).
				Msg("ptz auto: камера возвращена в домашнюю точку по координатам")
			return "", nil
		} else {
			log.Warn().Err(err).Str("camera", cam.Name).
				Msg("ptz auto: возврат по координатам не удался, пробую пресет")
		}
	}
	if strings.TrimSpace(settings.HomePreset) == "" {
		return "", fmt.Errorf("нет ни координат, ни пресета для возврата")
	}
	token, err := s.cameras.PTZGotoPresetFallback(ctx, cam.ID, settings.HomePreset)
	if err != nil {
		return "", err
	}
	log.Info().Str("camera", cam.Name).Str("preset", token).
		Msg("ptz auto: камера возвращена в домашний пресет")
	return token, nil
}

// checkPreset проверяет, что токен домашнего пресета существует на камере.
func (s *PTZAutoService) checkPreset(ctx context.Context, id uuid.UUID, token string) error {
	presets, err := s.cameras.PTZPresets(ctx, id)
	if err != nil {
		// Камера может не поддерживать пресеты или быть недоступна —
		// тогда проверять нечего, пусть решает ошибка при возврате.
		log.Debug().Err(err).Str("camera_id", id.String()[:8]).
			Msg("ptz auto: не удалось прочитать пресеты для проверки")
		return nil
	}
	for _, p := range presets {
		if p.Token == token {
			return nil
		}
	}

	names := make([]string, 0, len(presets))
	for _, p := range presets {
		name := p.Name
		if name == "" {
			name = p.Token
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		// Пустой ответ GetPresets ещё не значит, что пресета нет: Vivotek
		// SD9364 отдавал пустой список, хотя GotoPreset с токеном
		// camctrl_c0_preset_i0 выполнялся успешно. Блокировать сохранение
		// на основании такого ответа нельзя.
		log.Debug().Str("camera_id", id.String()[:8]).
			Msg("ptz auto: камера не вернула список пресетов, проверка пропущена")
		return nil
	}
	return fmt.Errorf("%w: %q, доступны: %s", ErrBadPreset, token, strings.Join(names, ", "))
}

func (s *PTZAutoService) cameraState(id uuid.UUID) *ptzAutoCameraState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state[id]
	if !ok {
		st = &ptzAutoCameraState{}
		s.state[id] = st
	}
	return st
}

// ptzAutoSettingsFromCamera разбирает JSONB-настройку с умолчаниями.
func ptzAutoSettingsFromCamera(cam domain.Camera) PTZAutoSettings {
	out := PTZAutoSettings{ReturnDelaySec: 15}
	raw, ok := cam.Settings["ptz_auto"]
	if !ok || raw == nil {
		return out
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return out
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return PTZAutoSettings{ReturnDelaySec: 15}
	}
	if out.ReturnDelaySec <= 0 {
		out.ReturnDelaySec = 15
	}
	return out
}

// cameraSupportsPTZ — признак, который ставится при добавлении камеры.
func cameraSupportsPTZ(cam domain.Camera) bool {
	if v, ok := cam.Settings["ptz"].(bool); ok {
		return v
	}
	return false
}
