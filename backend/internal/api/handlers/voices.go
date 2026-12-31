package handlers

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
)

// --- Голосовые отпечатки (кто сказал) ---

// ListVoices возвращает справочник голосов.
// GET /api/v1/voices?all=true
func (h *RecognitionHandler) ListVoices(w http.ResponseWriter, r *http.Request) {
	withDisabled := r.URL.Query().Get("all") == "true"

	voices, err := h.repo.ListVoices(r.Context(), withDisabled)
	if err != nil {
		writeRecognitionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voices": voices, "total": len(voices)})
}

// CreateVoice записывает эталон голоса по событию речи: «это сказал himik».
//
// Вектор берётся у самого события (audio_events.speaker_embedding): детектор
// посчитал его, когда распознал фразу, и пересчитывать звук по хранилищу
// незачем. Событие без вектора (короткая фраза, модель была не готова) —
// 400 с понятной причиной: эталон из ничего не сделать.
// POST /api/v1/voices
func (h *RecognitionHandler) CreateVoice(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateVoicePrintRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "имя обязательно"})
		return
	}
	if req.EventID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "event_id обязателен"})
		return
	}

	emb, model, err := h.repo.VoiceEmbeddingForEvent(r.Context(), req.EventID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest,
			map[string]string{"error": "у события нет отпечатка голоса"})
		return
	}

	voice := &domain.VoicePrint{
		Name:      req.Name,
		UserID:    req.UserID,
		Embedding: emb,
		Model:     model,
		Enabled:   true,
	}
	if err := h.repo.CreateVoicePrint(r.Context(), voice); err != nil {
		writeRecognitionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, voice)
}

// DeleteVoice удаляет эталон голоса.
// DELETE /api/v1/voices/{id}
func (h *RecognitionHandler) DeleteVoice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if err := h.repo.DeleteVoicePrint(r.Context(), id); err != nil {
		writeRecognitionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
