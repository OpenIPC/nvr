package mqtt

import (
	"testing"
	"time"
)

func TestReviewFollowsEvent(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.PublishDetection(detection(time.Unix(100, 0)))
	b.OnClipSaved(camID, time.Unix(100, 0), time.Unix(95, 0), time.Unix(115, 0))

	got := fake.reviewTypes()
	if len(got) != 3 || got[0] != "new" || got[1] != "update" || got[2] != "end" {
		t.Fatalf("review types = %v, want [new update end]", got)
	}
}

func TestReviewSeverity(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	ev := detection(time.Unix(100, 0))
	ev.TriggerType = "face"
	ev.MatchedName = "Марина"
	b.PublishDetection(ev)

	// Первое review-сообщение несёт severity alert: совпадение по лицу.
	b.mu.Lock()
	sev := ""
	for _, rec := range b.active {
		sev = rec.review.Severity
	}
	b.mu.Unlock()
	if sev != "alert" {
		t.Fatalf("severity = %q, want alert", sev)
	}
	if fake.reviewTypes()[0] != "new" {
		t.Fatalf("review types = %v", fake.reviewTypes())
	}
}
