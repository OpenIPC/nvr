package mqtt

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/nats"
)

// newTestBridge собирает мост с одной известной камерой camID → "cam".
func newTestBridge(pub Publisher, hist EventHistory) *Bridge {
	b := NewBridge(pub, Options{
		TopicPrefix:   "nvr",
		EventTTL:      90 * time.Second,
		AudioOffDelay: time.Second,
		StatsInterval: time.Second,
	}, Deps{History: hist})
	b.slugs[camID] = "cam"
	return b
}

// detection возвращает событие детекции с текущим временем и случайным id.
func detection(ts time.Time) nats.MQTTDetectionEvent {
	return nats.MQTTDetectionEvent{
		ID:          uuid.New(),
		CameraID:    camID,
		CameraName:  "Двор",
		Time:        ts,
		ObjectClass: "person",
		Confidence:  0.9,
		BBox:        map[string]float64{"x": 10, "y": 20, "w": 30, "h": 40},
		FrameW:      100,
		FrameH:      100,
		TriggerType: "object",
	}
}

type fakeCameras struct {
	cams []CameraInfo
	err  error
}

func (f *fakeCameras) Cameras(context.Context) ([]CameraInfo, error) { return f.cams, f.err }

// fakeControl реализует ControlSink и запоминает вызовы.
type fakeControl struct {
	settings CameraSettings

	detectionCalled bool
	detectionOn     bool
	recordMode      string
	snapshotsOn     bool
	audioOn         bool
	motionOn        bool

	ptzTrackOn     bool
	ptzTrackActive bool
	moved          bool
	pan            float64
	tilt           float64
	zoom           float64
	stopped        bool
	presetToken    string
	presets        []PTZPreset
}

func (f *fakeControl) CameraSettings(context.Context, uuid.UUID) (CameraSettings, error) {
	return f.settings, nil
}

func (f *fakeControl) SetDetectionEnabled(_ context.Context, _ uuid.UUID, on bool) error {
	f.detectionCalled, f.detectionOn = true, on
	f.settings.DetectionEnabled = on
	return nil
}

func (f *fakeControl) SetRecordMode(_ context.Context, _ uuid.UUID, mode string) error {
	f.recordMode = mode
	f.settings.RecordMode = mode
	return nil
}

func (f *fakeControl) SetSaveSnapshots(_ context.Context, _ uuid.UUID, on bool) error {
	f.snapshotsOn = on
	f.settings.SaveSnapshots = on
	return nil
}

func (f *fakeControl) SetAudioDetection(_ context.Context, _ uuid.UUID, on bool) error {
	f.audioOn = on
	f.settings.AudioDetect = on
	return nil
}

func (f *fakeControl) SetMotionEvents(_ context.Context, _ uuid.UUID, on bool) error {
	f.motionOn = on
	f.settings.MotionEvents = on
	return nil
}

func (f *fakeControl) PTZMove(_ context.Context, _ uuid.UUID, pan, tilt, zoom float64, _ int) error {
	f.moved, f.pan, f.tilt, f.zoom = true, pan, tilt, zoom
	return nil
}

func (f *fakeControl) PTZStop(context.Context, uuid.UUID) error { f.stopped = true; return nil }

func (f *fakeControl) PTZGotoPreset(_ context.Context, _ uuid.UUID, token string) error {
	f.presetToken = token
	return nil
}

func (f *fakeControl) PTZPresets(context.Context, uuid.UUID) ([]PTZPreset, error) {
	return f.presets, nil
}

func (f *fakeControl) PTZTrackEnabled(context.Context, uuid.UUID) (bool, error) {
	return f.ptzTrackOn, nil
}

func (f *fakeControl) PTZTrackActive(context.Context, uuid.UUID) (bool, error) {
	return f.ptzTrackActive, nil
}

func (f *fakeControl) SetPTZTrackEnabled(_ context.Context, _ uuid.UUID, on bool) error {
	f.ptzTrackOn = on
	return nil
}

type fakeHistory struct {
	events []PastEvent
}

func (f *fakeHistory) RecentEvents(context.Context, time.Time) ([]PastEvent, error) {
	return f.events, nil
}

type fakeStats struct{ data map[string]any }

func (f *fakeStats) Stats(context.Context) map[string]any { return f.data }

type fakeSub struct {
	topics map[string]func(topic string, payload []byte)
}

func (f *fakeSub) Subscribe(topic string, handler func(topic string, payload []byte)) {
	if f.topics == nil {
		f.topics = map[string]func(topic string, payload []byte){}
	}
	f.topics[topic] = handler
}
