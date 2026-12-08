package cameraevents

import (
	"testing"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
)

type fakePublisher struct {
	published int
}

func (f *fakePublisher) Publish(string, []byte) error {
	f.published++
	return nil
}

// Порог уверенности отсекает ложные «машины» бортовой детекции: ночью
// камера объявляет машиной шум матрицы с уверенностью 0.12–0.2.
func TestEmitDropsLowConfidence(t *testing.T) {
	pub := &fakePublisher{}
	m := NewManager(nil, pub)
	cam := domain.Camera{ID: uuid.New(), Name: "тест", IP: "192.168.1.106"}
	settings := domain.CameraEventsSettings{Objects: true, MinConfidence: 0.5, MinIntervalSec: 5}

	low := Event{ObjectClass: "car", Confidence: 0.15, Timestamp: 1}
	if err := m.emit(cam, settings, "openipc", low); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if pub.published != 0 {
		t.Fatalf("событие с уверенностью 0.15 опубликовано (всего %d)", pub.published)
	}

	high := Event{ObjectClass: "car", Confidence: 0.72, Timestamp: 2}
	if err := m.emit(cam, settings, "openipc", high); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if pub.published != 1 {
		t.Fatalf("уверенное событие не опубликовано (всего %d)", pub.published)
	}
}

// Порог не должен выключать приём движения: у него нет класса, а
// уверенность фиксированная.
func TestEmitKeepsMotionBelowThreshold(t *testing.T) {
	pub := &fakePublisher{}
	m := NewManager(nil, pub)
	cam := domain.Camera{ID: uuid.New(), Name: "тест"}
	settings := domain.CameraEventsSettings{Motion: true, MinConfidence: 0.9, MinIntervalSec: 5}

	if err := m.emit(cam, settings, "openipc", Event{ObjectClass: "motion", Confidence: 0.5, Timestamp: 1}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if pub.published != 1 {
		t.Fatalf("движение отсечено порогом (всего %d)", pub.published)
	}
}
