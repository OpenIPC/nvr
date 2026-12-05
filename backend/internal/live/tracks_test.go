package live

import (
	"testing"
	"time"
)

// Хранилище живых рамок: на нём держится наложение поверх видео, и его
// ошибки не видны в журнале — просто рамки «пропадают» или «залипают».

func TestTrackStoreKeepsLatestPerCamera(t *testing.T) {
	store := NewTrackStore()

	store.Put(TracksSnapshot{
		CameraID: "cam-1", Time: time.Now(), FrameW: 704, FrameH: 576,
		Boxes: []TrackBox{{Class: "person", X: 10, Y: 10, W: 50, H: 100}},
	})
	store.Put(TracksSnapshot{
		CameraID: "cam-2", Time: time.Now(), FrameW: 1280, FrameH: 720,
		Boxes: []TrackBox{{Class: "car"}},
	})
	store.Put(TracksSnapshot{
		CameraID: "cam-1", Time: time.Now(), FrameW: 704, FrameH: 576,
		Boxes: []TrackBox{{Class: "person", X: 20, Y: 20, W: 60, H: 120}},
	})

	first, ok := store.Get("cam-1")
	if !ok {
		t.Fatal("нет рамок для первой камеры")
	}
	// Должен остаться последний набор, а не первый: клиенту нужен текущий кадр.
	if first.Boxes[0].X != 20 {
		t.Fatalf("ожидали последний набор (x=20), получили x=%v", first.Boxes[0].X)
	}

	second, ok := store.Get("cam-2")
	if !ok || second.FrameW != 1280 {
		t.Fatalf("рамки второй камеры потерялись: %+v", second)
	}

	if _, ok := store.Get("cam-3"); ok {
		t.Fatal("неизвестная камера не должна давать рамки")
	}
}

func TestTrackStoreVersionGrows(t *testing.T) {
	store := NewTrackStore()

	store.Put(TracksSnapshot{CameraID: "cam-1", Time: time.Now()})
	first, _ := store.Get("cam-1")

	// Повторная отправка того же кадра тоже поднимает версию: поток по ней
	// понимает, что пришёл новый кадр, даже если рамки совпали.
	store.Put(TracksSnapshot{CameraID: "cam-1", Time: time.Now()})
	second, _ := store.Get("cam-1")

	if second.Version <= first.Version {
		t.Fatalf("версия не выросла: %d → %d", first.Version, second.Version)
	}

	// Версии общие на хранилище: камера Б не должна «отматывать» версию
	// камеры А назад, иначе поток перестанет замечать её обновления.
	store.Put(TracksSnapshot{CameraID: "cam-2", Time: time.Now()})
	third, _ := store.Get("cam-1")
	if third.Version != second.Version {
		t.Fatalf("версия камеры изменилась от чужой записи: %d → %d", second.Version, third.Version)
	}
}

func TestTrackStoreNilSafe(t *testing.T) {
	// Обработчик потока вызывается и без подключённого хранилища: nil не
	// должен паниковать, иначе один пропущенный WithTracks валил бы сервер.
	var store *TrackStore
	store.Put(TracksSnapshot{CameraID: "cam-1"})
	if _, ok := store.Get("cam-1"); ok {
		t.Fatal("nil-хранилище не должно возвращать рамки")
	}
}
