package live

import (
	"sort"
	"sync"
	"time"
)

// Decision — одно решение детектора по объекту кадра.
//
// Событие в журнале отвечает на вопрос «что случилось», а решение — «что
// система сделала с этим объектом и почему». Второе нужно, когда оператор
// видит в кадре машину, а события нет: без причины это неотличимо от
// поломки.
type Decision struct {
	CameraID string    `json:"camera_id"`
	Time     time.Time `json:"timestamp"`
	Class    string    `json:"object_class"`
	TrackID  *int      `json:"track_id,omitempty"`
	Conf     float64   `json:"confidence"`
	// Decision — accepted, rejected или skipped.
	// skipped означает «не отказ, а другой путь»: лицо и номер идут
	// отдельным каналом распознавания, повторный кадр эпизода не пишется.
	Decision string `json:"decision"`
	// Reason — код причины: too_small:0.0021<0.0040, cooldown:30s,
	// episode_active, low_confidence:0.42<0.60. Код несёт числа, чтобы в
	// интерфейсе было видно, что именно менять в настройках.
	Reason string `json:"reason,omitempty"`
}

// ReasonCount — сколько раз причина встретилась за период.
type ReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// DecisionStore хранит последние решения детектора по камерам.
//
// В памяти, а не в базе: решения нужны «здесь и сейчас» (посмотреть, что
// происходит), а не как история. Хранить их в Postgres значило бы писать
// десятки строк в секунду на шумных камерах ради данных, которые никто не
// станет читать через месяц.
type DecisionStore struct {
	mu       sync.RWMutex
	byCamera map[string][]Decision
	// limit — сколько решений помним на камеру.
	limit int
}

// NewDecisionStore создаёт хранилище с заданным размером истории на камеру.
func NewDecisionStore(limit int) *DecisionStore {
	if limit <= 0 {
		limit = defaultDecisionLimit
	}
	return &DecisionStore{byCamera: make(map[string][]Decision), limit: limit}
}

const defaultDecisionLimit = 300

// Put добавляет решения одной камеры, сохраняя порядок поступления.
//
// nil-безопасен: подписчик может запуститься раньше, чем хранилище
// передадут в него.
func (s *DecisionStore) Put(cameraID string, decisions []Decision) {
	if s == nil || cameraID == "" || len(decisions) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	history := append(s.byCamera[cameraID], decisions...)
	// Старые записи выбрасываем: интересна свежая картина, а не архив.
	if len(history) > s.limit {
		history = history[len(history)-s.limit:]
	}
	s.byCamera[cameraID] = history
}

// Recent возвращает последние решения, новые первыми, и сколько их по
// причинам за период.
//
// cameraID пустой — значит по всем камерам: страница статистики открывается
// без выбора камеры.
func (s *DecisionStore) Recent(cameraID string, within time.Duration, limit int) (
	[]Decision, []ReasonCount, int, int, int) {

	if s == nil {
		return nil, nil, 0, 0, 0
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	cutoff := time.Now().Add(-within)

	s.mu.RLock()
	defer s.mu.RUnlock()

	cameras := make([]string, 0, len(s.byCamera))
	if cameraID != "" {
		cameras = append(cameras, cameraID)
	} else {
		for id := range s.byCamera {
			cameras = append(cameras, id)
		}
	}

	all := make([]Decision, 0, 256)
	for _, id := range cameras {
		for _, d := range s.byCamera[id] {
			if d.Time.Before(cutoff) {
				continue
			}
			all = append(all, d)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })

	reasons := make(map[string]int)
	accepted, rejected, skipped := 0, 0, 0
	for _, d := range all {
		switch d.Decision {
		case "accepted":
			accepted++
		case "rejected":
			rejected++
			if d.Reason != "" {
				// Причина с числами («too_small:0.0021<0.0040») — слишком
				// дробная для сводки: считаем по коду до двоеточия.
				reasons[reasonCode(d.Reason)]++
			}
		default:
			skipped++
		}
	}

	counts := make([]ReasonCount, 0, len(reasons))
	for reason, count := range reasons {
		counts = append(counts, ReasonCount{Reason: reason, Count: count})
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].Count != counts[j].Count {
			return counts[i].Count > counts[j].Count
		}
		return counts[i].Reason < counts[j].Reason
	})

	if len(all) > limit {
		all = all[:limit]
	}
	return all, counts, accepted, rejected, skipped
}

// reasonCode отрезает от причины её числовую часть.
func reasonCode(reason string) string {
	for i, r := range reason {
		if r == ':' {
			return reason[:i]
		}
	}
	return reason
}
