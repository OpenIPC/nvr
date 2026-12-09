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

func TestCaptionForUnknownEventStillNotifiesTracked(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.handleLive(live.Event{Type: "caption", EventID: "00000000-0000-0000-0000-000000000000", Caption: "x"})

	// Событие уже закрыто, но описание само по себе полезно: оно уходит
	// в tracked_object_update, а lifecycle не переоткрывается.
	if got := fake.events(); len(got) != 0 {
		t.Fatalf("событие переоткрыто: %v", got)
	}
	if got := fake.lastTracked(); got["type"] != "description" {
		t.Fatalf("tracked = %v", got)
	}
}

func TestAccessEvent(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.opts.AccessEnabled = true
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

func TestAccessEventRequiresOptIn(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	granted := true
	b.handleLive(live.Event{Type: "access", DoorID: "door-1", AccessGranted: &granted})
	if len(fake.msgs) != 0 {
		t.Fatalf("СКУД опубликован без разрешения: %d", len(fake.msgs))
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

// before и after не должны делить одну карту атрибутов: иначе подпись
// «переписывает» предыдущее состояние и в before уже нет старого.
func TestCaptionKeepsPreviousAttributes(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))
	id := fake.last().After.ID

	b.handleLive(live.Event{Type: "caption", EventID: id, Caption: "первая"})
	b.handleLive(live.Event{Type: "caption", EventID: id, Caption: "вторая"})

	evs := fake.events()
	lastUpdate := evs[len(evs)-1]
	if lastUpdate.Before.Attributes["description"] != "первая" {
		t.Fatalf("before = %v, want первую подпись", lastUpdate.Before.Attributes)
	}
	if lastUpdate.After.Attributes["description"] != "вторая" {
		t.Fatalf("after = %v, want вторую подпись", lastUpdate.After.Attributes)
	}
}
