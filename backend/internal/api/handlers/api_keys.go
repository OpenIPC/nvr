package handlers

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/api/middleware"
	"github.com/nvr/backend/internal/service"
	"github.com/rs/zerolog/log"
)

// APIKeyHandler — ключи доступа к API от имени пользователя.
//
// Зачем отдельная сущность. Токен входа живёт сутки: нативному клиенту
// (OpenIPC Viewer и подобным) пришлось бы хранить пароль и перелогиниваться
// каждый день. Ключ выдаётся один раз, показывается один раз и живёт до
// отзыва; права у него те же, что у владельца, — отдельного набора прав нет
// намеренно, иначе при смене прав пришлось бы объяснять, что с ключом стало.
//
// Право `users.manage` проверяет middleware по пути `/api/v1/users`.
type APIKeyHandler struct {
	svc *service.APIKeyService
}

func NewAPIKeyHandler(svc *service.APIKeyService) *APIKeyHandler {
	return &APIKeyHandler{svc: svc}
}

// apiKeyView — ключ для списка. Самого ключа здесь нет и быть не может:
// в базе лежит только хэш.
type apiKeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// List — ключи пользователя.
func (h *APIKeyHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := apiKeyUserID(w, r)
	if !ok {
		return
	}
	keys, err := h.svc.ListAPIKeys(r.Context(), userID)
	if err != nil {
		log.Error().Err(err).Msg("список ключей доступа")
		writeError(w, http.StatusInternalServerError, "не удалось получить ключи")
		return
	}
	views := make([]apiKeyView, 0, len(keys))
	for _, k := range keys {
		views = append(views, apiKeyView{
			ID:         k.ID.String(),
			Name:       k.Name,
			Prefix:     k.Prefix,
			CreatedAt:  k.CreatedAt,
			LastUsedAt: k.LastUsedAt,
			ExpiresAt:  k.ExpiresAt,
			RevokedAt:  k.RevokedAt,
		})
	}
	writeJSON(w, http.StatusOK, views)
}

// Create — выдать ключ.
//
// Ключ возвращается в ответе единственный раз, вместе с предупреждением:
// второй раз его не покажет никто, в базе только хэш. Клиенту нужно
// сохранить его сразу.
func (h *APIKeyHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := apiKeyUserID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
		// Days — срок жизни в днях; 0 — бессрочный.
		Days int `json:"days"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSONBody(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	token, key, err := h.svc.CreateAPIKey(r.Context(), userID, body.Name, body.Days)
	if err != nil {
		log.Error().Err(err).Msg("выдача ключа доступа")
		writeError(w, http.StatusInternalServerError, "не удалось выдать ключ")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":      key.ID.String(),
		"name":    key.Name,
		"prefix":  key.Prefix,
		"token":   token,
		"warning": "Ключ показывается один раз. Сохраните его: восстановить нельзя, только выпустить новый.",
	})
}

// Revoke — отозвать ключ.
//
// Отзыв необратим и действует сразу: владелец ключа будет получать 401
// со следующего же запроса, перезапуск сервера не нужен.
func (h *APIKeyHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	userID, ok := apiKeyUserID(w, r)
	if !ok {
		return
	}
	keyID, err := uuid.Parse(chi.URLParam(r, "keyId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "некорректный идентификатор ключа")
		return
	}
	if err := h.svc.RevokeAPIKey(r.Context(), userID, keyID); err != nil {
		log.Error().Err(err).Msg("отзыв ключа доступа")
		writeError(w, http.StatusNotFound, "ключ не найден")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiKeyUserID — чей ключ запрашивают.
//
// Путь `/users/{id}/api-keys` допускает и `me`: карточка «свои ключи»
// открывается без знания собственного идентификатора, а в интерфейсе его
// и нет под рукой.
func apiKeyUserID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := chi.URLParam(r, "id")
	if raw == "me" {
		if user := middleware.UserFromContext(r.Context()); user != nil {
			return user.ID, true
		}
		writeError(w, http.StatusUnauthorized, "требуется вход")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "некорректный идентификатор пользователя")
		return uuid.Nil, false
	}
	return id, true
}
