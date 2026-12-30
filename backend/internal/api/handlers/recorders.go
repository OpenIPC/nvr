package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/repository/postgres"
	"github.com/nvr/backend/internal/service"
)

// RecorderHandler — видеорегистраторы: карточка устройства, его каналы и
// подключение каналов к серверу камерами.
//
// Отдельный обработчик от камер: регистратор — другое устройство со своими
// вопросами (какие каналы живы, есть ли диск, сколько на нём места), и
// смешивать их в одном файле значило бы получить обработчик, где половина
// методов решает чужие задачи.
type RecorderHandler struct {
	svc *service.DVRService
}

func NewRecorderHandler(svc *service.DVRService) *RecorderHandler {
	return &RecorderHandler{svc: svc}
}

// List отдаёт все регистраторы с каналами и дисками.
func (h *RecorderHandler) List(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.List(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if list == nil {
		list = []domain.Recorder{}
	}
	writeJSON(w, http.StatusOK, list)
}

// Get отдаёт один регистратор.
func (h *RecorderHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	rec, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, postgres.ErrRecorderNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// Create заводит регистратор.
//
// Ответ — уже опрошенное устройство: каналы, диск и часы заполняются сразу,
// чтобы оператор не гадал, верны ли логин и пароль.
func (h *RecorderHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateRecorderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверное тело запроса"})
		return
	}
	if err := validate.Struct(req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "нужно имя и адрес регистратора"})
		return
	}
	rec, err := h.svc.Create(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

// Update меняет карточку регистратора.
func (h *RecorderHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	var req domain.UpdateRecorderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверное тело запроса"})
		return
	}
	rec, err := h.svc.Update(r.Context(), id, req)
	if errors.Is(err, postgres.ErrRecorderNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// Delete убирает регистратор из списка.
func (h *RecorderHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		if errors.Is(err, postgres.ErrRecorderNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Refresh опрашивает регистратор немедленно.
//
// Ждёт ответа устройства и отдаёт свежую карточку: оператор нажал
// «Обновить» именно для того, чтобы увидеть результат сейчас.
func (h *RecorderHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	rec, err := h.svc.Refresh(r.Context(), id)
	if errors.Is(err, postgres.ErrRecorderNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// AttachChannel заводит камеру сервера по каналу регистратора.
func (h *RecorderHandler) AttachChannel(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	channel, err := strconv.Atoi(chi.URLParam(r, "channel"))
	if err != nil || channel < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный номер канала"})
		return
	}
	cam, err := h.svc.AttachChannel(r.Context(), id, channel)
	if errors.Is(err, postgres.ErrRecorderNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, cam)
}

// DetachChannel отвязывает канал от камеры (камера остаётся).
func (h *RecorderHandler) DetachChannel(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	channel, err := strconv.Atoi(chi.URLParam(r, "channel"))
	if err != nil || channel < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный номер канала"})
		return
	}
	if err := h.svc.DetachChannel(r.Context(), id, channel); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RecorderTimelineItem — запись из архива регистратора для шкалы времени.
//
// Поля те же, что у обычной записи сервера: так страница архива рисует
// дорожку одинаково, независимо от того, откуда взялись записи.
type RecorderTimelineItem struct {
	ID        string  `json:"id"`
	Recorder  string  `json:"recorder_id"`
	Channel   int     `json:"channel"`
	File      string  `json:"file"`
	StartTime string  `json:"start_time"`
	EndTime   string  `json:"end_time"`
	SizeBytes int64   `json:"size_bytes"`
}

// RecorderTimeline — записи канала из архива регистратора за сутки.
//
// Отдельный маршрут, а не параметр у /recordings/timeline: у регистратора
// записи лежат на его диске и ищутся его протоколом, а не в нашей базе.
// Живой запрос к устройству: список зависит от того, что сейчас на диске.
func (h *RecorderHandler) RecorderTimeline(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный идентификатор"})
		return
	}
	channel, err := strconv.Atoi(chi.URLParam(r, "channel"))
	if err != nil || channel < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверный номер канала"})
		return
	}
	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "нужна дата"})
		return
	}
	day, err := time.ParseInLocation("2006-01-02", dateStr, time.Local)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "неверная дата"})
		return
	}

	rec, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, postgres.ErrRecorderNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "регистратор не найден"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	files, err := h.svc.Files(r.Context(), rec, channel, day, day.AddDate(0, 0, 1))
	if err != nil {
		// Устройство недоступно или не отдало список — это не 500: оператору
		// нужно понять, что архив регистратора сейчас посмотреть нельзя.
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "не удалось прочитать архив регистратора: " + err.Error(),
		})
		return
	}

	items := make([]RecorderTimelineItem, 0, len(files))
	for _, f := range files {
		items = append(items, RecorderTimelineItem{
			ID:        fmt.Sprintf("dvr:%s:%s", rec.ID, f.Name),
			Recorder:  rec.ID.String(),
			Channel:   f.Channel,
			File:      f.Name,
			StartTime: f.Start.Format(time.RFC3339),
			EndTime:   f.End.Format(time.RFC3339),
			SizeBytes: f.Size,
		})
	}

	// Пояснение для интерфейса: почему записей нет. Диск — самая частая
	// причина, и по одному пустому списку это не понять.
	note := ""
	if len(rec.Disks) == 0 {
		note = "в регистраторе не найден диск"
	} else if len(items) == 0 {
		note = "за этот день записей нет"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"date":    dateStr,
		"channel": channel,
		"items":   items,
		"note":    note,
		// Воспроизведение архива регистратора появится отдельно: пока
		// устройство отдаёт только список файлов.
		"playback": false,
	})
}
