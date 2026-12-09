package watcher

import (
	"testing"
	"time"
)

func TestSpeakTextFor(t *testing.T) {
	f := Features{
		CameraName:    "Кухня",
		ObjectClass:   "person",
		MatchedName:   "Иван",
		PlateText:     "А123ВС",
		TriggerDetail: "человек",
		Time:          time.Date(2026, 12, 9, 21, 5, 0, 0, time.UTC),
	}

	got := speakTextFor("Внимание, {object} на камере {camera} в {time}", f)
	want := "Внимание, человек на камере Кухня в 21:05"
	if got != want {
		t.Fatalf("получено %q, ожидалось %q", got, want)
	}

	// Неизвестный класс не должен превращаться в код модели в речи.
	got = speakTextFor("Внимание, {object}", Features{ObjectClass: "bicycle"})
	if got != "Внимание," {
		t.Fatalf("неизвестный класс подставился в речь: %q", got)
	}
}
