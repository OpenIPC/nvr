package handlers

import (
	"testing"
	"time"

	"github.com/go-chi/jwtauth/v5"
)

// Ссылка на клип подписана под конкретную запись: если токен пришёл с другим
// путём, файл отдавать нельзя, даже когда у аккаунта есть доступ к камере
// (Qodo, PR #22).
func TestClipTokenIsBoundToItsPath(t *testing.T) {
	ta := jwtauth.New("HS256", []byte("s"), nil)

	_, clip, err := ta.Encode(map[string]any{
		"user_id":   "u-1",
		"clip_path": "local:/a.mp4",
		"exp":       time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	if !clipTokenAllowsPath(ta, clip, "local:/a.mp4") {
		t.Fatal("the link must open the recording it was made for")
	}
	if clipTokenAllowsPath(ta, clip, "local:/b.mp4") {
		t.Fatal("the link must not open another recording")
	}

	// Обычный токен сессии этим помощником не ограничивается: его проверяет
	// guard по доступу к камере, как раньше.
	_, st, err := ta.Encode(map[string]any{
		"user_id": "u-1",
		"exp":     time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !clipTokenAllowsPath(ta, st, "local:/b.mp4") {
		t.Fatal("a session token must be left to the guard, not refused here")
	}
}
