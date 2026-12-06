package nats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/nats-io/nats.go"
)

// TTSSubject — тема запроса «текст → голос».
//
// Синтез живёт в детекторе: там torch, видеокарта и кэш моделей, а голоса
// Silero работают офлайн — установка в закрытой сети не зависит от
// внешнего сервиса озвучки.
const TTSSubject = "ai.tts.speak"

// ErrTTSUnavailable — синтез не загружен или детектор не отвечает.
var ErrTTSUnavailable = errors.New("синтез речи недоступен")

// TTS — синтезатор речи через детектор.
type TTS struct {
	nc *nats.Conn
}

// NewTTS подключается к NATS для запросов озвучки.
func NewTTS(natsURL string) (*TTS, error) {
	nc, err := nats.Connect(natsURL, nats.Name("nvr-backend-tts"))
	if err != nil {
		return nil, err
	}
	return &TTS{nc: nc}, nil
}

// Close закрывает соединение.
func (t *TTS) Close() {
	if t != nil && t.nc != nil {
		t.nc.Close()
	}
}

type ttsRequest struct {
	Text string `json:"text"`
	// Voice — голос Silero (aidar, baya, kseniya, xenia, eugene). Пусто —
	// голос по умолчанию из настроек детектора.
	Voice string `json:"voice,omitempty"`
}

type ttsReply struct {
	Audio    string  `json:"audio"`
	Format   string  `json:"format"`
	Duration float64 `json:"duration"`
	Model    string  `json:"model"`
	Error    string  `json:"error"`
}

// SpeakResult — итог синтеза.
type SpeakResult struct {
	// Audio — готовый файл OGG/Opus.
	Audio    []byte
	Duration float64
	Model    string
}

// Speak озвучивает текст.
func (t *TTS) Speak(ctx context.Context, text, voice string) (SpeakResult, error) {
	if t == nil || t.nc == nil {
		return SpeakResult{}, ErrTTSUnavailable
	}

	payload, err := json.Marshal(ttsRequest{Text: text, Voice: voice})
	if err != nil {
		return SpeakResult{}, err
	}

	// Голос не должен задерживать ответ надолго: синтез занимает доли
	// секунды на видеокарте и секунды на процессоре, но зависший детектор
	// не имеет права держать человека без ответа.
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	msg, err := t.nc.RequestWithContext(ctx, TTSSubject, payload)
	if err != nil {
		return SpeakResult{}, ErrTTSUnavailable
	}

	var reply ttsReply
	if err := json.Unmarshal(msg.Data, &reply); err != nil {
		return SpeakResult{}, ErrTTSUnavailable
	}
	if reply.Error != "" {
		return SpeakResult{}, errors.New(reply.Error)
	}

	audio, err := base64.StdEncoding.DecodeString(reply.Audio)
	if err != nil || len(audio) == 0 {
		return SpeakResult{}, errors.New("детектор вернул пустой звук")
	}
	return SpeakResult{Audio: audio, Duration: reply.Duration, Model: reply.Model}, nil
}
