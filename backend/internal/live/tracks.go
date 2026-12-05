package live

import (
	"sync"
	"time"
)

// TrackBox — одна рамка кадра: объект, лицо или номер.
//
// Координаты в пикселях кадра детекции, поэтому рядом с ними всегда едут
// FrameW/FrameH: интерфейс переводит пиксели в доли кадра, и без размера
// кадра рамка встала бы не на своё место.
type TrackBox struct {
	// Class — person, car, face, plate и прочие классы детектора.
	Class string `json:"class"`
	// TrackID — идентификатор трека; у лиц и номеров его нет.
	TrackID int     `json:"track_id,omitempty"`
	Conf    float64 `json:"conf,omitempty"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
	// Text — распознанный номер. Пусто у остальных классов.
	Text string `json:"text,omitempty"`
}

// TracksSnapshot — последний известный набор рамок одной камеры.
type TracksSnapshot struct {
	CameraID string     `json:"camera_id"`
	Time     time.Time  `json:"time"`
	FrameW   int        `json:"frame_w"`
	FrameH   int        `json:"frame_h"`
	Boxes    []TrackBox `json:"boxes"`
	// Version растёт с каждым обновлением: по нему поток понимает, что
	// показывать клиенту нечего — набор тот же, что он уже получил.
	Version uint64 `json:"-"`
}

// TrackStore — последние рамки по камерам.
//
// Почему просто «последнее значение», а не очередь. Рамки живут долю
// секунды: если клиент не успел прочитать прошлый кадр, показывать ему
// накопленное бессмысленно — на экране всё равно нужен текущий кадр.
// Поэтому старые наборы не копятся, а заменяются новыми.
type TrackStore struct {
	mu       sync.RWMutex
	byCamera map[string]TracksSnapshot
	version  uint64
}

func NewTrackStore() *TrackStore {
	return &TrackStore{byCamera: make(map[string]TracksSnapshot)}
}

// Put сохраняет новый набор рамок камеры.
func (s *TrackStore) Put(snapshot TracksSnapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version++
	snapshot.Version = s.version
	s.byCamera[snapshot.CameraID] = snapshot
}

// Get возвращает последний набор рамок камеры.
func (s *TrackStore) Get(cameraID string) (TracksSnapshot, bool) {
	if s == nil {
		return TracksSnapshot{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	snapshot, ok := s.byCamera[cameraID]
	return snapshot, ok
}
