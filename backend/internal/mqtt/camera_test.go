package mqtt

import (
	"context"
	"testing"
	"time"

	"github.com/nvr/backend/internal/live"
)

func TestCountsDistinctTracks(t *testing.T) {
	store := live.NewTrackStore()
	store.Put(live.TracksSnapshot{
		CameraID: camID.String(), Time: time.Now(),
		Boxes: []live.TrackBox{
			{Class: "person", TrackID: 1},
			{Class: "person", TrackID: 1},
			{Class: "car", TrackID: 2},
			{Class: "face"}, // без track_id не объект
		},
	})
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Tracks = store

	b.updateCounts(time.Now())
	if got := fake.value("nvr/cam/person"); got != "1" {
		t.Fatalf("person = %q, want 1", got)
	}
	if got := fake.value("nvr/cam/car"); got != "1" {
		t.Fatalf("car = %q, want 1", got)
	}
	if got := fake.value("nvr/cam/all"); got != "2" {
		t.Fatalf("all = %q, want 2", got)
	}
}

func TestCountsResetOnStale(t *testing.T) {
	store := live.NewTrackStore()
	store.Put(live.TracksSnapshot{
		CameraID: camID.String(), Time: time.Unix(100, 0),
		Boxes: []live.TrackBox{{Class: "person", TrackID: 1}},
	})
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Tracks = store

	b.updateCounts(time.Unix(101, 0))
	if got := fake.value("nvr/cam/person"); got != "1" {
		t.Fatalf("person = %q, want 1", got)
	}
	b.updateCounts(time.Unix(120, 0))
	if got := fake.value("nvr/cam/person"); got != "0" {
		t.Fatalf("person = %q, want 0 after stale", got)
	}
	if got := fake.value("nvr/cam/all"); got != "0" {
		t.Fatalf("all = %q, want 0 after stale", got)
	}
}

func TestCountsClassDisappears(t *testing.T) {
	store := live.NewTrackStore()
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Tracks = store

	store.Put(live.TracksSnapshot{CameraID: camID.String(), Time: time.Now(),
		Boxes: []live.TrackBox{{Class: "car", TrackID: 7}}})
	b.updateCounts(time.Now())
	store.Put(live.TracksSnapshot{CameraID: camID.String(), Time: time.Now()})
	b.updateCounts(time.Now())
	if got := fake.value("nvr/cam/car"); got != "0" {
		t.Fatalf("car = %q, want 0", got)
	}
}

func TestSnapshotPublishedRetained(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	ev := detection(time.Now())
	ev.ObjectClass = "car"
	ev.Snapshot = []byte{0xFF, 0xD8, 0x01}

	b.publishSnapshot(ev, "cam")
	if got := fake.value("nvr/cam/car/snapshot"); got != string([]byte{0xFF, 0xD8, 0x01}) {
		t.Fatalf("snapshot = %v", []byte(got))
	}
	for _, m := range fake.msgs {
		if m.topic == "nvr/cam/car/snapshot" && !m.retain {
			t.Fatal("снимок опубликован без retain")
		}
	}
}

func TestMotionEventPublishesMotionTopicOnly(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	ev := detection(time.Now())
	ev.ObjectClass = "motion"

	b.PublishDetection(ev)
	if got := fake.value("nvr/cam/motion"); got != "ON" {
		t.Fatalf("motion = %q, want ON", got)
	}
	// У Frigate движение не является событием объекта: в events его быть
	// не должно, иначе потребитель увидит неизвестный label.
	if got := fake.events(); len(got) != 0 {
		t.Fatalf("движение попало в nvr/events: %d сообщений", len(got))
	}
}

func TestDeletedCameraClearsRetainedTopics(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Cameras = &fakeCameras{} // камера удалена

	b.publishRetained("nvr/cam/person", []byte("3"))
	b.refreshCameras(context.Background())

	if got := fake.value("nvr/cam/person"); got != "" {
		t.Fatalf("retained-тема удалённой камеры = %q, want empty", got)
	}
}

// Итоговый счётчик не должен мигать нулём между тиками с неизменным total:
// «all» не класс объекта, и проход «исчезнувших классов» не должен его гасить.
func TestCountsAllStableAcrossTicks(t *testing.T) {
	store := live.NewTrackStore()
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Tracks = store

	store.Put(live.TracksSnapshot{CameraID: camID.String(), Time: time.Now(),
		Boxes: []live.TrackBox{{Class: "person", TrackID: 1}}})
	b.updateCounts(time.Now())
	b.updateCounts(time.Now())
	if got := fake.value("nvr/cam/all"); got != "1" {
		t.Fatalf("all = %q, want 1 (без мигания); values = %v", got, fake.allValues("nvr/cam/all"))
	}
}
