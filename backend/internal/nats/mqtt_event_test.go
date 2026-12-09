package nats

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/domain"
)

// MQTT-событие собирается из тех же полей, что уже посчитаны для вебхука:
// проверяется именно перевод, без базы и брокера.
func TestDetectionMQTTEvent(t *testing.T) {
	cameraID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	eventID := uuid.MustParse("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")
	at := time.Unix(100, 500_000_000)
	ev := &DetectionEvent{
		CameraID:       cameraID.String(),
		Timestamp:      100.5,
		ObjectClass:    "car",
		Confidence:     0.8,
		BBox:           map[string]float64{"x": 1, "y": 2, "w": 3, "h": 4},
		Metadata:       map[string]any{"frame_w": float64(640), "frame_h": float64(480)},
		RecognizePlate: &PlateProbe{Text: "А123ВС77", Confidence: 0.9},
	}
	match := domain.MatchResult{Type: domain.MatchKnown, Name: "Моя машина"}

	got := detectionMQTTEvent(ev, eventID, cameraID, "Двор", at,
		match, domain.TriggerPlate, "А123ВС77", []byte{0xFF, 0xD8})

	if got.ID != eventID || got.CameraID != cameraID || got.CameraName != "Двор" {
		t.Fatalf("identity = %+v", got)
	}
	if got.PlateText != "А123ВС77" {
		t.Fatalf("plate = %q", got.PlateText)
	}
	if got.FrameW != 640 || got.FrameH != 480 {
		t.Fatalf("frame = %dx%d", got.FrameW, got.FrameH)
	}
	if got.MatchType != string(domain.MatchKnown) || got.MatchedName != "Моя машина" {
		t.Fatalf("match = %s/%s", got.MatchType, got.MatchedName)
	}
	if got.TriggerType != string(domain.TriggerPlate) || got.TriggerDetail != "А123ВС77" {
		t.Fatalf("trigger = %s/%s", got.TriggerType, got.TriggerDetail)
	}
	if len(got.Snapshot) != 2 {
		t.Fatalf("snapshot = %v", got.Snapshot)
	}
}
