package mqtt

import (
	"context"
	"encoding/json"

	"github.com/rs/zerolog/log"
)

// publishStats публикует статистику сервера.
//
// Подмножество полей Frigate, а не полный набор: у нас нет их конвейера, и
// выдумывать нули для чужих метрик хуже, чем честно отдать то, что есть.
// Формат JSON совместим по ключам верхнего уровня, чтобы потребитель,
// читающий cpu_usages или service, не падал.
func (b *Bridge) publishStats(ctx context.Context) {
	if b.deps.Stats == nil {
		return
	}
	data := b.deps.Stats.Stats(ctx)
	if data == nil {
		return
	}
	payload, err := json.Marshal(data)
	if err != nil {
		log.Warn().Err(err).Msg("mqtt: статистика не собрана")
		return
	}
	b.pub.Publish(b.topics.Stats(), payload, true)
}
