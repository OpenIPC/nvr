package nats

import (
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/domain"
)

// MQTTDispatcher получает события NVR для публикации во внешний MQTT.
//
// Интерфейс объявлен здесь, рядом с подписчиком, а реализация живёт в
// пакете mqtt — так же, как у вебхуков (WebhookDispatcher). Подписчик не
// зависит от брокера и от формата внешних сообщений, а в тестах хватает
// заглушки.
type MQTTDispatcher interface {
	// PublishDetection вызывается после сохранения события детекции.
	// Не блокирующий: брокер может быть недоступен, а обработка кадров
	// ждать не должна.
	PublishDetection(ev MQTTDetectionEvent)
	// PublishAudio вызывается после сохранения звукового события.
	PublishAudio(ev MQTTAudioEvent)
}

// MQTTDetectionEvent — сохранённое событие детекции в виде, пригодном для
// внешней публикации.
//
// Поля уже посчитаны подписчиком (id, имя камеры, триггер, совпадение):
// получателю MQTT не нужно повторно ходить в базу за тем, что только что
// было сохранено.
type MQTTDetectionEvent struct {
	ID         uuid.UUID
	CameraID   uuid.UUID
	CameraName string
	Time       time.Time
	// ObjectClass и Confidence — что найдено.
	ObjectClass string
	Confidence  float64
	// BBox в пикселях кадра детекции, FrameW/FrameH — размер кадра.
	BBox          map[string]float64
	FrameW        int
	FrameH        int
	TriggerType   string
	TriggerDetail string
	// MatchType и MatchedName заполнены при совпадении со справочником.
	MatchType   string
	MatchedName string
	// PlateText — распознанный номер, если был.
	PlateText string
	// Snapshot — JPEG снимка события. Пусто, если кадра не было.
	Snapshot []byte
}

// MQTTAudioEvent — сохранённое звуковое событие.
type MQTTAudioEvent struct {
	CameraID   uuid.UUID
	CameraName string
	Time       time.Time
	// Class — класс звука от классификатора (gunshot, scream, ...).
	Class       string
	Confidence  float64
	LoudnessDB  float64
	DurationSec float64
}

// detectionMQTTEvent собирает внешнее событие из уже посчитанных полей.
//
// Отдельная функция, а не код внутри saveEvent: сохранение требует базы, а
// перевод полей (номер, размер кадра, снимок) проверяется юнит-тестом без
// неё. Ошибка здесь незаметна: событие уйдёт в чужие топики с пустым номером.
func detectionMQTTEvent(ev *DetectionEvent, id uuid.UUID, cameraID uuid.UUID,
	cameraName string, at time.Time, match domain.MatchResult,
	trigger domain.TriggerType, detail string, snapshot []byte) MQTTDetectionEvent {

	frameW, frameH := frameSize(ev.Metadata)
	plateText := ""
	if ev.RecognizePlate != nil {
		plateText = ev.RecognizePlate.Text
	}
	return MQTTDetectionEvent{
		ID:            id,
		CameraID:      cameraID,
		CameraName:    cameraName,
		Time:          at,
		ObjectClass:   ev.ObjectClass,
		Confidence:    ev.Confidence,
		BBox:          ev.BBox,
		FrameW:        frameW,
		FrameH:        frameH,
		TriggerType:   string(trigger),
		TriggerDetail: detail,
		MatchType:     string(match.Type),
		MatchedName:   match.Name,
		PlateText:     plateText,
		Snapshot:      snapshot,
	}
}
