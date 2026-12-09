package mqtt

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// Subscriber принимает команды из MQTT. Реализуется Client.
type Subscriber interface {
	Subscribe(topic string, handler func(Message))
}

// subscribeCommands подписывается на set-топики и команды PTZ.
//
// Только при включённом управлении: брокер с анонимным доступом не должен
// сам по себе уметь отключить детекцию или запись.
func (b *Bridge) subscribeCommands() {
	if b.deps.Sub == nil {
		return
	}
	// onConnect — команда чтения, а не управления: она лишь просит
	// опубликовать текущее состояние камер, и выключать её вместе
	// с set-топиками незачем.
	b.deps.Sub.Subscribe(b.topics.OnConnect(), func(Message) {
		b.publishCameraActivity(context.Background())
	})

	if !b.opts.ControlEnabled || b.deps.Control == nil {
		return
	}
	features := []string{"detect", "recordings", "snapshots", "audio", "motion", "ptz_autotracker"}
	for _, feature := range features {
		feature := feature
		b.deps.Sub.Subscribe(b.topics.Root()+"/+/"+feature+"/set", func(m Message) {
			// Retained-команда — это повтор старой: брокер отдаёт её
			// каждому новому подписчику, и применять её снова нельзя.
			if m.Retained {
				return
			}
			slug, ok := topicCamera(m.Topic, b.topics.Root())
			if !ok {
				return
			}
			b.handleCommand(feature, slug, m.Payload)
		})
	}
	b.deps.Sub.Subscribe(b.topics.Root()+"/+/ptz", func(m Message) {
		if m.Retained {
			return
		}
		slug, ok := topicCamera(m.Topic, b.topics.Root())
		if !ok {
			return
		}
		b.handlePTZ(slug, m.Payload)
	})
}

// publishCameraActivity публикует сводку по камерам в ответ на onConnect.
func (b *Bridge) publishCameraActivity(ctx context.Context) {
	if b.deps.Cameras == nil {
		return
	}
	cams, err := b.deps.Cameras.Cameras(ctx)
	if err != nil {
		return
	}
	out := make(map[string]any, len(cams))
	for _, cam := range cams {
		slug := b.slugFor(cam.ID, cam.Name)
		settings := CameraSettings{}
		if b.deps.Control != nil {
			if s, err := b.deps.Control.CameraSettings(ctx, cam.ID); err == nil {
				settings = s
			}
		}
		out[slug] = map[string]any{
			"detect": settings.DetectionEnabled,
			"record": settings.RecordMode != "off",
			"audio":  settings.AudioDetect,
			"online": cam.Status != "offline",
		}
	}
	payload, err := json.Marshal(map[string]any{"cameras": out})
	if err != nil {
		return
	}
	b.pub.Publish(b.topics.CameraActivity(), payload, false)
}

// topicCamera достаёт сегмент камеры из темы <prefix>/<slug>/...
func topicCamera(topic, prefix string) (string, bool) {
	if !strings.HasPrefix(topic, prefix+"/") {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(topic, prefix+"/"), "/")
	if len(parts) < 2 || parts[0] == "" {
		return "", false
	}
	return parts[0], true
}

// cameraBySlug ищет камеру по сегменту темы.
//
// Возвращает отказ при двух совпадениях: двусмысленный slug не должен
// приводить к движению чужой камеры.
func (b *Bridge) cameraBySlug(slug string) (uuid.UUID, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var found uuid.UUID
	count := 0
	for id, s := range b.slugs {
		if s == slug {
			found = id
			count++
		}
	}
	return found, count == 1
}

// handleCommand применяет команду переключателя и публикует новое состояние.
func (b *Bridge) handleCommand(feature, slug string, payload []byte) {
	if !b.opts.ControlEnabled || b.deps.Control == nil {
		return
	}
	cameraID, ok := b.cameraBySlug(slug)
	if !ok {
		log.Warn().Str("camera", slug).Msg("mqtt: команда для неизвестной камеры")
		return
	}
	value := strings.ToUpper(strings.TrimSpace(string(payload)))
	on := value == "ON"
	if value != "ON" && value != "OFF" {
		log.Warn().Str("value", value).Msg("mqtt: команда не ON/OFF")
		return
	}

	ctx := context.Background()
	var err error
	switch feature {
	case "detect":
		err = b.deps.Control.SetDetectionEnabled(ctx, cameraID, on)
	case "recordings":
		mode := "off"
		if on {
			// Включение записи даёт запись по событиям: непрерывная
			// запись тратит диск и включается осознанно в интерфейсе.
			mode = "event"
		}
		err = b.deps.Control.SetRecordMode(ctx, cameraID, mode)
	case "snapshots":
		err = b.deps.Control.SetSaveSnapshots(ctx, cameraID, on)
	case "audio":
		err = b.deps.Control.SetAudioDetection(ctx, cameraID, on)
	case "motion":
		err = b.deps.Control.SetMotionEvents(ctx, cameraID, on)
	case "ptz_autotracker":
		if err := b.deps.Control.SetPTZTrackEnabled(ctx, cameraID, on); err != nil {
			log.Warn().Err(err).Str("camera", slug).Msg("mqtt: автотрекер не переключён")
			return
		}
		// Публикуем фактическое состояние: если камера не поддержала
		// настройку, в топике должно остаться прежнее значение, а не
		// запрошенное.
		if eff, effErr := b.deps.Control.PTZTrackEnabled(ctx, cameraID); effErr == nil {
			b.publishRetained(b.topics.ToggleState(slug, feature), boolValue(eff))
		}
		return
	default:
		return
	}
	if err != nil {
		log.Warn().Err(err).Str("camera", slug).Str("feature", feature).
			Msg("mqtt: команда не применена")
		return
	}

	settings, err := b.deps.Control.CameraSettings(ctx, cameraID)
	if err != nil {
		return
	}
	switch feature {
	case "detect":
		b.publishToggle(slug, feature, settings.DetectionEnabled)
	case "recordings":
		b.publishToggle(slug, feature, settings.RecordMode != "off")
	case "snapshots":
		b.publishToggle(slug, feature, settings.SaveSnapshots)
	case "audio":
		b.publishToggle(slug, feature, settings.AudioDetect)
	case "motion":
		b.publishToggle(slug, feature, settings.MotionEvents)
	}
}

func boolValue(on bool) []byte {
	if on {
		return []byte("ON")
	}
	return []byte("OFF")
}
