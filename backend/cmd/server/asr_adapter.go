package main

import (
	"context"

	natspkg "github.com/nvr/backend/internal/nats"
)

// asrAdapter приводит клиент распознавания речи к интерфейсу бота.
//
// Клиент отвечает структурой (текст, язык, длительность, модель), а боту
// нужен только текст: остальное — для журнала, и оно читается в самом
// клиенте. Тонкая обёртка, а не расширение интерфейса бота структурой
// NATS: пакет бота не должен знать про NATS, иначе его нельзя проверить
// без брокера.
type asrAdapter struct {
	client *natspkg.ASR
}

// Transcribe возвращает распознанный текст.
func (a asrAdapter) Transcribe(ctx context.Context, audio []byte) (string, error) {
	result, err := a.client.Transcribe(ctx, audio)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}
