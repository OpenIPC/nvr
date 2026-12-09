package mqtt

import (
	"testing"
	"time"

	"github.com/nvr/backend/internal/nats"
)

func TestAudioOnThenOff(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.opts.AudioOffDelay = 20 * time.Millisecond

	b.PublishAudio(nats.MQTTAudioEvent{
		CameraID: camID, CameraName: "Двор", Class: "gunshot",
		LoudnessDB: -12, Time: time.Now(),
	})
	if got := fake.value("nvr/cam/audio/gunshot"); got != "ON" {
		t.Fatalf("gunshot = %q, want ON", got)
	}
	if got := fake.value("nvr/cam/audio/all"); got != "ON" {
		t.Fatalf("all = %q, want ON", got)
	}
	if got := fake.value("nvr/cam/audio/dBFS"); got != "-12" {
		t.Fatalf("dBFS = %q, want -12", got)
	}

	time.Sleep(60 * time.Millisecond)
	if got := fake.value("nvr/cam/audio/gunshot"); got != "OFF" {
		t.Fatalf("gunshot = %q, want OFF after delay", got)
	}
	if got := fake.value("nvr/cam/audio/all"); got != "OFF" {
		t.Fatalf("all = %q, want OFF after delay", got)
	}
}

func TestAudioAllStaysOnWhileAnotherTypeActive(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.opts.AudioOffDelay = time.Hour // таймеры не срабатывают сами

	b.PublishAudio(nats.MQTTAudioEvent{CameraID: camID, Class: "gunshot"})
	b.PublishAudio(nats.MQTTAudioEvent{CameraID: camID, Class: "scream"})

	b.audioMu.Lock()
	gunshot := b.audio["cam"]["gunshot"]
	scream := b.audio["cam"]["scream"]
	b.audioMu.Unlock()

	b.audioOff("cam", "gunshot", gunshot)
	if got := fake.value("nvr/cam/audio/all"); got != "ON" {
		t.Fatalf("all = %q, want ON пока жив scream", got)
	}
	b.audioOff("cam", "scream", scream)
	if got := fake.value("nvr/cam/audio/all"); got != "OFF" {
		t.Fatalf("all = %q, want OFF", got)
	}
}

func TestAudioOldTimerDoesNotExtinguishNewEvent(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.opts.AudioOffDelay = time.Hour

	b.PublishAudio(nats.MQTTAudioEvent{CameraID: camID, Class: "gunshot"})
	b.audioMu.Lock()
	old := b.audio["cam"]["gunshot"]
	b.audioMu.Unlock()

	// Новое событие того же класса заменило таймер.
	b.PublishAudio(nats.MQTTAudioEvent{CameraID: camID, Class: "gunshot"})
	b.audioOff("cam", "gunshot", old)

	if got := fake.value("nvr/cam/audio/gunshot"); got != "ON" {
		t.Fatalf("gunshot = %q, want ON: старый таймер не должен гасить новое событие", got)
	}
}
