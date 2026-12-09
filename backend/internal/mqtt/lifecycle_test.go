package mqtt

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEventLifecycle(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)

	b.PublishDetection(detection(time.Unix(100, 0)))
	if got := fake.types(); len(got) != 1 || got[0] != "new" {
		t.Fatalf("types = %v, want [new]", got)
	}

	b.OnClipSaved(camID, time.Unix(100, 0), time.Unix(95, 0), time.Unix(115, 0))
	got := fake.types()
	if len(got) != 3 || got[1] != "update" || got[2] != "end" {
		t.Fatalf("types = %v, want [new update end]", got)
	}
	last := fake.last()
	if !last.After.HasClip {
		t.Fatal("end без has_clip")
	}
	if last.After.EndTime == nil || *last.After.EndTime != 115 {
		t.Fatalf("end_time = %v, want 115", last.After.EndTime)
	}
	if last.After.Active {
		t.Fatal("завершённое событие осталось active")
	}
}

func TestClipMatchesOnlySameCameraAndTime(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))

	otherCamera := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	b.OnClipSaved(otherCamera, time.Unix(100, 0), time.Unix(95, 0), time.Unix(115, 0))
	b.OnClipSaved(camID, time.Unix(500, 0), time.Unix(495, 0), time.Unix(515, 0))
	if got := fake.types(); len(got) != 1 {
		t.Fatalf("чужой клип закрыл событие: %v", got)
	}
}

func TestLateClipAfterEndIsIgnored(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))
	b.expire(time.Unix(1000, 0))
	n := len(fake.events())
	b.OnClipSaved(camID, time.Unix(100, 0), time.Unix(95, 0), time.Unix(115, 0))
	if got := len(fake.events()) - n; got != 0 {
		t.Fatalf("поздний клип опубликовал %d сообщений", got)
	}
}

func TestExpireEndsEventWithoutClip(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))
	b.expire(time.Unix(200, 0))

	got := fake.types()
	if len(got) != 2 || got[1] != "end" {
		t.Fatalf("types = %v, want [new end]", got)
	}
	last := fake.last()
	if last.After.EndTime == nil || *last.After.EndTime != 100 {
		t.Fatalf("end_time = %v, want 100", last.After.EndTime)
	}
}

func TestStartupClosesStaleEvents(t *testing.T) {
	id := uuid.New()
	hist := &fakeHistory{events: []PastEvent{{ID: id, CameraID: camID, Time: time.Unix(100, 0)}}}
	fake := &fakePublisher{}
	b := newTestBridge(fake, hist)

	b.reconcile(context.Background(), time.Unix(1000, 0))
	got := fake.types()
	if len(got) != 1 || got[0] != "end" {
		t.Fatalf("types = %v, want [end]", got)
	}
	if fake.last().After.ID != id.String() {
		t.Fatalf("id = %q", fake.last().After.ID)
	}
}

func TestStartupUsesClipIfPresent(t *testing.T) {
	hist := &fakeHistory{
		events: []PastEvent{{
			ID: uuid.New(), CameraID: camID, Time: time.Unix(100, 0),
			HasClip: true, ClipEnd: time.Unix(115, 0),
		}},
	}
	fake := &fakePublisher{}
	b := newTestBridge(fake, hist)

	b.reconcile(context.Background(), time.Unix(1000, 0))
	last := fake.last()
	if !last.After.HasClip || last.After.EndTime == nil || *last.After.EndTime != 115 {
		t.Fatalf("state = %+v", last.After)
	}
}

func TestStartupSkipsFreshEvents(t *testing.T) {
	hist := &fakeHistory{events: []PastEvent{{
		ID: uuid.New(), CameraID: camID, Time: time.Unix(1000, 0),
	}}}
	fake := &fakePublisher{}
	b := newTestBridge(fake, hist)

	// Событие только что пришло: его new может быть ещё в очереди,
	// и end раньше new потерял бы событие.
	b.reconcile(context.Background(), time.Unix(1005, 0))
	if got := fake.events(); len(got) != 0 {
		t.Fatalf("опубликовано %d сообщений для свежего события", len(got))
	}
}
