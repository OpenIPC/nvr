package mqtt

import (
	"encoding/json"
	"testing"
)

func TestDetectSetPersistsAndEchoesState(t *testing.T) {
	fake := &fakePublisher{}
	ctl := &fakeControl{settings: CameraSettings{DetectionEnabled: true}}
	b := newTestBridge(fake, nil)
	b.deps.Control = ctl
	b.opts.ControlEnabled = true

	b.handleCommand("detect", "cam", []byte("OFF"))
	if !ctl.detectionCalled || ctl.detectionOn {
		t.Fatalf("control = called:%v on:%v", ctl.detectionCalled, ctl.detectionOn)
	}
	if got := fake.value("nvr/cam/detect/state"); got != "OFF" {
		t.Fatalf("state = %q, want OFF", got)
	}
}

func TestRecordingsSetUsesEventMode(t *testing.T) {
	ctl := &fakeControl{settings: CameraSettings{RecordMode: "off"}}
	b := newTestBridge(&fakePublisher{}, nil)
	b.deps.Control = ctl
	b.opts.ControlEnabled = true

	b.handleCommand("recordings", "cam", []byte("ON"))
	if ctl.recordMode != "event" {
		t.Fatalf("record mode = %q, want event", ctl.recordMode)
	}
	b.handleCommand("recordings", "cam", []byte("OFF"))
	if ctl.recordMode != "off" {
		t.Fatalf("record mode = %q, want off", ctl.recordMode)
	}
}

func TestCommandsIgnoredWhenControlDisabled(t *testing.T) {
	ctl := &fakeControl{}
	b := newTestBridge(&fakePublisher{}, nil)
	b.deps.Control = ctl

	b.handleCommand("detect", "cam", []byte("OFF"))
	if ctl.detectionCalled {
		t.Fatal("команда применена при выключенном управлении")
	}
}

func TestUnknownCameraIgnored(t *testing.T) {
	ctl := &fakeControl{}
	b := newTestBridge(&fakePublisher{}, nil)
	b.deps.Control = ctl
	b.opts.ControlEnabled = true

	b.handleCommand("detect", "no-such-camera", []byte("OFF"))
	if ctl.detectionCalled {
		t.Fatal("команда применена для неизвестной камеры")
	}
}

func TestPTZCommands(t *testing.T) {
	ctl := &fakeControl{presets: []PTZPreset{{Token: "tok-home", Name: "Дом"}}}
	b := newTestBridge(&fakePublisher{}, nil)
	b.deps.Control = ctl
	b.opts.ControlEnabled = true

	b.handlePTZ("cam", []byte("MOVE_LEFT"))
	if !ctl.moved || ctl.pan >= 0 {
		t.Fatalf("move = moved:%v pan:%v", ctl.moved, ctl.pan)
	}
	b.handlePTZ("cam", []byte("STOP"))
	if !ctl.stopped {
		t.Fatal("stop не вызван")
	}
	b.handlePTZ("cam", []byte("preset_Дом"))
	if ctl.presetToken != "tok-home" {
		t.Fatalf("preset = %q, want tok-home", ctl.presetToken)
	}
}

func TestOnConnectPublishesCameraActivity(t *testing.T) {
	fake := &fakePublisher{}
	sub := &fakeSub{}
	b := newTestBridge(fake, nil)
	b.deps.Sub = sub
	b.deps.Cameras = &fakeCameras{cams: []CameraInfo{{ID: camID, Name: "Двор", Status: "online"}}}
	b.deps.Control = &fakeControl{settings: CameraSettings{DetectionEnabled: true, RecordMode: "event"}}

	b.subscribeCommands()
	handler := sub.topics["nvr/onConnect"]
	if handler == nil {
		t.Fatal("нет подписки на nvr/onConnect")
	}
	handler(Message{Topic: "nvr/onConnect"})

	var got struct {
		Cameras map[string]map[string]any `json:"cameras"`
	}
	if err := json.Unmarshal(fake.lastPayload("nvr/camera_activity"), &got); err != nil {
		t.Fatalf("camera_activity не разобрана: %v", err)
	}
	cam := got.Cameras["cam"]
	if cam == nil || cam["online"] != true || cam["detect"] != true {
		t.Fatalf("activity = %v", got)
	}
}

func TestTopicCamera(t *testing.T) {
	cases := []struct {
		topic, camera string
		ok            bool
	}{
		{"nvr/front/detect/set", "front", true},
		{"nvr/front/ptz", "front", true},
		{"nvr/events", "", false},
		{"other/front/detect/set", "front", true}, // префикс срезается вызывающим
	}
	for _, c := range cases {
		camera, ok := topicCamera(c.topic, "nvr")
		if c.topic == "other/front/detect/set" {
			// Без совпадения префикса функция не должна находить камеру.
			if ok {
				t.Errorf("%q: ожидался отказ", c.topic)
			}
			continue
		}
		if camera != c.camera || ok != c.ok {
			t.Errorf("%q => %q,%v want %q,%v", c.topic, camera, ok, c.camera, c.ok)
		}
	}
}

// Retained-команда — повтор старой: брокер отдаёт её каждому подписчику,
// и применять её снова нельзя.
func TestRetainedCommandIgnored(t *testing.T) {
	ctl := &fakeControl{settings: CameraSettings{DetectionEnabled: true}}
	sub := &fakeSub{}
	b := newTestBridge(&fakePublisher{}, nil)
	b.deps.Control = ctl
	b.deps.Sub = sub
	b.opts.ControlEnabled = true

	b.subscribeCommands()
	handler := sub.topics["nvr/+/detect/set"]
	if handler == nil {
		t.Fatal("нет подписки на detect/set")
	}
	handler(Message{Topic: "nvr/cam/detect/set", Payload: []byte("OFF"), Retained: true})
	if ctl.detectionCalled {
		t.Fatal("retained-команда применена повторно")
	}
	handler(Message{Topic: "nvr/cam/detect/set", Payload: []byte("OFF")})
	if !ctl.detectionCalled || ctl.detectionOn {
		t.Fatal("свежая команда не применена")
	}
}
