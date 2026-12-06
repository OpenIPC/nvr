package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/notify"
)

// TelegramBotStore — настройки голосового общения и настройки уведомлений.
//
// Из настроек уведомлений берётся токен: отдельного бота у системы нет,
// тревоги и вопросы идут в один чат.
type TelegramBotStore interface {
	GetTelegramBotSettings(ctx context.Context) (*domain.TelegramBotSettings, error)
	UpdateTelegramBotSettings(ctx context.Context, cfg domain.TelegramBotSettings) error
	GetServerSettings(ctx context.Context) (*domain.ServerSettings, error)
}

// BotSpeaker озвучивает текст. Может быть nil: тогда проверка связи
// отправляет обычное сообщение.
type BotSpeaker interface {
	Speak(ctx context.Context, text, voice string) ([]byte, error)
}

// TelegramBotHandler обслуживает страницу настроек голосового общения.
type TelegramBotHandler struct {
	store   TelegramBotStore
	speaker BotSpeaker
}

// NewTelegramBotHandler собирает обработчик настроек бота.
func NewTelegramBotHandler(store TelegramBotStore) *TelegramBotHandler {
	return &TelegramBotHandler{store: store}
}

// WithSpeaker подключает синтез речи для проверки голосом.
func (h *TelegramBotHandler) WithSpeaker(s BotSpeaker) *TelegramBotHandler {
	h.speaker = s
	return h
}

// botStatus — состояние бота для страницы: какому боту писать и в какой чат.
type botStatus struct {
	// Bot — @имя бота. Пусто, если узнать не удалось.
	Bot string `json:"bot,omitempty"`
	// ChatID — чат, куда уходят тревоги и откуда разрешены вопросы.
	ChatID string `json:"chat_id,omitempty"`
	// Connected — Telegram ответил на запрос.
	Connected bool `json:"connected"`
	// Voice — синтез речи доступен: голосовые ответы заработают.
	Voice bool `json:"voice"`
	// Error — почему состояние недоступно.
	Error string `json:"error,omitempty"`
}

// Get отдаёт настройки бота и его состояние.
//
// Состояние (имя бота) запрашивается у Telegram при каждом открытии
// страницы: это один короткий запрос, зато оператор сразу видит, что
// токен живой и бот отвечает. Иначе «настройка сохранена» ничего не
// говорит о том, работает ли она.
func (h *TelegramBotHandler) Get(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.store.GetTelegramBotSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	status := h.status(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{
		"settings": cfg,
		"status":   status,
	})
}

// status опрашивает Telegram и возвращает состояние бота.
func (h *TelegramBotHandler) status(ctx context.Context) botStatus {
	out := botStatus{Voice: h.speaker != nil}

	settings, err := h.store.GetServerSettings(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}

	tg := settings.Notifications.Telegram
	out.ChatID = tg.ChatID

	if strings.TrimSpace(tg.BotToken) == "" {
		out.Error = "токен бота не задан — заполните его в настройках уведомлений"
		return out
	}

	client, err := notify.NewTelegram(tg.Transport, tg.ProxyURL)
	if err != nil {
		out.Error = err.Error()
		return out
	}

	// Свой предел ожидания: страница не должна висеть, пока недоступен
	// api.telegram.org.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	me, err := client.GetMe(ctx, tg.BotToken)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Bot = "@" + me.Username
	out.Connected = true
	return out
}

// updateRequest — частичное обновление настроек.
//
// Указатели, а не значения: страница присылает только изменённые поля, и
// отсутствующее поле не должно сбрасываться в ноль.
type updateRequest struct {
	Enabled         *bool   `json:"enabled"`
	VoiceReply      *bool   `json:"voice_reply"`
	Voice           *string `json:"voice"`
	AllowedChats    *string `json:"allowed_chats"`
	MaxVoiceSeconds *int    `json:"max_voice_seconds"`
	HistoryLimit    *int    `json:"history_limit"`
	SystemPrompt    *string `json:"system_prompt"`
}

// Update сохраняет настройки бота.
func (h *TelegramBotHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req updateRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректный запрос"})
		return
	}

	cfg, err := h.store.GetTelegramBotSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.VoiceReply != nil {
		cfg.VoiceReply = *req.VoiceReply
	}
	if req.Voice != nil {
		cfg.Voice = strings.TrimSpace(*req.Voice)
	}
	if req.AllowedChats != nil {
		cfg.AllowedChats = normalizeChats(*req.AllowedChats)
	}
	if req.MaxVoiceSeconds != nil {
		cfg.MaxVoiceSeconds = *req.MaxVoiceSeconds
	}
	if req.HistoryLimit != nil {
		cfg.HistoryLimit = *req.HistoryLimit
	}
	if req.SystemPrompt != nil {
		cfg.SystemPrompt = strings.TrimSpace(*req.SystemPrompt)
	}

	cfg.Normalize()
	if err := h.store.UpdateTelegramBotSettings(r.Context(), *cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	saved, err := h.store.GetTelegramBotSettings(r.Context())
	if err != nil {
		saved = cfg
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": saved,
		"status":   h.status(r.Context()),
	})
}

// Test отправляет проверочное сообщение в чат.
//
// Проверка проходит тот же путь, что и настоящий ответ: если включён
// голосовой ответ — синтез и голосовое сообщение, иначе текст. Так
// оператор слышит именно то, что услышит в ответ на вопрос, а не
// абстрактное «уведомление отправлено».
func (h *TelegramBotHandler) Test(w http.ResponseWriter, r *http.Request) {
	settings, err := h.store.GetServerSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	tg := settings.Notifications.Telegram
	if strings.TrimSpace(tg.BotToken) == "" || strings.TrimSpace(tg.ChatID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "токен и чат задаются в настройках уведомлений — заполните их",
		})
		return
	}

	client, err := notify.NewTelegram(tg.Transport, tg.ProxyURL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	botCfg, err := h.store.GetTelegramBotSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	const text = "Проверка связи. Голосовое общение с системой работает."
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	if botCfg.VoiceReply && h.speaker != nil {
		audio, err := h.speaker.Speak(ctx, text, botCfg.Voice)
		if err == nil && len(audio) > 0 {
			if err := client.SendVoice(ctx, tg.BotToken, tg.ChatID, audio, text); err == nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"sent": "voice", "chat_id": tg.ChatID, "voice": botCfg.Voice,
				})
				return
			} else {
				log.Warn().Err(err).Msg("проверка бота: голосовое не отправилось")
			}
		}
	}

	if err := client.SendMessage(ctx, tg.BotToken, tg.ChatID, text); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	note := ""
	if botCfg.VoiceReply && h.speaker == nil {
		note = "синтез речи недоступен: ответы приходят текстом"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sent": "text", "chat_id": tg.ChatID, "note": note,
	})
}

// normalizeChats приводит список чатов к виду «-100…, 987…»: убирает
// пробелы и пустые элементы. Пустой chat_id в списке разрешённых означал
// бы доступ для всех.
func normalizeChats(raw string) string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, ", ")
}
