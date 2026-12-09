package mqtt

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/nats"
)

func testDetection(id string, ts time.Time) nats.MQTTDetectionEvent {
	return nats.MQTTDetectionEvent{
		ID:          uuid.MustParse(id),
		CameraID:    camID,
		CameraName:  "Двор",
		Time:        ts,
		ObjectClass: "person",
		Confidence:  0.9,
		BBox:        map[string]float64{"x": 10, "y": 20, "w": 30, "h": 40},
		FrameW:      100,
		FrameH:      100,
		TriggerType: "object",
	}
}

func TestEventFromDetection(t *testing.T) {
	ev := testDetection("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", time.Unix(100, 500_000_000))
	ev.TriggerType = "face"
	ev.MatchedName = "Марина"
	ev.PlateText = "А123ВС77"
	ev.Snapshot = []byte{0xFF, 0xD8}

	s := EventFromDetection(ev, "dvor")
	if s.Camera != "dvor" || s.Label != "person" || s.Score != 0.9 {
		t.Fatalf("state = %+v", s)
	}
	want := []float64{10, 20, 40, 60}
	for i := range want {
		if s.Box[i] != want[i] {
			t.Fatalf("box = %v, want %v", s.Box, want)
		}
	}
	if s.Area != 1200 {
		t.Fatalf("area = %v, want 1200", s.Area)
	}
	if s.SubLabel != "Марина" {
		t.Fatalf("sub_label = %v", s.SubLabel)
	}
	if s.RecognizedLicensePlate == nil || *s.RecognizedLicensePlate != "А123ВС77" {
		t.Fatalf("plate = %v", s.RecognizedLicensePlate)
	}
	if s.StartTime != 100.5 {
		t.Fatalf("start_time = %v", s.StartTime)
	}
	if !s.HasSnapshot {
		t.Fatal("has_snapshot = false при наличии снимка")
	}
}

func TestEventNoFaceNoSubLabel(t *testing.T) {
	s := EventFromDetection(testDetection("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", time.Unix(100, 0)), "dvor")
	if s.SubLabel != nil {
		t.Fatalf("sub_label = %v, want nil", s.SubLabel)
	}
	if s.RecognizedLicensePlate != nil {
		t.Fatalf("plate = %v, want nil", s.RecognizedLicensePlate)
	}
	if s.HasSnapshot {
		t.Fatal("has_snapshot = true без снимка")
	}
}

func TestEventMessageNewRepeatsState(t *testing.T) {
	s := EventState{ID: "x"}
	m := NewEventMessage("new", EventState{}, s)
	if m.Before.ID != "x" {
		t.Fatalf("before = %+v, want after", m.Before)
	}

	prev := EventState{ID: "x", HasClip: false}
	next := EventState{ID: "x", HasClip: true}
	m = NewEventMessage("update", prev, next)
	if m.Before.HasClip {
		t.Fatal("update потерял предыдущее состояние")
	}
}
