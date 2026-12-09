package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/service"
)

// PTZHandler — управление поворотными камерами (ONVIF PTZ).
type PTZHandler struct {
	svc *service.CameraService
	// auto — авто-возврат в домашний пресет. Может быть nil: тогда
	// пульт работает как раньше, без возврата.
	auto *service.PTZAutoService
	// track — слежение за человеком. Может быть nil.
	track *service.PTZTrackService
}

func NewPTZHandler(svc *service.CameraService) *PTZHandler {
	return &PTZHandler{svc: svc}
}

// WithAuto подключает авто-возврат.
func (h *PTZHandler) WithAuto(auto *service.PTZAutoService) *PTZHandler {
	h.auto = auto
	return h
}

// WithTracker подключает слежение.
func (h *PTZHandler) WithTracker(track *service.PTZTrackService) *PTZHandler {
	h.track = track
	return h
}

// markActivity сбрасывает таймер возврата после ручного движения и
// временно запрещает слежению перехватывать управление.
func (h *PTZHandler) markActivity(id uuid.UUID) {
	if h.auto != nil {
		h.auto.MarkActivity(id)
	}
	if h.track != nil {
		h.track.Pause(id, 2*time.Minute)
	}
}

// Status возвращает текущее положение камеры.
// GET /api/v1/cameras/{id}/ptz/status
func (h *PTZHandler) Status(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	st, err := h.svc.PTZStatus(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type ptzMoveRequest struct {
	// Скорость по осям в диапазоне -1..1.
	Pan  float64 `json:"pan"`
	Tilt float64 `json:"tilt"`
	Zoom float64 `json:"zoom"`
	// Сколько миллисекунд двигаться, после чего камера остановится.
	DurationMs int `json:"duration_ms"`
}

// Move запускает движение камеры.
// POST /api/v1/cameras/{id}/ptz/move
func (h *PTZHandler) Move(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	var req ptzMoveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if req.DurationMs == 0 {
		req.DurationMs = 500 // короткий шаг по умолчанию
	}

	if err := h.svc.PTZMove(r.Context(), id, req.Pan, req.Tilt, req.Zoom, req.DurationMs); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "ptz move failed",
			"details": err.Error(),
		})
		return
	}
	h.markActivity(id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// Stop останавливает движение камеры.
// POST /api/v1/cameras/{id}/ptz/stop
func (h *PTZHandler) Stop(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if err := h.svc.PTZStop(r.Context(), id); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "ptz stop failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// Presets возвращает список сохранённых позиций.
// GET /api/v1/cameras/{id}/ptz/presets
func (h *PTZHandler) Presets(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	presets, err := h.svc.PTZPresets(r.Context(), id)
	if err != nil {
		// Нет поддержки пресетов — это не ошибка, просто пустой список.
		writeJSON(w, http.StatusOK, []service.PTZPreset{})
		return
	}
	if presets == nil {
		presets = []service.PTZPreset{}
	}
	writeJSON(w, http.StatusOK, presets)
}

type ptzPresetRequest struct {
	Token string `json:"token"`
}

// GotoPreset переходит к сохранённой позиции.
// POST /api/v1/cameras/{id}/ptz/presets/goto
func (h *PTZHandler) GotoPreset(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	var req ptzPresetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "token is required"})
		return
	}

	if err := h.svc.PTZGotoPreset(r.Context(), id, req.Token); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "goto preset failed",
			"details": err.Error(),
		})
		return
	}
	h.markActivity(id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

type ptzRelativeRequest struct {
	PanDeg  float64 `json:"pan_deg"`
	TiltDeg float64 `json:"tilt_deg"`
	// Speed — доля от максимальной скорости (0.05..1). Ноль — 0.5.
	Speed float64 `json:"speed"`
}

// RelativeMove смещает камеру на угол в градусах.
// POST /api/v1/cameras/{id}/ptz/relative
func (h *PTZHandler) RelativeMove(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	var req ptzRelativeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	// Нулевое смещение — присланный пустой запрос; выполнять нечего.
	if req.PanDeg == 0 && req.TiltDeg == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pan_deg or tilt_deg is required"})
		return
	}

	if err := h.svc.PTZRelativeMove(r.Context(), id, req.PanDeg, req.TiltDeg, req.Speed); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "ptz relative move failed",
			"details": err.Error(),
		})
		return
	}
	h.markActivity(id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

type ptzPresetNameRequest struct {
	Name string `json:"name"`
}

// SetPreset сохраняет текущее положение камеры под именем.
// POST /api/v1/cameras/{id}/ptz/presets
func (h *PTZHandler) SetPreset(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	var req ptzPresetNameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	token, err := h.svc.PTZSetPreset(r.Context(), id, req.Name)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "set preset failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

// RemovePreset удаляет сохранённую позицию.
// DELETE /api/v1/cameras/{id}/ptz/presets/{token}
func (h *PTZHandler) RemovePreset(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	token := chi.URLParam(r, "token")
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "token is required"})
		return
	}

	if err := h.svc.PTZRemovePreset(r.Context(), id, token); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "remove preset failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// SetHome запоминает текущее положение как домашнее.
// POST /api/v1/cameras/{id}/ptz/home/set
func (h *PTZHandler) SetHome(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if err := h.svc.PTZSetHome(r.Context(), id); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "set home failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// GoHome переводит камеру в домашнее положение.
// POST /api/v1/cameras/{id}/ptz/home/goto
func (h *PTZHandler) GoHome(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if err := h.svc.PTZGoHome(r.Context(), id); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "go home failed",
			"details": err.Error(),
		})
		return
	}
	h.markActivity(id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// AutoSettings отдаёт настройки авто-возврата.
// GET /api/v1/cameras/{id}/ptz/auto
func (h *PTZHandler) AutoSettings(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if h.auto == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "авто-возврат не настроен"})
		return
	}

	st, err := h.auto.State(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "не удалось прочитать настройки"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// UpdateAutoSettings сохраняет настройки авто-возврата.
// PATCH /api/v1/cameras/{id}/ptz/auto
func (h *PTZHandler) UpdateAutoSettings(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if h.auto == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "авто-возврат не настроен"})
		return
	}

	var req service.PTZAutoSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}

	// Запись домашнего положения — это настройка, а не работа: если сейчас
	// включено слежение, оно ведёт камеру и в момент снятия координат
	// объектив смотрит уже не туда, куда его поставил человек. В итоге в
	// «дом» записывалась чужая точка (проверено: записалось pan=0 tilt=0).
	if req.RememberHome && h.track != nil {
		h.track.Pause(id, 2*time.Minute)
	}

	settings, err := h.auto.SetSettings(r.Context(), id, req)
	if err != nil {
		// Неверный пресет — ошибка ввода, а не сбой камеры: пульт должен
		// показать текст, по которому понятно, что делать дальше.
		if errors.Is(err, service.ErrBadPreset) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "save ptz auto failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// TrackSettings отдаёт настройки слежения и состояние.
// GET /api/v1/cameras/{id}/ptz/track
func (h *PTZHandler) TrackSettings(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if h.track == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "слежение не настроено"})
		return
	}

	st, err := h.track.State(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "не удалось прочитать настройки"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// UpdateTrackSettings сохраняет настройки слежения.
// PATCH /api/v1/cameras/{id}/ptz/track
func (h *PTZHandler) UpdateTrackSettings(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if h.track == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "слежение не настроено"})
		return
	}

	var req service.PTZTrackSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	settings, err := h.track.SetSettings(r.Context(), id, req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "save ptz track failed",
			"details": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, settings)
}
