package main

import (
	"context"

	natspkg "github.com/nvr/backend/internal/nats"
)

// ttsAdapter приводит клиент синтеза речи к интерфейсу бота.
//
// Клиент отвечает структурой (звук, длительность, модель), а боту нужен
// только звук: длительность Telegram считает сам, модель — для журнала.
// Пакет бота при этом не знает про NATS и проверяется без брокера.
type ttsAdapter struct {
	client *natspkg.TTS
}

// Speak озвучивает текст и возвращает готовый OGG/Opus.
func (a ttsAdapter) Speak(ctx context.Context, text, voice string) ([]byte, error) {
	result, err := a.client.Speak(ctx, text, voice)
	if err != nil {
		return nil, err
	}
	return result.Audio, nil
}
