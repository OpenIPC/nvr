package mqtt

import (
	"context"
)

// publishStatuses публикует состояние ролей камер и переключателей.
//
// Роль «online» означает «камера на связи и функция включена», «disabled» —
// «камера на связи, но функция выключена», «offline» — «камеры нет».
// Так потребитель отличает сломанный поток от осознанно выключенной записи.
func (b *Bridge) publishStatuses(ctx context.Context) {
	if b.deps.Cameras == nil {
		return
	}
	cams, err := b.deps.Cameras.Cameras(ctx)
	if err != nil {
		return
	}
	for _, cam := range cams {
		slug := b.slugFor(cam.ID, cam.Name)
		settings := CameraSettings{}
		if b.deps.Control != nil {
			if s, err := b.deps.Control.CameraSettings(ctx, cam.ID); err == nil {
				settings = s
			}
		}
		// После перезапуска в брокере остались счётчики прошлого процесса.
		// Сбрасываем их для этой камеры один раз: иначе HA показывал бы
		// объект, которого уже нет.
		b.resetCounts(slug, settings.ObjectClasses)
		online := cam.Status != "offline"
		b.publishRetained(b.topics.Status(slug, "detect"), roleState(online, settings.DetectionEnabled))
		b.publishRetained(b.topics.Status(slug, "record"), roleState(online, settings.RecordMode != "off"))
		b.publishRetained(b.topics.Status(slug, "audio"), roleState(online, settings.AudioDetect))

		b.publishToggle(slug, "detect", settings.DetectionEnabled)
		b.publishToggle(slug, "recordings", settings.RecordMode != "off")
		b.publishToggle(slug, "snapshots", settings.SaveSnapshots)
		b.publishToggle(slug, "audio", settings.AudioDetect)
		b.publishToggle(slug, "motion", settings.MotionEvents)
		if b.deps.Control != nil {
			if on, err := b.deps.Control.PTZTrackEnabled(ctx, cam.ID); err == nil {
				b.publishRetained(b.topics.ToggleState(slug, "ptz_autotracker"), boolValue(on))
			}
			if active, err := b.deps.Control.PTZTrackActive(ctx, cam.ID); err == nil {
				b.publishRetained(b.topics.PTZTrackActive(slug), boolValue(active))
			}
		}
	}
}

// roleState переводит пару «камера на связи / функция включена» в значение
// топика status.
func roleState(online, enabled bool) []byte {
	switch {
	case !online:
		return []byte("offline")
	case !enabled:
		return []byte("disabled")
	default:
		return []byte("online")
	}
}

// publishToggle публикует состояние переключателя.
func (b *Bridge) publishToggle(slug, feature string, on bool) {
	value := []byte("OFF")
	if on {
		value = []byte("ON")
	}
	b.publishRetained(b.topics.ToggleState(slug, feature), value)
}
