package telegrambot

import (
	"context"
	"errors"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Ответ для мобильного приложения.
//
// Пакет называется telegrambot исторически: сначала разговор был только в
// Telegram. Логика ответа от канала не зависит — решения «что было у
// калитки», подсчёт событий и поиск записи одинаковы и в мессенджере, и в
// приложении. Поэтому мобильный чат использует те же решения, а не их
// копию: иначе ответы в двух местах разошлись бы при первой же правке.

// ClientMedia — файл, который нужно показать в приложении.
type ClientMedia struct {
	// Kind — "video" или "photo".
	Kind string `json:"kind"`
	// Caption — подпись: камера, время и описание кадра.
	Caption string    `json:"caption"`
	Camera  string    `json:"camera"`
	When    time.Time `json:"when"`
	// RecordingID или EventID — по ним приложение качает файл отдельным
	// запросом. Байты в JSON не гоняем: клип бывает в десятки мегабайт.
	RecordingID string `json:"recording_id,omitempty"`
	EventID     string `json:"event_id,omitempty"`
}

// ClientAnswer — ответ на вопрос в мобильном чате.
type ClientAnswer struct {
	// Text — текст ответа. У ответа с файлом это подпись к нему.
	Text  string       `json:"text"`
	Media *ClientMedia `json:"media,omitempty"`
}

// AnswerForClient отвечает на вопрос без Telegram-обвязки.
//
// Порядок тот же, что в мессенджере: команды, подсчёт чисел, просьба про
// медиа, свободный вопрос модели. Меняется только доставка — здесь ответ
// возвращается, а не отправляется.
func (b *Bot) AnswerForClient(ctx context.Context, question string) ClientAnswer {
	botCfg := b.botSettings(ctx)

	if reply, ok := b.localReply(ctx, question); ok {
		return ClientAnswer{Text: plainText(reply)}
	}

	if reply, ok := b.countAnswer(ctx, question); ok {
		return ClientAnswer{Text: reply}
	}

	if result := b.resolveMedia(ctx, question); result.Handled {
		if result.Payload != nil {
			caption := plainText(result.Payload.Caption)
			return ClientAnswer{
				Text: caption,
				Media: &ClientMedia{
					Kind:        result.Payload.Kind,
					Caption:     caption,
					Camera:      result.Payload.CameraName,
					When:        result.Payload.When,
					RecordingID: uuidString(result.Payload.RecordingID),
					EventID:     uuidString(result.Payload.EventID),
				},
			}
		}
		return ClientAnswer{Text: plainText(result.Message)}
	}

	return ClientAnswer{Text: plainText(b.answer(ctx, question, botCfg))}
}

// TranscribeForClient распознаёт голосовой вопрос из приложения.
//
// Модель живёт в детекторе; здесь только запрос по NATS. Пустой текст без
// ошибки означает «речи не разобрал» — это не сбой, а тишина или шум.
func (b *Bot) TranscribeForClient(ctx context.Context, audio []byte) (string, error) {
	if b.asr == nil {
		return "", errors.New("распознавание речи недоступно")
	}
	return b.asr.Transcribe(ctx, audio)
}

// SpeakForClient озвучивает текст для приложения.
//
// Возвращает готовый OGG/Opus. Пусто и ошибка — синтез недоступен: клиент
// покажет текст, а не будет молчать.
func (b *Bot) SpeakForClient(ctx context.Context, text string) ([]byte, error) {
	if b.tts == nil {
		return nil, errors.New("синтез речи недоступен")
	}
	botCfg := b.botSettings(ctx)
	return b.tts.Speak(ctx, text, botCfg.Voice)
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// plainText убирает разметку Telegram: в приложении она показывается как
// текст, а подписи собираются с HTML-тегами и экранированием.
func plainText(s string) string {
	s = html.UnescapeString(s)
	s = tagPattern.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// uuidString превращает идентификатор в строку; нулевой — в пустую.
func uuidString(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}
