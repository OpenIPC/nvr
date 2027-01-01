package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nvr/backend/internal/api/middleware"
)

// ArchiveBookmarkHandler — закладки архива: момент времени и пояснение.
//
// Закладка — заметка оператора к месту записи: «вот здесь машина выехала»,
// «с этого момента начали копать». Разбирая смену, оператор находит такое
// место и хочет вернуться к нему, не отыскивая его заново по шкале.
//
// Момент хранится как момент времени, а не как доля суток: шкала показывает
// сутки камеры, а закладка должна оставаться на своём месте и при смене
// пояса на рабочем месте (доли считались бы от полуночи в другом поясе).
type ArchiveBookmarkHandler struct {
	db    *pgxpool.Pool
	guard *AccessGuard
}

// NewArchiveBookmarkHandler создаёт обработчик закладок.
func NewArchiveBookmarkHandler(db *pgxpool.Pool) *ArchiveBookmarkHandler {
	return &ArchiveBookmarkHandler{db: db}
}

// WithGuard подключает проверку доступа к камерам.
func (h *ArchiveBookmarkHandler) WithGuard(guard *AccessGuard) *ArchiveBookmarkHandler {
	h.guard = guard
	return h
}

// archiveBookmark — закладка в том виде, в каком её видит интерфейс.
type archiveBookmark struct {
	ID        string    `json:"id"`
	CameraID  string    `json:"camera_id"`
	Timestamp time.Time `json:"timestamp"`
	Comment   string    `json:"comment"`
	// Author — имя автора (пусто, если пользователя удалили).
	Author    string    `json:"author,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// maxBookmarkComment — предел длины пояснения.
//
// Закладка — короткая пометка, а не протокол: длинный текст оператор
// всё равно не читает на шкале, зато он ломает вёрстку всплывающей метки.
const maxBookmarkComment = 500

// List отдаёт закладки одной камеры за отрезок времени.
// GET /api/v1/archive/bookmarks?camera_id=…&from=…&to=…
func (h *ArchiveBookmarkHandler) List(w http.ResponseWriter, r *http.Request) {
	cameraID, err := uuid.Parse(strings.TrimSpace(r.URL.Query().Get("camera_id")))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera_id"})
		return
	}
	// Без периода смысла нет: закладок за всю историю могут быть тысячи,
	// а шкале нужны сутки. Пустой период — ошибка в запросе, а не «всё».
	from := parseTimeParam(r, "from")
	to := parseTimeParam(r, "to")
	if from == nil || to == nil || !to.After(*from) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from and to are required"})
		return
	}

	if h.guard != nil && !h.guard.Allows(r, cameraID) {
		// Камера скрыта — отвечаем так же, как на камеру, которой нет:
		// иначе по разнице ответов можно перечислить парк.
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}

	rows, err := h.db.Query(r.Context(), `
		SELECT b.id, b.camera_id, b.ts, b.comment, COALESCE(u.username, ''), b.created_at
		  FROM archive_bookmarks b
		  LEFT JOIN users u ON u.id = b.created_by
		 WHERE b.camera_id = $1 AND b.ts >= $2 AND b.ts < $3
		 ORDER BY b.ts
		 LIMIT 500`, cameraID, *from, *to)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query failed"})
		return
	}
	defer rows.Close()

	items := make([]archiveBookmark, 0, 16)
	for rows.Next() {
		var b archiveBookmark
		var id, cam uuid.UUID
		if err := rows.Scan(&id, &cam, &b.Timestamp, &b.Comment, &b.Author, &b.CreatedAt); err != nil {
			continue
		}
		b.ID = id.String()
		b.CameraID = cam.String()
		items = append(items, b)
	}

	writeJSON(w, http.StatusOK, map[string]any{"bookmarks": items})
}

// Create ставит закладку.
// POST /api/v1/archive/bookmarks {"camera_id":"…","timestamp":"…","comment":"…"}
func (h *ArchiveBookmarkHandler) Create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CameraID  string          `json:"camera_id"`
		Timestamp json.RawMessage `json:"timestamp"`
		Comment   string          `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}

	cameraID, err := uuid.Parse(strings.TrimSpace(body.CameraID))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera_id"})
		return
	}

	ts, ok := parseBookmarkTime(body.Timestamp)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid timestamp"})
		return
	}

	comment := strings.TrimSpace(body.Comment)
	if len([]rune(comment)) > maxBookmarkComment {
		comment = string([]rune(comment)[:maxBookmarkComment])
	}

	if h.guard != nil && !h.guard.Allows(r, cameraID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}

	// Автор — из токена: под middleware прав пользователь уже в контексте.
	// Необязателен: закладка имеет смысл и без автора.
	var createdBy *uuid.UUID
	if user := middleware.UserFromContext(r.Context()); user != nil {
		createdBy = &user.ID
	}

	var b archiveBookmark
	var id uuid.UUID
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO archive_bookmarks (camera_id, ts, comment, created_by)
		VALUES ($1, $2, $3, $4)
		RETURNING id, camera_id, ts, comment, created_at`,
		cameraID, ts, comment, createdBy).
		Scan(&id, &cameraID, &b.Timestamp, &b.Comment, &b.CreatedAt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "create failed"})
		return
	}
	b.ID = id.String()
	b.CameraID = cameraID.String()
	if user := middleware.UserFromContext(r.Context()); user != nil {
		b.Author = user.Username
	}

	writeJSON(w, http.StatusCreated, b)
}

// Update меняет пояснение закладки.
// PATCH /api/v1/archive/bookmarks/{id} {"comment":"…"}
func (h *ArchiveBookmarkHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	var body struct {
		Comment *string `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Comment == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "comment is required"})
		return
	}

	comment := strings.TrimSpace(*body.Comment)
	if len([]rune(comment)) > maxBookmarkComment {
		comment = string([]rune(comment)[:maxBookmarkComment])
	}

	cameraID, err := h.bookmarkCamera(r, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}
	if h.guard != nil && !h.guard.Allows(r, cameraID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}

	if _, err := h.db.Exec(r.Context(),
		`UPDATE archive_bookmarks SET comment = $2 WHERE id = $1`, id, comment); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "update failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete убирает закладку.
// DELETE /api/v1/archive/bookmarks/{id}
func (h *ArchiveBookmarkHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	cameraID, err := h.bookmarkCamera(r, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}
	if h.guard != nil && !h.guard.Allows(r, cameraID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}

	if _, err := h.db.Exec(r.Context(),
		`DELETE FROM archive_bookmarks WHERE id = $1`, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "delete failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// bookmarkCamera — камера закладки: по ней проверяется доступ.
func (h *ArchiveBookmarkHandler) bookmarkCamera(r *http.Request, id uuid.UUID) (uuid.UUID, error) {
	var cameraID uuid.UUID
	err := h.db.QueryRow(r.Context(),
		`SELECT camera_id FROM archive_bookmarks WHERE id = $1`, id).Scan(&cameraID)
	return cameraID, err
}

// parseBookmarkTime читает момент времени из тела запроса.
//
// Принимаем и строку RFC3339 (её шлёт клиент), и секунды Unix: второе
// удобно при проверке руками через curl. Доли секунды сохраняются: кадр —
// это 1/25 секунды, и округлять момент до целой секунды значило бы
// возвращать оператора не к тому кадру, который он отметил.
func parseBookmarkTime(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 {
		return time.Time{}, false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		text = strings.TrimSpace(text)
		if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return t, true
		}
		if sec, err := strconv.ParseFloat(text, 64); err == nil {
			return time.Unix(0, int64(sec*float64(time.Second))), true
		}
		return time.Time{}, false
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return time.Unix(0, int64(number*float64(time.Second))), true
	}
	return time.Time{}, false
}
