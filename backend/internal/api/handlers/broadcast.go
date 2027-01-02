package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/api/middleware"
	"github.com/nvr/backend/internal/service"
	"github.com/rs/zerolog/log"
)

// BroadcastHandler — трансляция камеры на внешние площадки (YouTube,
// VK Видео, Rutube, свой RTMP-приёмник).
//
// Публикует сервер: он берёт поток камеры из go2rtc и отправляет его по
// RTMP. Поэтому трансляция не зависит от того, открыт ли браузер
// оператора, и продолжается всю смену.
//
// Права: чтение состояния — как просмотр камеры (cameras.view), запуск и
// остановка — управление камерами (cameras.manage). Обе проверки делает
// общее правило прав на пути /api/v1/cameras, а доступ к самой камере —
// guard ниже: про скрытую камеру нельзя узнать даже то, что она вещает.
type BroadcastHandler struct {
	svc    *service.BroadcastService
	access *service.CameraAccessService
}

func NewBroadcastHandler(svc *service.BroadcastService) *BroadcastHandler {
	return &BroadcastHandler{svc: svc}
}

func (h *BroadcastHandler) WithAccess(access *service.CameraAccessService) *BroadcastHandler {
	h.access = access
	return h
}

// Get отдаёт состояние трансляции камеры.
//
// GET /api/v1/cameras/{id}/broadcast
func (h *BroadcastHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	st, err := h.svc.State(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// Start начинает трансляцию: сохраняет настройки и запускает публикацию.
//
// POST /api/v1/cameras/{id}/broadcast/start
func (h *BroadcastHandler) Start(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}

	var req service.BroadcastRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}

	st, err := h.svc.Start(r.Context(), id, req)
	if err != nil {
		// Ответ — состояние вместе с причиной: интерфейсу нужно и то, и
		// другое, иначе после отказа в карточке нечего показать.
		status := http.StatusBadRequest
		if st != nil {
			writeJSON(w, status, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// Stop останавливает трансляцию.
//
// POST /api/v1/cameras/{id}/broadcast/stop
func (h *BroadcastHandler) Stop(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	st, err := h.svc.Stop(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *BroadcastHandler) cameraID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return uuid.Nil, false
	}
	return id, true
}

// allows проверяет доступ к камере: трансляция показывает живой кадр, и
// правило доступа к камерам действует так же, как для просмотра.
func (h *BroadcastHandler) allows(r *http.Request, id uuid.UUID) bool {
	if h.access == nil {
		log.Error().Msg("проверка доступа к камерам не настроена")
		return false
	}
	return h.access.Allows(r.Context(), middleware.UserFromContext(r.Context()), id)
}
