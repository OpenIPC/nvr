package service

import (
	"context"
	"net"
	"testing"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
)

func TestCameraRTSPEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		cam      domain.Camera
		wantHost string
		wantPort string
	}{
		{
			name: "custom port in main_stream",
			cam: domain.Camera{
				IP:         "cam-gw.example.com",
				MainStream: "rtsp://user:pass@cam-gw.example.com:11554/live/main",
			},
			wantHost: "cam-gw.example.com",
			wantPort: "11554",
		},
		{
			name: "custom port in rtsp_url with percent-encoded password",
			cam: domain.Camera{
				IP:      "cam-gw.example.com",
				RTSPUrl: "rtsp://user:pass%21@cam-gw.example.com:12554/stream=0",
			},
			wantHost: "cam-gw.example.com",
			wantPort: "12554",
		},
		{
			name: "host and port in ip field without stream URL",
			cam: domain.Camera{
				IP: "cam-gw.example.com:12554",
			},
			wantHost: "cam-gw.example.com",
			wantPort: "12554",
		},
		{
			name: "portless stream URL borrows port from host:port in ip",
			cam: domain.Camera{
				IP:         "cam-gw.example.com:11554",
				MainStream: "rtsp://cam-gw.example.com/live/main",
			},
			wantHost: "cam-gw.example.com",
			wantPort: "11554",
		},
		{
			name: "default port 554 when no port configured",
			cam: domain.Camera{
				IP:         "192.168.1.50",
				MainStream: "rtsp://192.168.1.50/stream=0",
			},
			wantHost: "192.168.1.50",
			wantPort: "554",
		},
		{
			name: "fallback to sub_stream when main and ip empty",
			cam: domain.Camera{
				SubStream: "rtsp://cam.local:8554/stream=1",
			},
			wantHost: "cam.local",
			wantPort: "8554",
		},
		{
			name:     "empty camera returns empty host and port",
			cam:      domain.Camera{},
			wantHost: "",
			wantPort: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotHost, gotPort := cameraRTSPEndpoint(tc.cam)
			if gotHost != tc.wantHost || gotPort != tc.wantPort {
				t.Fatalf("cameraRTSPEndpoint() = (%q, %q), want (%q, %q)",
					gotHost, gotPort, tc.wantHost, tc.wantPort)
			}
		})
	}
}

func TestExpectedStreamPaths(t *testing.T) {
	mainOnlyID := uuid.New()
	rtspOnlyID := uuid.New()
	dualID := uuid.New()
	subOnlyID := uuid.New()

	cams := []domain.Camera{
		{ID: mainOnlyID, MainStream: "rtsp://host:11554/live/main"},
		{ID: rtspOnlyID, RTSPUrl: "rtsp://host:12554/stream=0"},
		{ID: dualID, MainStream: "rtsp://host/stream=0", SubStream: "rtsp://host/stream=1"},
		{ID: subOnlyID, SubStream: "rtsp://host/stream=1"},
	}

	got := expectedStreamPaths(cams)

	if !got[mainOnlyID.String()] {
		t.Errorf("expected main path for mainOnly camera")
	}
	if got[mainOnlyID.String()+"_sub"] {
		t.Errorf("unexpected _sub path when SubStream is empty")
	}
	if !got[rtspOnlyID.String()] || got[rtspOnlyID.String()+"_sub"] {
		t.Errorf("unexpected paths for rtspOnly camera: main=%v sub=%v",
			got[rtspOnlyID.String()], got[rtspOnlyID.String()+"_sub"])
	}
	if !got[dualID.String()] || !got[dualID.String()+"_sub"] {
		t.Errorf("expected both main and _sub paths for dual-stream camera")
	}
	if got[subOnlyID.String()] || !got[subOnlyID.String()+"_sub"] {
		t.Errorf("expected only _sub path for subOnly camera")
	}
}

func TestRestoreMissingPathsSkipsEmptySubStreamAndDeduplicates(t *testing.T) {
	singleID := uuid.New()
	dualID := uuid.New()

	cams := []domain.Camera{
		{ID: singleID, Name: "single", MainStream: "rtsp://host:11554/live"},
		{ID: dualID, Name: "dual", MainStream: "rtsp://host/m", SubStream: "rtsp://host/s"},
	}
	expected := expectedStreamPaths(cams)
	// Основной путь single уже есть в go2rtc; оба пути dual отсутствуют.
	existing := map[string]bool{
		singleID.String(): true,
	}

	calls := make(map[uuid.UUID]int)
	m := NewCameraStatusMonitor(nil, "").WithRestore(func(cam domain.Camera) error {
		calls[cam.ID]++
		return nil
	})

	m.restoreMissingPaths(context.Background(), cams, expected, existing)

	if calls[singleID] != 0 {
		t.Errorf("single-stream camera without sub_stream should not be restored, got %d calls", calls[singleID])
	}
	if calls[dualID] != 1 {
		t.Errorf("dual-stream camera missing both paths should be restored once, got %d calls", calls[dualID])
	}
}

func TestCameraReachableCustomPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	addr := ln.Addr().String()
	m := NewCameraStatusMonitor(nil, "")
	svc := &CameraService{}

	camByURL := domain.Camera{
		IP:         "127.0.0.1",
		MainStream: "rtsp://user:pass@" + addr + "/live/main",
	}
	if !m.cameraReachable(camByURL) {
		t.Errorf("CameraStatusMonitor.cameraReachable() = false for open custom port %s", addr)
	}
	if !svc.cameraReachable(context.Background(), &camByURL) {
		t.Errorf("CameraService.cameraReachable() = false for open custom port %s", addr)
	}

	camByHostPortIP := domain.Camera{
		IP: addr,
	}
	if !m.cameraReachable(camByHostPortIP) {
		t.Errorf("CameraStatusMonitor.cameraReachable() = false for host:port in IP %s", addr)
	}
}
