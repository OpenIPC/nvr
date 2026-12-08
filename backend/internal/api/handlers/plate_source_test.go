package handlers

import (
	"reflect"
	"testing"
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
