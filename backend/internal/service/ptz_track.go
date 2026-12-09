package service

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/live"
)

// PTZTrackSettings — базовое слежение за человеком.
//
// Это вторая ступень: камера уже возвращается домой (этап 1), а теперь
// сама ведёт цель. Управление идёт короткими RelativeMove в градусах —
// команда завершается сама, поэтому потеря связи не оставит камеру
// крутиться бесконечно.
type PTZTrackSettings struct {
	Enabled bool `json:"enabled"`
	// TargetClasses — за кем следить. По умолчанию человек.
	TargetClasses []string `json:"target_classes"`
	MinConfidence float64  `json:"min_confidence"`
	// ConfirmFrames — сколько кадров подряд трек должен прожить, прежде
	// чем камера начнёт двигаться. Защита от снега и ложных рамок.
	ConfirmFrames int `json:"confirm_frames"`
	// Deadband — доля ширины кадра, внутри которой не двигаемся.
	Deadband float64 `json:"deadband"`
	// MaxStepDeg — предел одного шага; не даём камере «прыгнуть».
	MaxStepDeg float64 `json:"max_step_deg"`
	Speed      float64 `json:"speed"`
	// HFOVDeg/VFOVDeg — угол обзора при текущем зуме. Нужен, чтобы
	// перевести смещение рамки в градусы.
	HFOVDeg float64 `json:"hfov_deg"`
	VFOVDeg float64 `json:"vfov_deg"`
	// PanSign/TiltSign — направление осей. Меняются автоматически, если
	// камера начала уводить цель из кадра.
	PanSign  float64 `json:"pan_sign"`
	TiltSign float64 `json:"tilt_sign"`
	// LostFrames — сколько обновлений без цели ждать до остановки,
	// если доигрывание выключено.
	LostFrames int `json:"lost_frames"`
	// CoastTicks — сколько тактов доигрывать движение после потери.
	CoastTicks int `json:"coast_ticks"`
	// SearchSteps — сколько шагов занимает обзорный поиск;
	// SearchStepDeg — размер шага в градусах.
	SearchSteps   int     `json:"search_steps"`
	SearchStepDeg float64 `json:"search_step_deg"`
	SearchSpeed   float64 `json:"search_speed"`
	// TeleportZones — места, где цель может уйти штатно (дверь, калитка).
	// Полигон задаётся в долях кадра и привязывается к пресету.
	TeleportZones []PTZTeleportZone `json:"teleport_zones"`

	// AutoZoom — подтягивать картинку, когда цель занимает мало места в
	// кадре, и отъезжать, когда она вплотную. Номер машины и лицо
	// разбираются на приближении, а не на общем плане.
	AutoZoom bool `json:"auto_zoom"`
	// ZoomTargetShare — какую долю высоты кадра должна занимать цель.
	// Меньше — приближаем, заметно больше — отъезжаем.
	ZoomTargetShare float64 `json:"zoom_target_share"`
	// ZoomMin/ZoomMax — границы зума в generic-пространстве ONVIF (0..1).
	// Верхняя нужна, потому что на пределе оптики картинка мылится и
	// детектор перестаёт ловить человека.
	ZoomMin  float64 `json:"zoom_min"`
	ZoomMax  float64 `json:"zoom_max"`
	ZoomStep float64 `json:"zoom_step"`
	// ZoomIntervalSec — как часто поправлять зум. Мотор зума медленнее
	// поворота, и дёргать его на каждом кадре бессмысленно.
	ZoomIntervalSec int     `json:"zoom_interval_sec"`
	ZoomSpeed       float64 `json:"zoom_speed"`
}

// PTZTeleportZone — разрешённая зона исчезновения цели.
type PTZTeleportZone struct {
	// Preset — токен пресета, для которого зона нарисована. Пусто —
	// применять при любом положении (менее точно).
	Preset string  `json:"preset"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Label  string  `json:"label"`
}

// PTZTrackState — настройки и текущее состояние для интерфейса.
type PTZTrackState struct {
	Settings PTZTrackSettings `json:"settings"`
	// Mode: idle, candidate, tracking, coasting, searching, paused.
	Mode            string     `json:"mode"`
	TrackID         int        `json:"track_id,omitempty"`
	CandidateFrames int        `json:"candidate_frames"`
	LastSeen        *time.Time `json:"last_seen,omitempty"`
}

const (
	// signMistakeStep и signMistakeZone — порог подозрения на неверный
	// знак оси. Порог намеренно грубый: человек, который идёт сам, тоже
	// уходит от центра кадра, и по одному кадру нельзя отличить его
	// движение от ошибки направления. Меняем ось только когда цель почти
	// вышла из кадра.
	signMistakeStep = 0.12
	signMistakeZone = 0.22
	// closeUpShare — доля кадра по высоте, после которой цель считается
	// вплотную. У такой цели центр рамки гуляет вместе с тем, где
	// детектор обрезал фигуру: наклон по нему уводит камеру вверх, и
	// человек пропадает из кадра.
	closeUpShare = 0.6
	// busyStaleAfter — сколько без новых кадров ведение считается живым.
	busyStaleAfter = 5 * time.Second
)

type ptzTrackCameraState struct {
	mode            string // idle | candidate | tracking | paused
	candidateID     int
	candidateFrames int
	trackingID      int
	lost            int
	lastVersion     uint64
	lastSeen        time.Time
	pausedUntil     time.Time
	// Для самопроверки знака оси: если после шага цель стала дальше от
	// центра, значит направление выбрано неверно — меняем один раз.
	prevAbsErr  float64
	prevAbsErrY float64
	lastMoveDir float64
	signChecked bool
	// tiltChecked — то же для вертикали: у части камер ось наклона
	// направлена в обратную сторону, и камера уводит цель вверх.
	tiltChecked bool
	// panSign/tiltSign — выученные за сессию знаки осей.
	panSign  float64
	tiltSign float64
	// Последний шаг и последняя точка цели — для доигрывания.
	lastPanDeg   float64
	lastTiltDeg  float64
	lastCx       float64
	lastCy       float64
	coastLeft    int
	searchIndex  int
	lastActionAt time.Time
	// Базовая позиция на момент начала ведения — в неё возвращаемся,
	// когда цель потеряна. Координаты ONVIF generic (-1..1), те же,
	// что отдаёт GetStatus и принимает AbsoluteMove.
	basePan  float64
	baseTilt float64
	baseZoom float64
	hasBase  bool
	// zoomNow — текущее положение мотора зума. Держим оценку сами, чтобы
	// не спрашивать камеру перед каждой поправкой: GetStatus на медленной
	// камере занимает секунды.
	zoomNow    float64
	lastZoomAt time.Time
}

// PTZTrackService ведёт человека, используя последние рамки детектора.
type PTZTrackService struct {
	cameras *CameraService
	tracks  *live.TrackStore
	// auto — авто-возврат домой. Нужен, чтобы делиться с ним фактом
	// движения: трекер крутит камеру в обход обработчиков API, и без
	// этого таймер простоя считал камеру неподвижной и уводил её к
	// пресету прямо во время ведения цели.
	auto *PTZAutoService

	mu    sync.Mutex
	state map[uuid.UUID]*ptzTrackCameraState

	tickEvery time.Duration
}

// SetAuto связывает трекер с авто-возвратом. Вызывается один раз при
// сборке сервисов, до запуска цикла.
func (s *PTZTrackService) SetAuto(auto *PTZAutoService) {
	s.auto = auto
}

// Busy сообщает, что камера занята ведением: цель подтверждена, идёт
// доигрывание или обзорный поиск. Авто-возврат в это время камеру не
// трогает — иначе она уедет на домашний пресет прямо посреди слежения.
//
// Если ведение «зависло» без новых кадров (детектор отвалился), камера
// считается свободной: иначе она так и стояла бы с задранным объективом.
func (s *PTZTrackService) Busy(id uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state[id]
	if !ok {
		return false
	}
	switch st.mode {
	case "candidate", "tracking":
		return time.Since(st.lastSeen) < busyStaleAfter
	case "coasting", "searching":
		return time.Since(st.lastActionAt) < busyStaleAfter
	}
	return false
}

// NewPTZTrackService создаёт трекер.
func NewPTZTrackService(cameras *CameraService, tracks *live.TrackStore) *PTZTrackService {
	return &PTZTrackService{
		cameras: cameras,
		tracks:  tracks,
		state:   make(map[uuid.UUID]*ptzTrackCameraState),
		// 200 мс: детектор отдаёт треки четыре раза в секунду, и при
		// периоде 500 мс половина кадров пропускалась — команда поворота
		// приходила на полсекунды позже, чем нужно для идущего человека.
		// Ниже 200 мс опускаться нет смысла: новых кадров чаще всё равно
		// не появляется, а нагрузка на камеру растёт.
		tickEvery: 200 * time.Millisecond,
	}
}

// Run запускает цикл слежения.
func (s *PTZTrackService) Run(ctx context.Context) {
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

// Pause временно запрещает слежение: оператор взял управление.
func (s *PTZTrackService) Pause(id uuid.UUID, d time.Duration) {
	st := s.cameraState(id)
	s.mu.Lock()
	st.pausedUntil = time.Now().Add(d)
	st.mode = "paused"
	st.trackingID = 0
	st.candidateID = 0
	st.candidateFrames = 0
	// Оператор управляет камерой сам: запомненная точка старта больше не
	// актуальна, возвращать в неё нельзя.
	st.hasBase = false
	s.mu.Unlock()
}

// State отдаёт настройки и состояние.
func (s *PTZTrackService) State(ctx context.Context, id uuid.UUID) (*PTZTrackState, error) {
	cam, err := s.cameras.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	st := s.cameraState(id)

	s.mu.Lock()
	mode := st.mode
	trackID := st.trackingID
	candidate := st.candidateFrames
	lastSeen := st.lastSeen
	paused := time.Now().Before(st.pausedUntil)
	s.mu.Unlock()

	if paused {
		mode = "paused"
	}
	if mode == "" {
		mode = "idle"
	}

	out := &PTZTrackState{
		Settings:        ptzTrackSettingsFromCamera(*cam),
		Mode:            mode,
		TrackID:         trackID,
		CandidateFrames: candidate,
	}
	if !lastSeen.IsZero() {
		out.LastSeen = &lastSeen
	}
	return out, nil
}

// SetSettings сохраняет настройки слежения.
func (s *PTZTrackService) SetSettings(ctx context.Context, id uuid.UUID, in PTZTrackSettings) (*PTZTrackSettings, error) {
	in = normalizePTZTrackSettings(in)
	if err := s.cameras.repo.UpdateSettingsKey(ctx, id, "ptz_track", in); err != nil {
		return nil, err
	}

	st := s.cameraState(id)
	s.mu.Lock()
	st.mode = "idle"
	st.trackingID = 0
	st.candidateID = 0
	st.candidateFrames = 0
	st.lost = 0
	st.signChecked = false
	st.tiltChecked = false
	st.panSign = 0
	st.tiltSign = 0
	st.coastLeft = 0
	st.searchIndex = 0
	st.zoomNow = 0
	st.lastZoomAt = time.Time{}
	s.mu.Unlock()

	if !in.Enabled {
		// Выключили слежение — остановить камеру, если она шла за целью,
		// и вернуть её туда, где она стояла до начала ведения.
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = s.cameras.PTZStop(stopCtx, id)
		cancel()
		s.returnToBase(ctx, id, st)
	}
	return &in, nil
}

// tick проходит по камерам с включённым слежением.
func (s *PTZTrackService) tick(ctx context.Context) {
	if s.tracks == nil {
		return
	}
	cams, err := s.cameras.repo.List(ctx)
	if err != nil {
		return
	}

	now := time.Now()
	for _, cam := range cams {
		settings := ptzTrackSettingsFromCamera(cam)
		if !settings.Enabled {
			continue
		}

		st := s.cameraState(cam.ID)
		s.mu.Lock()
		if now.Before(st.pausedUntil) {
			st.mode = "paused"
			s.mu.Unlock()
			continue
		}
		s.mu.Unlock()

		s.step(ctx, cam, settings, st, now)
	}
}

// step обрабатывает один такт для камеры.
func (s *PTZTrackService) step(ctx context.Context, cam domain.Camera, settings PTZTrackSettings, st *ptzTrackCameraState, now time.Time) {
	snapshot, ok := s.tracks.Get(cam.ID.String())
	fresh := ok && now.Sub(snapshot.Time) < 5*time.Second

	s.mu.Lock()
	// Один и тот же кадр дважды не обрабатываем: иначе на каждом тике
	// отправляли бы одинаковую команду.
	if fresh && snapshot.Version == st.lastVersion {
		s.mu.Unlock()
		return
	}
	if fresh {
		st.lastVersion = snapshot.Version
	}
	mode := st.mode
	trackingID := st.trackingID
	lastCx := st.lastCx
	lastCy := st.lastCy
	s.mu.Unlock()

	var (
		target live.TrackBox
		found  bool
	)
	if fresh {
		if trackingID != 0 && mode == "tracking" {
			// Ищем именно свою цель: в кадре может быть несколько людей.
			target, found = findTrackByID(snapshot, trackingID, settings)
			if !found {
				// Когда камера поворачивается, кадр смещается и детектор
				// выдаёт новые track_id: своя цель «исчезает» на ровном
				// месте, и ведение срывается в поиск. Если в кадре есть
				// подходящий человек рядом с прошлым положением —
				// продолжаем вести его.
				if alt, ok := pickNearestTrack(snapshot, settings, lastCx, lastCy); ok {
					target, found = alt, true
					s.mu.Lock()
					st.trackingID = alt.TrackID
					s.mu.Unlock()
					log.Debug().Str("camera", cam.Name).
						Int("old_track", trackingID).Int("new_track", alt.TrackID).
						Msg("ptz track: цель сменила track_id после поворота")
				}
			}
		} else {
			target, found = pickTrackTarget(snapshot, settings, true)
		}
	}

	if !found {
		s.onNoTarget(ctx, cam, settings, st, now)
		return
	}

	s.onTarget(ctx, cam, snapshot, target, settings, st, now)
}

// onTarget ведёт подтверждённую цель.
func (s *PTZTrackService) onTarget(ctx context.Context, cam domain.Camera, snapshot live.TracksSnapshot,
	target live.TrackBox, settings PTZTrackSettings, st *ptzTrackCameraState, now time.Time,
) {
	s.mu.Lock()
	mode := st.mode
	switch {
	case mode == "coasting" || mode == "searching":
		// Цель нашлась во время доигрывания или обзора — берём её.
		st.trackingID = target.TrackID
		st.mode = "tracking"
		st.lost = 0
		st.coastLeft = 0
		st.searchIndex = 0
		st.lastMoveDir = 0
		st.signChecked = false
		st.tiltChecked = false
		st.lastTiltDeg = 0
		log.Info().Str("camera", cam.Name).Int("track", target.TrackID).
			Msg("ptz track: цель снова в кадре")
	case st.trackingID == 0:
		// Подтверждение: тот же track_id в нескольких кадрах подряд.
		if st.candidateID == target.TrackID {
			st.candidateFrames++
		} else {
			st.candidateID = target.TrackID
			st.candidateFrames = 1
		}
		st.mode = "candidate"
		if st.candidateFrames < settings.ConfirmFrames {
			s.mu.Unlock()
			return
		}
		st.trackingID = target.TrackID
		st.mode = "tracking"
		st.lost = 0
		st.signChecked = false
		st.tiltChecked = false
		st.lastMoveDir = 0
		st.lastTiltDeg = 0
		log.Info().Str("camera", cam.Name).Int("track", target.TrackID).
			Msg("ptz track: цель подтверждена, начинаю ведение")
	}

	if st.panSign == 0 {
		st.panSign = settings.PanSign
	}
	if st.tiltSign == 0 {
		st.tiltSign = settings.TiltSign
	}
	st.lastSeen = now
	st.lastActionAt = now
	prevAbsErr := st.prevAbsErr
	prevAbsErrY := st.prevAbsErrY
	lastMoveDir := st.lastMoveDir
	lastTiltDeg := st.lastTiltDeg
	checked := st.signChecked
	tiltChecked := st.tiltChecked
	panSign := st.panSign
	tiltSign := st.tiltSign
	s.mu.Unlock()

	// Пока цель в кадре, камера занята: сообщаем авто-возврату, что
	// простой не начался. Без этого таймер простоя отсчитывал восемь
	// секунд от последнего шага и уводил камеру к домашнему пресету,
	// стоило человеку встать в центре кадра — а домашняя точка выше,
	// поэтому человек пропадал из кадра снизу.
	if s.auto != nil {
		s.auto.MarkActivity(cam.ID)
	}

	// Точку старта запоминаем до первого шага: именно в неё вернёмся,
	// когда цель уйдёт. После первого движения она потеряна.
	s.captureBase(ctx, cam.ID, st)

	if snapshot.FrameW == 0 || snapshot.FrameH == 0 {
		return
	}
	cx := (target.X + target.W/2) / float64(snapshot.FrameW)
	cy := (target.Y + target.H/2) / float64(snapshot.FrameH)

	s.mu.Lock()
	st.lastCx = cx
	st.lastCy = cy
	s.mu.Unlock()

	ex := cx - 0.5
	ey := cy - 0.5
	absErr := math.Abs(ex)
	absErrY := math.Abs(ey)

	// Самопроверка направления по горизонтали: после шага цель оказалась
	// заметно дальше от центра — значит знак оси выбран неверно. Меняем
	// один раз за сессию и запоминаем в настройках камеры.
	if lastMoveDir != 0 && !checked {
		if absErr > prevAbsErr+signMistakeStep && absErr > signMistakeZone {
			s.mu.Lock()
			st.panSign *= -1
			st.signChecked = true
			st.lastMoveDir = 0
			newSign := st.panSign
			s.mu.Unlock()
			log.Warn().Str("camera", cam.Name).Float64("sign", newSign).
				Msg("ptz track: направление поворота было противоположным, меняю знак")
			s.saveSign(ctx, cam, "pan", newSign)
			return
		}
		s.mu.Lock()
		st.signChecked = true
		st.lastMoveDir = 0
		s.mu.Unlock()
	}

	// То же для вертикали. Раньше этой проверки не было вовсе, и на
	// камерах с обратной осью наклона ведение уводило человека вверх,
	// пока он не пропадал из кадра.
	if lastTiltDeg != 0 && !tiltChecked {
		if absErrY > prevAbsErrY+signMistakeStep && absErrY > signMistakeZone {
			s.mu.Lock()
			st.tiltSign *= -1
			st.tiltChecked = true
			st.lastTiltDeg = 0
			newSign := st.tiltSign
			s.mu.Unlock()
			log.Warn().Str("camera", cam.Name).Float64("sign", newSign).
				Msg("ptz track: наклон был в обратную сторону, меняю знак оси")
			s.saveSign(ctx, cam, "tilt", newSign)
			return
		}
		s.mu.Lock()
		st.tiltChecked = true
		st.lastTiltDeg = 0
		s.mu.Unlock()
	}

	heightShare := 0.0
	if snapshot.FrameH > 0 {
		heightShare = target.H / float64(snapshot.FrameH)
	}

	// Зум подстраиваем под размер цели: вдали человек — мелкая фигура, и
	// разобрать его можно только на приближении.
	s.maybeZoom(ctx, cam, settings, st, heightShare, now)

	if absErr <= settings.Deadband && absErrY <= settings.Deadband {
		return
	}

	s.mu.Lock()
	zoomNow := st.zoomNow
	s.mu.Unlock()
	panDeg, tiltDeg := ptzStepDeltas(ex, ey, heightShare, settings, panSign, tiltSign)
	// Угол обзора сужается вместе с зумом: без поправки шаг в градусах на
	// приближении перелетал бы цель, и она терялась бы, как раньше.
	// hfov_deg/vfov_deg в настройках заданы для широкого угла (зум 0),
	// поэтому делим на кратность, а не на приращение.
	if k := zoomMagnification(zoomNow); k > 1.05 {
		panDeg /= k
		tiltDeg /= k
	}
	// Совсем мелкие поправки не шлём: механика не любит дрожания.
	if math.Abs(panDeg) < 0.3 && math.Abs(tiltDeg) < 0.3 {
		return
	}

	moveCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err := s.cameras.PTZRelativeMove(moveCtx, cam.ID, panDeg, tiltDeg, settings.Speed)
	cancel()
	if err != nil {
		log.Warn().Err(err).Str("camera", cam.Name).
			Msg("ptz track: команда ведения не выполнена")
		s.stopAndReset(ctx, cam, st)
		return
	}

	s.mu.Lock()
	st.prevAbsErr = absErr
	st.prevAbsErrY = absErrY
	st.lastPanDeg = panDeg
	st.lastTiltDeg = tiltDeg
	if math.Abs(panDeg) > 0.5 {
		st.lastMoveDir = math.Copysign(1, panDeg)
	} else {
		st.lastMoveDir = 0
	}
	s.mu.Unlock()
}

// ptzStepDeltas переводит положение цели в кадре в смещение камеры.
//
// ex, ey — смещение центра рамки от центра кадра в долях размера кадра,
// heightShare — какую часть кадра цель занимает по высоте.
func ptzStepDeltas(ex, ey, heightShare float64, settings PTZTrackSettings, panSign, tiltSign float64) (panDeg, tiltDeg float64) {
	panDeg = clampPTZ(ex*settings.HFOVDeg*panSign, -settings.MaxStepDeg, settings.MaxStepDeg)
	if heightShare > closeUpShare {
		// Человек вплотную: рамка обрезана краем кадра, её центр уехал
		// вверх, и наклон по нему уводит камеру от человека. Ведём
		// только по горизонтали — по вертикали он и так в кадре.
		return panDeg, 0
	}
	if math.Abs(ey) > settings.Deadband {
		tiltDeg = -ey * settings.VFOVDeg * tiltSign
		tiltDeg = clampPTZ(tiltDeg, -settings.MaxStepDeg/2, settings.MaxStepDeg/2)
	}
	return panDeg, tiltDeg
}

// zoomMagnification оценивает кратность оптики по generic-позиции зума.
//
// Таблица снята с Vivotek SD9364 (20x): 0 → 1.0x, 0.1 → 1.4x, 0.2 → 1.8x,
// 0.3 → 2.3x, 0.4 → 2.9x, 0.5 → 3.7x, 0.6 → 4.9x, 0.7 → 6.8x. До 0.7 это
// почти экспонента e^(2.7·zoom), по ней и считаем; выше начинается предел
// оптики, а поправка шага там всё равно держится мёртвой зоной.
func zoomMagnification(zoom float64) float64 {
	if zoom <= 0 {
		return 1
	}
	if zoom > 1 {
		zoom = 1
	}
	return math.Exp(2.7 * zoom)
}

// zoomDeltaFor подбирает поправку зума под размер цели в кадре.
//
// Возвращает 0, если двигать нечего: цель уже нужного размера или мотор
// упёрся в границу. Гистерезис нужен, чтобы зум не гулял туда-сюда на
// каждом кадре.
func zoomDeltaFor(heightShare, zoomNow float64, settings PTZTrackSettings) float64 {
	if !settings.AutoZoom || heightShare <= 0 {
		return 0
	}
	switch {
	case heightShare < settings.ZoomTargetShare*0.85:
		// Цель мелкая — приближаем.
		if zoomNow >= settings.ZoomMax-0.001 {
			return 0
		}
		return math.Min(settings.ZoomStep, settings.ZoomMax-zoomNow)
	case heightShare > settings.ZoomTargetShare*1.3:
		// Цель крупная — отъезжаем, иначе её рамка обрезана краем кадра.
		if zoomNow <= settings.ZoomMin+0.001 {
			return 0
		}
		return -math.Min(settings.ZoomStep, zoomNow-settings.ZoomMin)
	}
	return 0
}

// maybeZoom двигает мотор зума, если цель сильно меньше или больше нужного.
func (s *PTZTrackService) maybeZoom(ctx context.Context, cam domain.Camera, settings PTZTrackSettings,
	st *ptzTrackCameraState, heightShare float64, now time.Time,
) {
	if !settings.AutoZoom {
		return
	}
	s.mu.Lock()
	if !st.lastZoomAt.IsZero() &&
		now.Sub(st.lastZoomAt) < time.Duration(settings.ZoomIntervalSec)*time.Second {
		s.mu.Unlock()
		return
	}
	zoomNow := st.zoomNow
	s.mu.Unlock()

	delta := zoomDeltaFor(heightShare, zoomNow, settings)
	if delta == 0 {
		return
	}

	zoomCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err := s.cameras.PTZRelativeZoom(zoomCtx, cam.ID, delta, settings.ZoomSpeed)
	cancel()
	if err != nil {
		log.Warn().Err(err).Str("camera", cam.Name).
			Msg("ptz track: зум не сработал")
		// Не повторяем каждую секунду: мотору зума нужно время.
		s.mu.Lock()
		st.lastZoomAt = now
		s.mu.Unlock()
		return
	}

	s.mu.Lock()
	st.lastZoomAt = now
	st.zoomNow = clampPTZ(zoomNow+delta, settings.ZoomMin, settings.ZoomMax)
	newZoom := st.zoomNow
	s.mu.Unlock()
	if s.auto != nil {
		s.auto.MarkActivity(cam.ID)
	}
	log.Info().Str("camera", cam.Name).Float64("zoom", newZoom).
		Float64("target_share", heightShare).
		Msg("ptz track: подстраиваю зум под цель")
}

// saveSign запоминает выученный знак оси в настройках камеры. Без этого
// после перезапуска сервера камера снова поедет в неверную сторону и
// потеряет цель на первых шагах.
func (s *PTZTrackService) saveSign(ctx context.Context, cam domain.Camera, axis string, sign float64) {
	settings := ptzTrackSettingsFromCamera(cam)
	if axis == "pan" {
		settings.PanSign = sign
	} else {
		settings.TiltSign = sign
	}
	if err := s.cameras.repo.UpdateSettingsKey(ctx, cam.ID, "ptz_track", settings); err != nil {
		log.Warn().Err(err).Str("camera", cam.Name).
			Msg("ptz track: не удалось сохранить знак оси в настройках камеры")
	}
}

// onNoTarget доигрывает движение и запускает обзорный поиск.
func (s *PTZTrackService) onNoTarget(ctx context.Context, cam domain.Camera, settings PTZTrackSettings, st *ptzTrackCameraState, now time.Time) {
	s.mu.Lock()
	if st.trackingID == 0 {
		st.candidateID = 0
		st.candidateFrames = 0
		if st.mode != "paused" {
			st.mode = "idle"
		}
		s.mu.Unlock()
		return
	}

	// Доигрывание и обзор идут раз в секунду, а не на каждом тике:
	// иначе за 500 мс сделали бы два шага и камера задёргалась бы.
	if now.Sub(st.lastActionAt) < 900*time.Millisecond {
		s.mu.Unlock()
		return
	}
	st.lastActionAt = now

	switch st.mode {
	case "tracking":
		// Разрешённая зона исчезновения: цель ушла в дверь/калитку,
		// искать её бессмысленно.
		if zoneContains(settings.TeleportZones, st.lastCx, st.lastCy) {
			s.mu.Unlock()
			log.Info().Str("camera", cam.Name).Msg("ptz track: цель ушла в разрешённую зону")
			s.stopAndReset(ctx, cam, st)
			return
		}

		// Не начинаем доигрывание с первого пропущенного кадра: при
		// детекции раз в секунду одиночный пропуск — обычное дело, а
		// поворот камеры сразу после него уводит её с цели.
		st.lost++
		if st.lost < settings.LostFrames {
			s.mu.Unlock()
			return
		}
		if settings.CoastTicks <= 0 {
			s.mu.Unlock()
			s.stopAndReset(ctx, cam, st)
			return
		}
		st.mode = "coasting"
		st.coastLeft = settings.CoastTicks
	case "coasting":
		// Продолжаем доигрывание.
	case "searching":
		// Продолжаем обзор.
	default:
		s.mu.Unlock()
		return
	}

	mode := st.mode
	panDeg := st.lastPanDeg
	tiltDeg := st.lastTiltDeg
	searchIndex := st.searchIndex
	s.mu.Unlock()

	switch mode {
	case "coasting":
		// Догоняем предполагаемое движение с затуханием. Если движения
		// не было (цель стояла в центре) — сразу переходим к обзору.
		stepPan := panDeg * 0.6
		stepTilt := tiltDeg * 0.6
		if math.Abs(stepPan) < 0.5 && math.Abs(stepTilt) < 0.5 {
			s.beginSearch(settings, st)
			return
		}
		if err := s.move(ctx, cam.ID, stepPan, stepTilt, settings.Speed); err != nil {
			s.stopAndReset(ctx, cam, st)
			return
		}
		s.mu.Lock()
		st.coastLeft--
		done := st.coastLeft <= 0
		s.mu.Unlock()
		if done {
			s.beginSearch(settings, st)
		}
	case "searching":
		// Обзор: N шагов вправо, 2N влево, N обратно к точке потери.
		n := settings.SearchSteps / 4
		if n < 1 {
			n = 1
		}
		dir := 1.0
		if searchIndex >= n && searchIndex < 3*n {
			dir = -1
		}
		if err := s.move(ctx, cam.ID, dir*settings.SearchStepDeg, 0, settings.SearchSpeed); err != nil {
			s.stopAndReset(ctx, cam, st)
			return
		}
		s.mu.Lock()
		st.searchIndex++
		finished := st.searchIndex >= settings.SearchSteps
		s.mu.Unlock()
		if finished {
			s.stopAndReset(ctx, cam, st)
		}
	}
}

func (s *PTZTrackService) beginSearch(settings PTZTrackSettings, st *ptzTrackCameraState) {
	if settings.SearchSteps <= 0 {
		s.mu.Lock()
		st.mode = "idle"
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	st.mode = "searching"
	st.searchIndex = 0
	st.coastLeft = 0
	s.mu.Unlock()
}

func (s *PTZTrackService) move(ctx context.Context, cameraID uuid.UUID, panDeg, tiltDeg, speed float64) error {
	moveCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.cameras.PTZRelativeMove(moveCtx, cameraID, panDeg, tiltDeg, speed); err != nil {
		log.Warn().Err(err).Str("camera_id", cameraID.String()[:8]).
			Msg("ptz track: команда движения не выполнена")
		return err
	}
	// Команда идёт мимо обработчиков API, поэтому авто-возврат нужно
	// оповестить вручную — иначе он сочтёт камеру неподвижной.
	if s.auto != nil {
		s.auto.MarkActivity(cameraID)
	}
	return nil
}

// findTrackByID ищет конкретный трек в кадре.
func findTrackByID(snapshot live.TracksSnapshot, id int, settings PTZTrackSettings) (live.TrackBox, bool) {
	for _, box := range snapshot.Boxes {
		if box.TrackID != id {
			continue
		}
		if !containsClass(settings.TargetClasses, box.Class) {
			return live.TrackBox{}, false
		}
		if box.Conf < settings.MinConfidence {
			return live.TrackBox{}, false
		}
		return box, true
	}
	return live.TrackBox{}, false
}

// zoneContains проверяет, попала ли точка в разрешённую зону.
func zoneContains(zones []PTZTeleportZone, x, y float64) bool {
	for _, z := range zones {
		if x >= z.X && x <= z.X+z.W && y >= z.Y && y <= z.Y+z.H {
			return true
		}
	}
	return false
}

func (s *PTZTrackService) stopAndReset(ctx context.Context, cam domain.Camera, st *ptzTrackCameraState) {
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = s.cameras.PTZStop(stopCtx, cam.ID)
	cancel()

	s.mu.Lock()
	st.mode = "idle"
	st.trackingID = 0
	st.candidateID = 0
	st.candidateFrames = 0
	st.lost = 0
	st.lastMoveDir = 0
	st.signChecked = false
	st.tiltChecked = false
	// Зум вернётся вместе с базовой позицией; оценку сбрасываем, чтобы
	// следующее ведение начиналось с честного положения.
	st.zoomNow = 0
	st.lastZoomAt = time.Time{}
	s.mu.Unlock()

	s.returnToBase(ctx, cam.ID, st)
}

// captureBase запоминает позицию до первого движения за целью.
//
// Без этого после потери цели некуда возвращаться: пресеты есть не на
// каждой камере (у Vivotek SD9364 их нет вовсе).
func (s *PTZTrackService) captureBase(ctx context.Context, id uuid.UUID, st *ptzTrackCameraState) {
	s.mu.Lock()
	need := !st.hasBase
	s.mu.Unlock()
	if !need {
		return
	}

	// Отдельный таймаут: GetStatus на медленной камере может занять
	// несколько секунд, и общий контекст тика тут не помощник.
	statusCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	status, err := s.cameras.PTZStatus(statusCtx, id)
	if err != nil || status == nil || !status.Supports {
		log.Debug().Err(err).Str("camera_id", id.String()[:8]).
			Msg("ptz track: не удалось запомнить исходную позицию")
		return
	}

	s.mu.Lock()
	// Пока ходили в камеру, другой тик мог уже всё записать.
	if !st.hasBase {
		st.basePan = status.Pan
		st.baseTilt = status.Tilt
		st.baseZoom = status.Zoom
		st.zoomNow = status.Zoom
		st.hasBase = true
	}
	s.mu.Unlock()
}

// returnToBase возвращает камеру домой после ведения цели.
//
// Приоритет у домашнего пресета: пользователь включал авто-возврат именно
// затем, чтобы камера смотрела в проверенный вид, а не в то место, где она
// случайно оказалась перед началом ведения. Точка старта — запасной
// вариант: пресетов на камере может не быть (Vivotek SD9364 их не отдаёт),
// а вернуть камеру всё равно нужно.
func (s *PTZTrackService) returnToBase(ctx context.Context, id uuid.UUID, st *ptzTrackCameraState) {
	s.mu.Lock()
	hasBase := st.hasBase
	pan, tilt, zoom := st.basePan, st.baseTilt, st.baseZoom
	st.hasBase = false
	s.mu.Unlock()

	if s.goHomePreset(ctx, id) {
		return
	}
	if !hasBase {
		return
	}

	// AbsoluteMove на Vivotek выполняется плавно, поэтому таймаут шире
	// обычного шага слежения.
	moveCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := s.cameras.PTZAbsoluteMove(moveCtx, id, pan, tilt, zoom, 0.5); err != nil {
		log.Warn().Err(err).Str("camera_id", id.String()[:8]).
			Msg("ptz track: возврат в исходную позицию не удался")
		return
	}
	// Камера уже на месте — сообщаем авто-возврату, чтобы он не отправлял
	// её в пресет повторно.
	if s.auto != nil {
		s.auto.MarkHome(id)
	}
	log.Info().Str("camera_id", id.String()[:8]).Msg("ptz track: камера вернулась в исходную позицию")
}

// goHomePreset переводит камеру в домашний пресет, если авто-возврат
// включён и пресет задан. Возвращает true, если камера уже дома.
func (s *PTZTrackService) goHomePreset(ctx context.Context, id uuid.UUID) bool {
	cam, err := s.cameras.repo.GetByID(ctx, id)
	if err != nil {
		return false
	}
	settings := ptzAutoSettingsFromCamera(*cam)
	if !settings.Enabled {
		return false
	}

	// Координаты дома надёжнее пресета: на Vivotek SD9364 список пресетов
	// отдаётся через раз, а токен, возвращённый при сохранении, камера
	// может хранить под другим именем.
	if settings.HasHome {
		moveCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := s.cameras.PTZAbsoluteMove(moveCtx, id, settings.HomePan, settings.HomeTilt, settings.HomeZoom, 0.5)
		cancel()
		if err == nil {
			if s.auto != nil {
				s.auto.MarkHome(id)
			}
			log.Info().Str("camera_id", id.String()[:8]).
				Msg("ptz track: камера вернулась в домашнюю точку")
			return true
		}
		log.Warn().Err(err).Str("camera_id", id.String()[:8]).
			Msg("ptz track: возврат по координатам не удался, пробую пресет")
	}

	if strings.TrimSpace(settings.HomePreset) == "" {
		return false
	}

	gotoCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	usedPreset, err := s.cameras.PTZGotoPresetFallback(gotoCtx, id, settings.HomePreset)
	cancel()
	if err != nil {
		// Пресет мог быть удалён на камере — не оставляем её повёрнутой,
		// а переходим к возврату по координатам.
		log.Warn().Err(err).Str("camera_id", id.String()[:8]).
			Str("preset", settings.HomePreset).
			Msg("ptz track: домашний пресет не сработал, возвращаю по координатам")
		return false
	}

	if s.auto != nil {
		s.auto.MarkHome(id)
	}
	log.Info().Str("camera_id", id.String()[:8]).Str("preset", usedPreset).
		Msg("ptz track: камера вернулась в домашний пресет")
	return true
}

func (s *PTZTrackService) cameraState(id uuid.UUID) *ptzTrackCameraState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state[id]
	if !ok {
		st = &ptzTrackCameraState{mode: "idle"}
		s.state[id] = st
	}
	return st
}

// pickNearestTrack выбирает подходящий трек, ближайший к указанной точке.
//
// Нужен, когда свой track_id пропал не потому, что человек ушёл, а потому
// что камера повернулась: детектор выдаёт новый номер. Выбор по близости
// не даёт перескочить на другого человека в кадре.
func pickNearestTrack(snapshot live.TracksSnapshot, settings PTZTrackSettings, cx, cy float64) (live.TrackBox, bool) {
	if snapshot.FrameW == 0 || snapshot.FrameH == 0 {
		return live.TrackBox{}, false
	}

	var best live.TrackBox
	bestDist := math.MaxFloat64
	for _, box := range snapshot.Boxes {
		if !containsClass(settings.TargetClasses, box.Class) {
			continue
		}
		if box.Conf < settings.MinConfidence {
			continue
		}
		x := (box.X + box.W/2) / float64(snapshot.FrameW)
		y := (box.Y + box.H/2) / float64(snapshot.FrameH)
		d := math.Hypot(x-cx, y-cy)
		if d < bestDist {
			bestDist = d
			best = box
		}
	}
	if bestDist == math.MaxFloat64 {
		return live.TrackBox{}, false
	}
	// 0.45 кадра — предел правдоподобного смещения за один оборот камеры.
	// Всё, что дальше, скорее посторонний человек: тогда честнее доиграть
	// и поискать, чем прыгнуть на случайного прохожего.
	if bestDist > 0.45 {
		return live.TrackBox{}, false
	}
	return best, true
}

// pickTrackTarget выбирает цель: самый крупный подходящий трек.
//
// Мелкие рамки отсекаются порогом уверенности и списком классов; снежинки
// не дают рамку person с устойчивым track_id.
func pickTrackTarget(snapshot live.TracksSnapshot, settings PTZTrackSettings, fresh bool) (live.TrackBox, bool) {
	if !fresh {
		return live.TrackBox{}, false
	}
	var best live.TrackBox
	bestArea := 0.0
	for _, box := range snapshot.Boxes {
		if box.TrackID == 0 {
			continue
		}
		if !containsClass(settings.TargetClasses, box.Class) {
			continue
		}
		if box.Conf < settings.MinConfidence {
			continue
		}
		area := box.W * box.H
		if area > bestArea {
			best = box
			bestArea = area
		}
	}
	return best, bestArea > 0
}

func containsClass(classes []string, class string) bool {
	for _, c := range classes {
		if strings.EqualFold(c, class) {
			return true
		}
	}
	return false
}

// ptzTrackSettingsFromCamera разбирает JSONB-настройку с умолчаниями.
func ptzTrackSettingsFromCamera(cam domain.Camera) PTZTrackSettings {
	out := defaultPTZTrackSettings()
	raw, ok := cam.Settings["ptz_track"]
	if !ok || raw == nil {
		return out
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return out
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return defaultPTZTrackSettings()
	}
	return normalizePTZTrackSettings(out)
}

func defaultPTZTrackSettings() PTZTrackSettings {
	return PTZTrackSettings{
		Enabled:       false,
		TargetClasses: []string{"person"},
		MinConfidence: 0.45,
		ConfirmFrames: 3,
		Deadband:      0.08,
		MaxStepDeg:    10,
		Speed:         0.35,
		HFOVDeg:       60,
		VFOVDeg:       34,
		PanSign:       1,
		TiltSign:      1,
		LostFrames:    2,
		CoastTicks:    2,
		SearchSteps:   12,
		SearchStepDeg: 15,
		SearchSpeed:   0.3,

		AutoZoom:        false,
		ZoomTargetShare: 0.30,
		ZoomMin:         0.05,
		ZoomMax:         0.55,
		ZoomStep:        0.08,
		ZoomIntervalSec: 2,
		ZoomSpeed:       0.4,
	}
}

func normalizePTZTrackSettings(in PTZTrackSettings) PTZTrackSettings {
	d := defaultPTZTrackSettings()
	if len(in.TargetClasses) == 0 {
		in.TargetClasses = d.TargetClasses
	}
	if in.MinConfidence <= 0 || in.MinConfidence > 1 {
		in.MinConfidence = d.MinConfidence
	}
	if in.ConfirmFrames < 1 {
		in.ConfirmFrames = d.ConfirmFrames
	}
	if in.ConfirmFrames > 30 {
		in.ConfirmFrames = 30
	}
	if in.Deadband <= 0 || in.Deadband > 0.4 {
		in.Deadband = d.Deadband
	}
	if in.MaxStepDeg <= 0 || in.MaxStepDeg > 45 {
		in.MaxStepDeg = d.MaxStepDeg
	}
	if in.Speed < 0.05 || in.Speed > 1 {
		in.Speed = d.Speed
	}
	if in.HFOVDeg < 5 || in.HFOVDeg > 180 {
		in.HFOVDeg = d.HFOVDeg
	}
	if in.VFOVDeg < 5 || in.VFOVDeg > 120 {
		in.VFOVDeg = d.VFOVDeg
	}
	if in.PanSign == 0 {
		in.PanSign = d.PanSign
	}
	if in.TiltSign == 0 {
		in.TiltSign = d.TiltSign
	}
	if in.LostFrames < 1 {
		in.LostFrames = d.LostFrames
	}
	if in.LostFrames > 10 {
		in.LostFrames = 10
	}
	if in.CoastTicks < 0 || in.CoastTicks > 10 {
		in.CoastTicks = d.CoastTicks
	}
	if in.SearchSteps < 0 || in.SearchSteps > 40 {
		in.SearchSteps = d.SearchSteps
	}
	if in.ZoomTargetShare < 0.1 || in.ZoomTargetShare > 0.9 {
		in.ZoomTargetShare = d.ZoomTargetShare
	}
	if in.ZoomMin < 0 || in.ZoomMin > 0.9 {
		in.ZoomMin = d.ZoomMin
	}
	if in.ZoomMax <= in.ZoomMin || in.ZoomMax > 1 {
		in.ZoomMax = d.ZoomMax
	}
	if in.ZoomStep <= 0 || in.ZoomStep > 0.5 {
		in.ZoomStep = d.ZoomStep
	}
	if in.ZoomIntervalSec < 1 || in.ZoomIntervalSec > 30 {
		in.ZoomIntervalSec = d.ZoomIntervalSec
	}
	if in.ZoomSpeed < 0.05 || in.ZoomSpeed > 1 {
		in.ZoomSpeed = d.ZoomSpeed
	}
	if in.SearchStepDeg <= 0 || in.SearchStepDeg > 90 {
		in.SearchStepDeg = d.SearchStepDeg
	}
	if in.SearchSpeed < 0.05 || in.SearchSpeed > 1 {
		in.SearchSpeed = d.SearchSpeed
	}
	return in
}
