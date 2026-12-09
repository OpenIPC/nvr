package mqtt

import (
	"context"
	"testing"
)

func TestStatusRoles(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Cameras = &fakeCameras{cams: []CameraInfo{{ID: camID, Name: "Двор", Status: "online"}}}
	b.deps.Control = &fakeControl{settings: CameraSettings{
		DetectionEnabled: true, RecordMode: "event", AudioDetect: true,
	}}

	b.publishStatuses(context.Background())
	for _, role := range []string{"detect", "record", "audio"} {
		if got := fake.value("nvr/cam/status/" + role); got != "online" {
			t.Fatalf("%s = %q, want online", role, got)
		}
	}
	if got := fake.value("nvr/cam/detect/state"); got != "ON" {
		t.Fatalf("detect state = %q", got)
	}
	if got := fake.value("nvr/cam/recordings/state"); got != "ON" {
		t.Fatalf("recordings state = %q", got)
	}
}

func TestStatusDisabledWhenDetectionOff(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Cameras = &fakeCameras{cams: []CameraInfo{{ID: camID, Name: "Двор", Status: "online"}}}
	b.deps.Control = &fakeControl{settings: CameraSettings{RecordMode: "off"}}

	b.publishStatuses(context.Background())
	if got := fake.value("nvr/cam/status/detect"); got != "disabled" {
		t.Fatalf("detect = %q, want disabled", got)
	}
	if got := fake.value("nvr/cam/status/record"); got != "disabled" {
		t.Fatalf("record = %q, want disabled", got)
	}
}

func TestStatusOfflineWins(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Cameras = &fakeCameras{cams: []CameraInfo{{ID: camID, Name: "Двор", Status: "offline"}}}
	b.deps.Control = &fakeControl{settings: CameraSettings{DetectionEnabled: true, RecordMode: "event"}}

	b.publishStatuses(context.Background())
	if got := fake.value("nvr/cam/status/detect"); got != "offline" {
		t.Fatalf("detect = %q, want offline", got)
	}
}
