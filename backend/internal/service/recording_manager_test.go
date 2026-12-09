package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/live"
)

// TestTriggerClasses проверяет, какие классы объектов считаются «тем же
// объектом» при продлении записи.
//
// Ошибка здесь обрывает клип раньше времени: если для номера не считать
// классом car, машина уедет из кадра, а запись закончится.
func TestTriggerClasses(t *testing.T) {
	got := triggerClasses([]domain.EventTrigger{
		{Type: domain.TriggerObject, Detail: "Car"},
		{Type: domain.TriggerPlate, Detail: "А123ВС77"},
		{Type: domain.TriggerFace, Detail: "неизвестное лицо"},
	})

	for _, want := range []string{"car", "person"} {
		if !got[want] {
			t.Fatalf("класс %q не учтён: %v", want, got)
		}
	}
	if got["plate"] {
		t.Fatalf("номер не является классом объекта: %v", got)
	}
}

// TestObjectInFrame проверяет признак «объект ещё в кадре».
//
// Старые рамки не считаются: детектор мог остановиться, и остаток прошлого
// кадра продлевал бы запись бесконечно.
func TestObjectInFrame(t *testing.T) {
	store := live.NewTrackStore()
	cameraID := uuid.New()
	mgr := &RecordingManager{tracks: store}
	classes := map[string]bool{"car": true}

	if mgr.objectInFrame(cameraID, classes) {
		t.Fatal("без рамок объект не может быть в кадре")
	}

	store.Put(live.TracksSnapshot{
		CameraID: cameraID.String(),
		Time:     time.Now(),
		FrameW:   640,
		FrameH:   360,
		Boxes: []live.TrackBox{
			{Class: "person", TrackID: 1, Conf: 0.9},
		},
	})
	if mgr.objectInFrame(cameraID, classes) {
		t.Fatal("человек не должен продлевать запись по машине")
	}

	store.Put(live.TracksSnapshot{
		CameraID: cameraID.String(),
		Time:     time.Now(),
		FrameW:   640,
		FrameH:   360,
		Boxes: []live.TrackBox{
			{Class: "car", TrackID: 2, Conf: 0.9},
		},
	})
	if !mgr.objectInFrame(cameraID, classes) {
		t.Fatal("машина в кадре должна продлевать запись")
	}

	// Тот же кадр, но получен давно — признак недействителен.
	store.Put(live.TracksSnapshot{
		CameraID: cameraID.String(),
		Time:     time.Now().Add(-10 * time.Second),
		FrameW:   640,
		FrameH:   360,
		Boxes: []live.TrackBox{
			{Class: "car", TrackID: 2, Conf: 0.9},
		},
	})
	if mgr.objectInFrame(cameraID, classes) {
		t.Fatal("устаревшие рамки не должны продлевать запись")
	}
}

// TestPostUntilObjectLeavesFallback проверяет, что без хранилища рамок
// запись заканчивается по настроенному постбуферу.
func TestPostUntilObjectLeavesFallback(t *testing.T) {
	mgr := &RecordingManager{}
	start := time.Now()
	post := mgr.postUntilObjectLeaves(context.Background(), uuid.New(),
		time.Now(), 0, nil)
	if post != 0 {
		t.Fatalf("ожидался постбуфер 0, получено %d", post)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("нулевой постбуфер не должен ничего ждать")
	}
}
