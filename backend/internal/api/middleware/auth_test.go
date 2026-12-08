package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/jwtauth/v5"
)

// Ссылка на клип подписана тем же ключом, что и сессия, поэтому её токен
// обязан отвергаться обычной авторизацией: иначе пятиминутная ссылка на файл
// открывает весь API аккаунта (Qodo, PR #22).
func TestAuthRefusesAClipLinkToken(t *testing.T) {
	ta := jwtauth.New("HS256", []byte("test-secret"), nil)

	mint := func(extra map[string]any) string {
		claims := map[string]any{
			"user_id": "u-1",
			"exp":     time.Now().Add(time.Minute).Unix(),
		}
		for k, v := range extra {
			claims[k] = v
		}
		_, tok, err := ta.Encode(claims)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return tok
	}

	clip := mint(map[string]any{"clip_path": "local:/nvr/video/a.mp4"})

	reached := false
	h := Auth(ta, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
	}))
	h.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/api/v1/cameras?jwt="+url.QueryEscape(clip), nil))
	if reached {
		t.Fatal("a clip link token must not authenticate a normal API request")
	}

	// Положительный контроль: обычный токен сессии по-прежнему проходит.
	session := mint(nil)
	reached = false
	h.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/api/v1/cameras?jwt="+url.QueryEscape(session), nil))
	if !reached {
		t.Fatal("a session token must still authenticate")
	}
}
