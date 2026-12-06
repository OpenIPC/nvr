package live

import (
	"testing"
	"time"
)

// Решение с числами в причине должно попадать в сводку по коду: иначе
// топ причин рассыпается на сотни строк «too_small:0.0021<0.0040».
func TestDecisionStoreGroupsReasonCodes(t *testing.T) {
	store := NewDecisionStore(10)
	now := time.Now()
	store.Put("cam1", []Decision{
		{CameraID: "cam1", Time: now, Decision: "rejected", Reason: "too_small:0.0021<0.0040"},
		{CameraID: "cam1", Time: now, Decision: "rejected", Reason: "too_small:0.0010<0.0040"},
		{CameraID: "cam1", Time: now, Decision: "rejected", Reason: "cooldown:30s"},
		{CameraID: "cam1", Time: now, Decision: "accepted", Reason: "episode_new"},
	})

	_, counts, accepted, rejected, _ := store.Recent("cam1", time.Hour, 50)

	if accepted != 1 || rejected != 3 {
		t.Fatalf("счётчики: accepted=%d rejected=%d", accepted, rejected)
	}
	if len(counts) != 2 {
		t.Fatalf("ожидалось 2 причины, получено %d: %+v", len(counts), counts)
	}
	if counts[0].Reason != "too_small" || counts[0].Count != 2 {
		t.Errorf("первая причина: %+v, ожидалась too_small×2", counts[0])
	}
}

// История на камеру ограничена: старые решения выбрасываются, новые первыми.
func TestDecisionStoreKeepsLimit(t *testing.T) {
	store := NewDecisionStore(3)
	base := time.Now()
	for i := 0; i < 10; i++ {
		store.Put("cam1", []Decision{{
			CameraID: "cam1",
			Time:     base.Add(time.Duration(i) * time.Millisecond),
			Decision: "rejected",
			Reason:   "static",
		}})
	}
	entries, _, _, rejected, _ := store.Recent("cam1", time.Hour, 100)
	if len(entries) != 3 {
		t.Fatalf("хвост истории: получено %d, ожидалось 3", len(entries))
	}
	if rejected != 3 {
		t.Errorf("счётчик отказов по хвосту: %d, ожидалось 3", rejected)
	}
	if !entries[0].Time.After(entries[2].Time) {
		t.Error("решения должны идти новыми первыми")
	}
}

// Пустой идентификатор камеры означает «по всем камерам»: страница
// статистики открывается без выбора камеры.
func TestDecisionStoreAllCameras(t *testing.T) {
	store := NewDecisionStore(10)
	now := time.Now()
	store.Put("cam1", []Decision{{CameraID: "cam1", Time: now, Decision: "accepted"}})
	store.Put("cam2", []Decision{{CameraID: "cam2", Time: now, Decision: "rejected", Reason: "static"}})

	entries, _, accepted, rejected, _ := store.Recent("", time.Hour, 50)
	if len(entries) != 2 || accepted != 1 || rejected != 1 {
		t.Fatalf("по всем камерам: entries=%d accepted=%d rejected=%d", len(entries), accepted, rejected)
	}
}

// nil-хранилище не паникует: подписчик может быть создан без него.
func TestDecisionStoreNilSafe(t *testing.T) {
	var store *DecisionStore
	store.Put("cam1", []Decision{{Decision: "accepted"}})
	entries, counts, _, _, _ := store.Recent("", time.Hour, 10)
	if entries != nil || counts != nil {
		t.Error("nil-хранилище должно возвращать пусто")
	}
}

// Старые решения не попадают в выборку по периоду.
func TestDecisionStoreRespectsSince(t *testing.T) {
	store := NewDecisionStore(10)
	store.Put("cam1", []Decision{
		{CameraID: "cam1", Time: time.Now().Add(-2 * time.Hour), Decision: "rejected", Reason: "static"},
		{CameraID: "cam1", Time: time.Now(), Decision: "accepted"},
	})
	entries, _, accepted, rejected, _ := store.Recent("cam1", time.Hour, 50)
	if len(entries) != 1 || accepted != 1 || rejected != 0 {
		t.Fatalf("entries=%d accepted=%d rejected=%d", len(entries), accepted, rejected)
	}
}
