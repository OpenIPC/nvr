package mqtt

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/live"
)

// consumeHub разбирает поток событий оператора.
func (b *Bridge) consumeHub(ctx context.Context, sub *live.Subscriber) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.Events():
			if !ok {
				return
			}
			b.handleLive(ev)
		}
	}
}

// handleLive переводит событие хаба в MQTT.
//
// Детекции и звук сюда не входят: они приходят из пайплайна с полными
// данными (снимок, номер, совпадение), а хаб несёт только то, что нужно
// клиентам для показа. Здесь остаются обновления уже известного события,
// СКУД и состояние каналов.
func (b *Bridge) handleLive(ev live.Event) {
	switch ev.Type {
	case "caption":
		b.applyCaption(ev)
	case "access":
		// СКУД содержит имена людей и номера карт: это отдельное решение
		// владельца, а не побочный эффект включения камерной шины.
		if b.opts.AccessEnabled {
			b.publishAccess(ev)
		}
	case "stream":
		b.handleStream(ev)
	}
}

// applyCaption дописывает описание события, пришедшее от зрячей модели.
func (b *Bridge) applyCaption(ev live.Event) {
	id, err := uuid.Parse(ev.EventID)
	if err != nil {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec := b.active[id]
	if rec == nil || rec.ended {
		// tracked_object_update не требует активного события: подпись
		// могла прийти после закрытия клипа или раньше регистрации.
		// Терять её незачем, а переоткрывать событие нельзя.
		b.publishTracked(map[string]any{
			"type": "description", "id": ev.EventID, "description": ev.Caption,
		})
		return
	}

	prev := rec.state
	next := prev
	// Карта копируется, а не меняется на месте: prev уже мог быть отдан
	// в JSON-кодировщик, и общая карта сделала бы before == after.
	attrs := make(map[string]any, len(prev.Attributes)+1)
	for k, v := range prev.Attributes {
		attrs[k] = v
	}
	attrs["description"] = ev.Caption
	next.Attributes = attrs
	rec.state = next

	// Публикация под замком: иначе end из пути клипа мог обогнать update.
	b.publishEvent("update", prev, next)
	b.publishTracked(map[string]any{
		"type": "description", "id": ev.EventID, "description": ev.Caption,
	})
}

// publishAccess отправляет событие СКУД. У Frigate такой темы нет, поэтому
// контракт наш: плоский объект с готовыми полями.
func (b *Bridge) publishAccess(ev live.Event) {
	payload, err := json.Marshal(map[string]any{
		"id":             ev.EventID,
		"door_id":        ev.DoorID,
		"controller_id":  ev.ControllerID,
		"person_name":    ev.PersonName,
		"card_number":    ev.CardNumber,
		"access_granted": ev.AccessGranted,
		"timestamp":      unixSeconds(ev.Time),
		"camera":         ev.CameraName,
		"snapshot_url":   ev.SnapshotURL,
	})
	if err != nil {
		return
	}
	b.pub.Publish(b.topics.Access(), payload, false)
}

// handleStream публикует состояние камеры при пропаже или возврате канала.
func (b *Bridge) handleStream(ev live.Event) {
	id, err := uuid.Parse(ev.CameraID)
	if err != nil {
		return
	}
	slug := b.slugFor(id, ev.CameraName)
	if ev.Online != nil && !*ev.Online {
		// Камера пропала: сразу говорим offline, не дожидаясь опроса базы,
		// иначе статус в HA остаётся online до следующей сверки.
		for _, role := range []string{"detect", "record", "audio"} {
			b.publishRetained(b.topics.Status(slug, role), []byte("offline"))
		}
		return
	}
	b.publishStatuses(context.Background())
}
