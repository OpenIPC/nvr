package service

import (
	"context"
	"math"
	"os"
	"testing"
	"time"
)

// TestPTZLiveReadOnly читает состояние и пресеты настоящей камеры.
//
// Запускается только при заданных переменных окружения:
//
//	PTZ_TEST_IP=192.168.1.8 PTZ_TEST_USER=... PTZ_TEST_PASS=... \
//	  go test ./internal/service -run TestPTZLiveReadOnly -v
//
// Ничего не двигает: проверяются только GetStatus и GetPresets. Так
// проверяется совместимость SOAP и разбор ответов на реальном устройстве,
// не рискуя положением камеры.
func TestPTZLiveReadOnly(t *testing.T) {
	ip := os.Getenv("PTZ_TEST_IP")
	if ip == "" {
		t.Skip("PTZ_TEST_IP не задан — живая проверка пропущена")
	}
	user := os.Getenv("PTZ_TEST_USER")
	pass := os.Getenv("PTZ_TEST_PASS")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client := NewPTZServiceClient()

	st, err := client.GetStatus(ctx, ip, user, pass)
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if !st.Supports {
		t.Fatal("камера не сообщила поддержку PTZ")
	}
	t.Logf("положение: pan=%.5f tilt=%.5f zoom=%.5f", st.Pan, st.Tilt, st.Zoom)

	presets, err := client.GetPresets(ctx, ip, user, pass)
	if err != nil {
		t.Fatalf("GetPresets: %v", err)
	}
	t.Logf("пресетов: %d", len(presets))
	for _, p := range presets {
		t.Logf("пресет token=%s name=%s", p.Token, p.Name)
	}
}

// TestPTZLiveMoveCycle проверяет движение и возврат в пресет на живой
// камере. Включается явно: PTZ_TEST_MOVE=1.
//
// Шаг маленький (8°), а перед движением сохраняется временный пресет —
// он же служит точкой возврата и удаляется после проверки. Так тест не
// оставляет мусора в настройках камеры.
func TestPTZLiveMoveCycle(t *testing.T) {
	if os.Getenv("PTZ_TEST_MOVE") != "1" {
		t.Skip("PTZ_TEST_MOVE не задан — проверка движения пропущена")
	}
	ip := os.Getenv("PTZ_TEST_IP")
	if ip == "" {
		t.Skip("PTZ_TEST_IP не задан")
	}
	user := os.Getenv("PTZ_TEST_USER")
	pass := os.Getenv("PTZ_TEST_PASS")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	client := NewPTZServiceClient()

	start, err := client.GetStatus(ctx, ip, user, pass)
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}

	token, err := client.SetPreset(ctx, ip, user, pass, "nvr-autotest")
	if err != nil {
		t.Fatalf("SetPreset: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if err := client.RemovePreset(cleanupCtx, ip, user, pass, token); err != nil {
			t.Logf("удалить временный пресет не удалось: %v", err)
		}
	})

	if err := client.RelativeMove(ctx, ip, user, pass, 8, 0, 0.25); err != nil {
		t.Fatalf("RelativeMove: %v", err)
	}
	time.Sleep(2 * time.Second)

	moved, err := client.GetStatus(ctx, ip, user, pass)
	if err != nil {
		t.Fatalf("GetStatus после движения: %v", err)
	}
	if math.Abs(moved.Pan-start.Pan) < 0.005 {
		t.Fatalf("камера не сдвинулась: было %.5f, стало %.5f", start.Pan, moved.Pan)
	}
	t.Logf("сдвиг: pan %.5f -> %.5f", start.Pan, moved.Pan)

	if err := client.GotoPreset(ctx, ip, user, pass, token); err != nil {
		t.Fatalf("GotoPreset: %v", err)
	}
	time.Sleep(2 * time.Second)

	back, err := client.GetStatus(ctx, ip, user, pass)
	if err != nil {
		t.Fatalf("GetStatus после возврата: %v", err)
	}
	if math.Abs(back.Pan-start.Pan) > 0.03 {
		t.Fatalf("камера не вернулась в пресет: было %.5f, стало %.5f", start.Pan, back.Pan)
	}
	t.Logf("возврат: pan %.5f (исходное %.5f)", back.Pan, start.Pan)
}
