package nats

import (
	"testing"

	"github.com/nvr/backend/internal/domain"
)

// Событие «человек с лицом и номером» должно давать ВСЕ триггеры, а не один.
//
// Раньше в запись попадал только первый по приоритету, и журнал терял
// остальные: по событию нельзя было понять, что в кадре было ещё и лицо.
func TestTriggersForCollectsAll(t *testing.T) {
	s := &DetectionSubscriber{}
	ev := &DetectionEvent{
		ObjectClass:    "car",
		RecognizePlate: &PlateProbe{Text: "А123ВС45", Confidence: 0.9},
		RecognizeFace:  &FaceProbe{Embedding: []float32{0.1, 0.2}},
		Metadata:       map[string]any{"crossing": "forward"},
	}
	match := domain.MatchResult{Type: domain.MatchKnown, Name: "Иван"}

	triggers := s.triggersFor(ev, match)

	if len(triggers) != 4 {
		t.Fatalf("ожидалось 4 триггера, получено %d: %+v", len(triggers), triggers)
	}
	// Порядок задаёт важность: главный триггер уходит в уведомления и вебхуки.
	want := []domain.TriggerType{
		domain.TriggerPlate, domain.TriggerFace, domain.TriggerLine, domain.TriggerObject,
	}
	for i, w := range want {
		if triggers[i].Type != w {
			t.Errorf("триггер %d: получено %q, ожидалось %q", i, triggers[i].Type, w)
		}
	}
	if triggers[0].Detail != "Иван" {
		t.Errorf("номер: получено %q, ожидалось имя из справочника", triggers[0].Detail)
	}
}

// Номер без записи в справочнике — тоже триггер: оператор должен видеть, что
// камера прочитала номер, даже если владелец неизвестен.
func TestTriggersForUnknownPlate(t *testing.T) {
	s := &DetectionSubscriber{}
	ev := &DetectionEvent{
		ObjectClass:    "car",
		RecognizePlate: &PlateProbe{Text: "В777АА77"},
	}
	triggers := s.triggersFor(ev, domain.MatchResult{Type: domain.MatchUnknown})

	if len(triggers) != 2 {
		t.Fatalf("ожидалось 2 триггера, получено %d: %+v", len(triggers), triggers)
	}
	if triggers[0].Type != domain.TriggerPlate || triggers[0].Detail != "неизвестный: В777АА77" {
		t.Errorf("номер: получено %+v", triggers[0])
	}
}

// Обычная детекция объекта без распознавания — один триггер, как и раньше:
// массив не должен порождать дубли.
func TestTriggersForPlainObject(t *testing.T) {
	s := &DetectionSubscriber{}
	ev := &DetectionEvent{ObjectClass: "person"}

	triggers := s.triggersFor(ev, domain.MatchResult{Type: domain.MatchUnknown})

	if len(triggers) != 1 {
		t.Fatalf("ожидался 1 триггер, получено %d: %+v", len(triggers), triggers)
	}
	if triggers[0].Type != domain.TriggerObject || triggers[0].Detail != "person" {
		t.Errorf("получено %+v", triggers[0])
	}
}
