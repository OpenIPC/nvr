package nats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/nats-io/nats.go"
)

// ASRSubject — тема запроса «звук → текст».
//
// Модель распознавания речи живёт в контейнере детектора: там torch,
// видеокарта и кэш моделей. Бэкенду нужен только текст вопроса, поэтому
// здесь тонкий клиент, как и для векторов лиц.
const ASRSubject = "ai.asr.transcribe"

// ErrASRUnavailable — модель не загружена или детектор не отвечает.
var ErrASRUnavailable = errors.New("распознавание речи недоступно")

// ASR — распознаватель речи через детектор.
type ASR struct {
	nc *nats.Conn
}

// NewASR подключается к NATS для запросов распознавания речи.
func NewASR(natsURL string) (*ASR, error) {
	nc, err := nats.Connect(natsURL, nats.Name("nvr-backend-asr"))
	if err != nil {
		return nil, err
	}
	return &ASR{nc: nc}, nil
}

// Close закрывает соединение.
func (a *ASR) Close() {
	if a != nil && a.nc != nil {
		a.nc.Close()
	}
}

type asrRequest struct {
	// Audio — исходный файл (OGG/Opus из Telegram) в base64: бинарные
	// данные в JSON проще отлаживать, а голосовое небольшое.
	Audio string `json:"audio"`
	// Language — язык распознавания. Пусто — берётся умолчание детектора.
	Language string `json:"language,omitempty"`
}

type asrReply struct {
	Text     string  `json:"text"`
	Language string  `json:"language"`
	Duration float64 `json:"duration"`
	Model    string  `json:"model"`
	Error    string  `json:"error"`
}

// Result — итог распознавания.
type Result struct {
	Text     string
	Language string
	Duration float64
	Model    string
}

// Transcribe распознаёт речь в записанном звуке.
//
// Пустой текст без ошибки означает «речи не разобрал»: это не сбой, а
// тишина, шум или слишком короткая фраза.
func (a *ASR) Transcribe(ctx context.Context, audio []byte) (Result, error) {
	if a == nil || a.nc == nil {
		return Result{}, ErrASRUnavailable
	}
	if len(audio) == 0 {
		return Result{}, nil
	}

	payload, err := json.Marshal(asrRequest{
		Audio: base64.StdEncoding.EncodeToString(audio),
	})
	if err != nil {
		return Result{}, err
	}

	// Свой предел ожидания. Декодирование и прогон модели занимают секунды,
	// но зависший детектор не должен держать ответ человеку минутами:
	// в чате это выглядит как «бот сломался». Значение с запасом на
	// процессор и модель medium.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
	}

	msg, err := a.nc.RequestWithContext(ctx, ASRSubject, payload)
	if err != nil {
		return Result{}, ErrASRUnavailable
	}

	var reply asrReply
	if err := json.Unmarshal(msg.Data, &reply); err != nil {
		return Result{}, ErrASRUnavailable
	}
	if reply.Error != "" {
		return Result{}, errors.New(reply.Error)
	}
	return Result{
		Text:     reply.Text,
		Language: reply.Language,
		Duration: reply.Duration,
		Model:    reply.Model,
	}, nil
}
