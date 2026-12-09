package service

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/live"
)

// TestPickTrackTarget проверяет выбор цели: только человек, только
// уверенные рамки, самый крупный из подходящих. Снежинки и лица без
// track_id сюда не попадают по построению.
func TestPickTrackTarget(t *testing.T) {
	settings := defaultPTZTrackSettings()
	snapshot := live.TracksSnapshot{
		FrameW: 640,
		FrameH: 360,
		Boxes: []live.TrackBox{
			{Class: "face", TrackID: 1, Conf: 0.9, X: 10, Y: 10, W: 100, H: 100},
			{Class: "person", TrackID: 2, Conf: 0.2, X: 10, Y: 10, W: 200, H: 200},
			{Class: "person", TrackID: 3, Conf: 0.8, X: 100, Y: 50, W: 40, H: 80},
			{Class: "person", TrackID: 4, Conf: 0.9, X: 300, Y: 50, W: 120, H: 200},
		},
	}

	box, ok := pickTrackTarget(snapshot, settings, true)
	if !ok || box.TrackID != 4 {
		t.Fatalf("выбрана не та цель: %+v (ok=%v)", box, ok)
	}

	// Несвежий кадр — цели нет, даже если рамки остались в хранилище.
	if _, ok := pickTrackTarget(snapshot, settings, false); ok {
		t.Fatal("устаревший кадр не должен давать цель")
	}
}

// TestZoneContains проверяет зоны телепорта: цель у двери не ищем.
func TestZoneContains(t *testing.T) {
	zones := []PTZTeleportZone{{X: 0.8, Y: 0.4, W: 0.15, H: 0.4, Label: "дверь"}}
	if !zoneContains(zones, 0.85, 0.5) {
		t.Fatal("точка внутри зоны не распознана")
	}
	if zoneContains(zones, 0.2, 0.5) {
		t.Fatal("точка вне зоны не должна считаться телепортом")
	}
}

// TestFindTrackByID проверяет, что ведём именно свой трек, а не чужой.
func TestFindTrackByID(t *testing.T) {
	settings := defaultPTZTrackSettings()
	snapshot := live.TracksSnapshot{Boxes: []live.TrackBox{
		{Class: "person", TrackID: 5, Conf: 0.9, X: 1, Y: 1, W: 10, H: 10},
		{Class: "person", TrackID: 6, Conf: 0.9, X: 1, Y: 1, W: 20, H: 20},
	}}
	if box, ok := findTrackByID(snapshot, 5, settings); !ok || box.TrackID != 5 {
		t.Fatalf("свой трек не найден: %+v", box)
	}
	if _, ok := findTrackByID(snapshot, 7, settings); ok {
		t.Fatal("чужой/отсутствующий трек не должен находиться")
	}
}

// TestPTZTrackSettingsDefaults проверяет умолчания и ограничения.
func TestPTZTrackSettingsDefaults(t *testing.T) {
	d := defaultPTZTrackSettings()
	if len(d.TargetClasses) != 1 || d.TargetClasses[0] != "person" {
		t.Fatalf("по умолчанию цель — человек, получено %v", d.TargetClasses)
	}

	cam := domain.Camera{Settings: map[string]any{
		"ptz_track": map[string]any{
			"enabled":        true,
			"confirm_frames": float64(100), // выше предела
			"deadband":       float64(0),   // ноль недопустим
		},
	}}
	got := ptzTrackSettingsFromCamera(cam)
	if !got.Enabled || got.ConfirmFrames != 30 {
		t.Fatalf("предел подтверждения не применён: %+v", got)
	}
	if got.Deadband != d.Deadband {
		t.Fatalf("нулевая мёртвая зона должна заменяться умолчанием: %+v", got)
	}
}

// TestPickNearestTrack проверяет продолжение ведения при смене track_id.
//
// После поворота камеры детектор присваивает цели новый номер; трекер
// должен взять ближайшего к прошлому положению человека, а не любого.
func TestPickNearestTrack(t *testing.T) {
	settings := defaultPTZTrackSettings()
	settings.MinConfidence = 0.5
	snapshot := live.TracksSnapshot{
		FrameW: 640,
		FrameH: 360,
		Boxes: []live.TrackBox{
			// Дальний человек: 1/8 кадра по горизонтали.
			{Class: "person", TrackID: 10, Conf: 0.9, X: 60, Y: 50, W: 40, H: 80},
			// Ближний к прошлой точке (0.5, 0.5).
			{Class: "person", TrackID: 11, Conf: 0.9, X: 310, Y: 140, W: 40, H: 80},
			// Уверенность ниже порога — не кандидат.
			{Class: "person", TrackID: 12, Conf: 0.2, X: 300, Y: 130, W: 40, H: 80},
		},
	}

	box, ok := pickNearestTrack(snapshot, settings, 0.5, 0.5)
	if !ok || box.TrackID != 11 {
		t.Fatalf("выбран не ближайший трек: %+v (ok=%v)", box, ok)
	}

	// Человек ушёл: ближайшая рамка далеко от прошлой точки — не берём.
	if _, ok := pickNearestTrack(snapshot, settings, 0.95, 0.95); ok {
		t.Fatal("далёкую рамку нельзя считать той же целью")
	}
}

// TestPTZStepDeltasTiltSign проверяет, что знак наклона переводится в
// команду правильно. У части камер (Vivotek) ось наклона обратная: при
// sign=+1 камера уезжала вверх от человека, который стоит ниже центра
// кадра, и теряла его.
func TestPTZStepDeltasTiltSign(t *testing.T) {
	settings := defaultPTZTrackSettings()
	settings.Deadband = 0.08
	settings.VFOVDeg = 34
	settings.MaxStepDeg = 10

	// Цель ниже центра кадра: камера должна наклоняться вниз, то есть
	// команда при обратной оси (sign=-1) положительная.
	_, down := ptzStepDeltas(0, 0.2, 0.3, settings, 1, -1)
	if down <= 0 {
		t.Fatalf("при tilt_sign=-1 и цели ниже центра ожидался наклон вниз, получено %v", down)
	}
	// При прямой оси знак команды противоположный.
	_, up := ptzStepDeltas(0, 0.2, 0.3, settings, 1, 1)
	if up >= 0 {
		t.Fatalf("при tilt_sign=1 ожидался наклон вверх, получено %v", up)
	}
}

// TestPTZStepDeltasCloseUp проверяет, что по цели вплотную не наклоняемся:
// её рамка обрезана краем кадра, центр уехал вверх, и наклон уводит камеру
// от человека.
func TestPTZStepDeltasCloseUp(t *testing.T) {
	settings := defaultPTZTrackSettings()
	pan, tilt := ptzStepDeltas(-0.2, 0.3, 0.75, settings, 1, 1)
	if tilt != 0 {
		t.Fatalf("по цели вплотную наклон запрещён, получено %v", tilt)
	}
	if pan >= 0 {
		t.Fatalf("горизонталь должна вестись как обычно, получено %v", pan)
	}
}

// TestPTZStepDeltasDeadband — мелкое смещение по вертикали не двигает камеру.
func TestPTZStepDeltasDeadband(t *testing.T) {
	settings := defaultPTZTrackSettings()
	settings.Deadband = 0.1
	if _, tilt := ptzStepDeltas(0, 0.05, 0.3, settings, 1, 1); tilt != 0 {
		t.Fatalf("внутри мёртвой зоны наклон не нужен, получено %v", tilt)
	}
}

// TestBusyOnlyWhileTracking проверяет, что авто-возврат не трогает камеру,
// которая ведёт цель, но не ждёт её вечно: если кадры перестали приходить,
// камера считается свободной.
func TestBusyOnlyWhileTracking(t *testing.T) {
	s := NewPTZTrackService(nil, nil)
	id := uuid.New()
	if s.Busy(id) {
		t.Fatal("камера без состояния не может быть занята")
	}
	st := s.cameraState(id)
	s.mu.Lock()
	st.mode = "tracking"
	st.lastSeen = time.Now()
	s.mu.Unlock()
	if !s.Busy(id) {
		t.Fatal("ведение цели должно считаться занятостью")
	}
	s.mu.Lock()
	st.lastSeen = time.Now().Add(-time.Minute)
	s.mu.Unlock()
	if s.Busy(id) {
		t.Fatal("зависшее ведение не должно блокировать авто-возврат")
	}
}

// TestZoomDeltaFor — авто-зум приближает мелкую цель и отъезжает от
// крупной, но не выходит за границы мотора.
func TestZoomDeltaFor(t *testing.T) {
	settings := defaultPTZTrackSettings()
	settings.AutoZoom = true
	settings.ZoomTargetShare = 0.30
	settings.ZoomStep = 0.08
	settings.ZoomMin = 0.05
	settings.ZoomMax = 0.55

	// Человек далеко: рамка занимает пятую часть нужного — приближаем.
	if d := zoomDeltaFor(0.05, 0.2, settings); d <= 0 {
		t.Fatalf("мелкую цель нужно приближать, получено %v", d)
	}
	// Цель уже нужного размера — мотор не трогаем.
	if d := zoomDeltaFor(0.30, 0.2, settings); d != 0 {
		t.Fatalf("цель нужного размера — зум не двигаем, получено %v", d)
	}
	// Цель вплотную — отъезжаем.
	if d := zoomDeltaFor(0.85, 0.2, settings); d >= 0 {
		t.Fatalf("крупную цель нужно отдалять, получено %v", d)
	}
	// Уперлись в верхнюю границу — поправки нет.
	if d := zoomDeltaFor(0.05, 0.55, settings); d != 0 {
		t.Fatalf("за пределом зума поправки быть не должно, получено %v", d)
	}
	// Авто-зум выключен — не двигаем вовсе.
	settings.AutoZoom = false
	if d := zoomDeltaFor(0.05, 0.2, settings); d != 0 {
		t.Fatalf("при выключенном авто-зуме поправки нет, получено %v", d)
	}
}

// TestZoomMagnification — кратность растёт с зумом, поэтому шаг поворота
// на приближении нужно уменьшать.
func TestZoomMagnification(t *testing.T) {
	if m := zoomMagnification(0); m != 1 {
		t.Fatalf("без зума кратность 1, получено %v", m)
	}
	m05 := zoomMagnification(0.5)
	if m05 < 3.5 || m05 > 4.0 {
		t.Fatalf("при зуме 0.5 ожидалось около 3.7x, получено %v", m05)
	}
	if zoomMagnification(0.7) <= m05 {
		t.Fatal("кратность должна расти вместе с зумом")
	}
}
