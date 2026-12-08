package service

import (
	"testing"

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
