package service

import (
	"testing"

	"github.com/nvr/backend/internal/domain"
)

// TestPTZAutoSettingsFromCamera проверяет разбор JSONB-настройки и
// умолчания. От этого зависит, поедет ли камера домой вообще и через
// сколько секунд.
func TestPTZAutoSettingsFromCamera(t *testing.T) {
	cam := domain.Camera{Settings: map[string]any{
		"ptz_auto": map[string]any{
			"enabled":          true,
			"home_preset":      "3",
			"return_delay_sec": float64(25),
		},
	}}

	got := ptzAutoSettingsFromCamera(cam)
	if !got.Enabled || got.HomePreset != "3" || got.ReturnDelaySec != 25 {
		t.Fatalf("настройки разобраны неверно: %+v", got)
	}

	// Пустые настройки — выключено, задержка по умолчанию.
	empty := ptzAutoSettingsFromCamera(domain.Camera{})
	if empty.Enabled || empty.ReturnDelaySec != 15 {
		t.Fatalf("умолчания неверны: %+v", empty)
	}
}
