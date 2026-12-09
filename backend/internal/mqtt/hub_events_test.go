package mqtt

import (
	"testing"
	"time"

	"github.com/nvr/backend/internal/live"
)

func TestCaptionUpdatesEvent(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))
	id := fake.last().After.ID

	b.handleLive(live.Event{Type: "caption", EventID: id, Caption: "человек в красной куртке", Time: time.Unix(101, 0)})

	last := fake.last()
	if last.Type != "update" {
		t.Fatalf("type = %q, want update", last.Type)
	}
	if last.After.Attributes["description"] != "человек в красной куртке" {
		t.Fatalf("attributes = %v", last.After.Attributes)
	}
	upd := fake.lastTracked()
	if upd["type"] != "description" || upd["id"] != id {
		t.Fatalf("tracked update = %v", upd)
	}
}

func TestCaptionForUnknownEventIgnored(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.handleLive(live.Event{Type: "caption", EventID: "00000000-0000-0000-0000-000000000000", Caption: "x"})
	if len(fake.msgs) != 0 {
		t.Fatalf("опубликовано для неизвестного события: %d", len(fake.msgs))
	}
}

func TestAccessEvent(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	granted := true
	b.handleLive(live.Event{
		Type: "access", EventID: "access-1", DoorID: "door-1",
		PersonName: "Марина", CardNumber: "0042", AccessGranted: &granted,
		Time: time.Unix(100, 0),
	})

	acc := fake.lastAccess()
	if acc["door_id"] != "door-1" {
		t.Fatalf("door_id = %v", acc["door_id"])
	}
	if acc["access_granted"] != true {
		t.Fatalf("access_granted = %v", acc["access_granted"])
	}
	if acc["person_name"] != "Марина" {
		t.Fatalf("person_name = %v", acc["person_name"])
	}
	if acc["timestamp"] != float64(100) {
		t.Fatalf("timestamp = %v", acc["timestamp"])
	}
}

func TestStreamOfflineMarksStatuses(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	offline := false
	b.handleLive(live.Event{Type: "stream", CameraID: camID.String(), Online: &offline})

	for _, role := range []string{"detect", "record", "audio"} {
		if got := fake.value("nvr/cam/status/" + role); got != "offline" {
			t.Fatalf("%s = %q, want offline", role, got)
		}
	}
}

func TestFaceAndPlateTrackedUpdates(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	ev := detection(time.Unix(100, 0))
	ev.TriggerType = "face"
	ev.MatchedName = "Марина"
	ev.PlateText = "А123ВС77"

	b.publishTrackedMatches(ev, "cam")
	upd := fake.lastTracked()
	if upd["type"] != "lpr" || upd["plate"] != "А123ВС77" {
		t.Fatalf("tracked = %v", upd)
	}
}
