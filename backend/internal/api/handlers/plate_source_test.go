package handlers

import (
	"reflect"
	"testing"

	"github.com/nvr/backend/internal/domain"
)

// Выбор источника номеров держит detect_types в согласии с собой: иначе
// на один номер придут два события — от камеры и от нашего OCR.
func TestWithDetectType(t *testing.T) {
	cases := []struct {
		name  string
		types []string
		want  bool
		after []string
	}{
		{"включить в конец", []string{"object", "face"}, true, []string{"object", "face", "plate"}},
		{"уже есть — не дублировать", []string{"object", "plate"}, true, []string{"object", "plate"}},
		{"выключить", []string{"object", "plate", "face"}, false, []string{"object", "face"}},
		{"выключить нечего", []string{"object"}, false, []string{"object"}},
		{"порядок сохраняется", []string{"plate", "object"}, true, []string{"plate", "object"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := withDetectType(c.types, "plate", c.want)
			if !reflect.DeepEqual(got, c.after) {
				t.Errorf("withDetectType(%v, %v) = %v, ожидалось %v", c.types, c.want, got, c.after)
			}
		})
	}
}

// Снятая галочка «Номера» должна выключать распознавание целиком, даже если
// клиент не знает про plate_source (старая версия интерфейса). Раньше
// источник оставался "server", сервер возвращал тип "plate" — и галочка в
// интерфейсе появлялась снова после сохранения.
func TestSyncPlateSourceTurnsOffWhenPlateRemoved(t *testing.T) {
	req := &domain.UpdateDetectionSettingsRequest{DetectTypes: []string{"object", "face"}}
	syncPlateSource(req, nil)
	if req.PlateSource == nil || *req.PlateSource != "off" {
		t.Fatalf("источник = %v, ожидался off", req.PlateSource)
	}
	if hasDetectType(req.DetectTypes, "plate") {
		t.Fatalf("тип plate вернулся: %v", req.DetectTypes)
	}
}

// Явный источник важнее: «камера» убирает тип, «сервер» — возвращает.
func TestSyncPlateSourceFollowsExplicitSource(t *testing.T) {
	src := "camera"
	req := &domain.UpdateDetectionSettingsRequest{PlateSource: &src, DetectTypes: []string{"object", "plate"}}
	syncPlateSource(req, nil)
	if hasDetectType(req.DetectTypes, "plate") {
		t.Fatalf("при camera тип plate должен исчезнуть: %v", req.DetectTypes)
	}

	src = "server"
	req = &domain.UpdateDetectionSettingsRequest{PlateSource: &src, DetectTypes: []string{"object"}}
	syncPlateSource(req, nil)
	if !hasDetectType(req.DetectTypes, "plate") {
		t.Fatalf("при server тип plate должен появиться: %v", req.DetectTypes)
	}
}

// Типы не передали, а источник передали: берём текущие типы и не теряем
// остальные.
func TestSyncPlateSourceKeepsCurrentTypes(t *testing.T) {
	src := "off"
	req := &domain.UpdateDetectionSettingsRequest{PlateSource: &src}
	syncPlateSource(req, []string{"object", "line", "plate"})
	if len(req.DetectTypes) != 2 || hasDetectType(req.DetectTypes, "plate") {
		t.Fatalf("типы = %v, ожидались object и line", req.DetectTypes)
	}
}

// Если тип plate передали вместе с галочкой, источник не трогаем.
func TestSyncPlateSourceKeepsSourceWhenPlateKept(t *testing.T) {
	req := &domain.UpdateDetectionSettingsRequest{DetectTypes: []string{"object", "plate"}}
	syncPlateSource(req, nil)
	if req.PlateSource != nil {
		t.Fatalf("источник не должен меняться: %v", *req.PlateSource)
	}
}
