package middleware

import (
	"net/http"
	"strings"

	"github.com/go-chi/jwtauth/v5"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/nvr/backend/internal/service"
)

// Auth объединяет два способа входа: токен сессии (JWT) и ключ доступа.
//
// Зачем свой middleware вместо пары jwtauth.Verifier + Authenticator.
// Нативному клиенту нужно подключаться без ежедневного входа по паролю,
// а ключ доступа — не JWT: стандартный Authenticator такой запрос отверг
// бы. Здесь оба пути сводятся к одному результату — набору утверждений
// (claims) в контексте, поэтому вся дальнейшая цепочка (проверка прав,
// доступ к камерам, определение клиента) работает без изменений.
//
// Токен ищется в заголовке Authorization, а также в query (`jwt`, `token`):
// поток событий и файлы архива открываются тегом/плеером, который заголовок
// передать не умеет.
func Auth(tokenAuth *jwtauth.JWTAuth, keys *service.APIKeyService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr := requestToken(r)
			if tokenStr == "" {
				writeJSON(w, http.StatusUnauthorized, "требуется вход")
				return
			}

			// Ключ доступа: проверяется в базе, права берутся у владельца.
			if service.IsAPIKey(tokenStr) {
				user, ok := keys.UserByToken(r.Context(), tokenStr)
				if !ok {
					writeJSON(w, http.StatusUnauthorized, "ключ доступа недействителен")
					return
				}
				// Метка клиента намеренно пустая: ограничения «веб/приложение»
				// относятся к входу по паролю, а ключ — отдельный способ доступа,
				// который администратор уже выдал осознанно.
				claims := jwt.New()
				_ = claims.Set("user_id", user.ID.String())
				_ = claims.Set("username", user.Username)
				_ = claims.Set("role", user.Role)
				next.ServeHTTP(w, r.WithContext(
					jwtauth.NewContext(r.Context(), claims, nil)))
				return
			}

			// Токен сессии.
			token, err := jwtauth.VerifyToken(tokenAuth, tokenStr)
			if err != nil || token == nil {
				writeJSON(w, http.StatusUnauthorized, "некорректный токен")
				return
			}
			// Токен продления рабочим не является: он живёт тридцать дней и
			// умеет только одно — обменяться на новую пару. Без этой проверки
			// украденный токен продления открывал бы весь API месяц.
			if typ, ok := token.Get("typ"); ok {
				if kind, _ := typ.(string); kind == "refresh" {
					writeJSON(w, http.StatusUnauthorized, "токен продления не даёт доступа")
					return
				}
			}
			// Ссылка на клип подписана тем же ключом, что и сессия, но
			// сессией не является: она разрешает скачать одну запись и не
			// должна открывать остальной API.
			if _, ok := token.Get("clip_path"); ok {
				writeJSON(w, http.StatusUnauthorized, "ссылка на запись не даёт доступа к API")
				return
			}
			next.ServeHTTP(w, r.WithContext(
				jwtauth.NewContext(r.Context(), token, nil)))
		})
	}
}

// requestToken вынимает токен из запроса.
func requestToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")); token != "" {
			return token
		}
	}
	if token := r.URL.Query().Get("jwt"); token != "" {
		return token
	}
	return r.URL.Query().Get("token")
}
