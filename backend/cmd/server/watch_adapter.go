package main

import (
	"context"

	"github.com/google/uuid"

	natspkg "github.com/nvr/backend/internal/nats"
	"github.com/nvr/backend/internal/notify"
	"github.com/nvr/backend/internal/watcher"
	"github.com/rs/zerolog/log"
)

// watchAdapter переводит событие из пакета NATS в признаки для наблюдений.
//
// Отдельный адаптер нужен, чтобы пакеты nats и watcher не знали друг о
// друге: подписчик описывает событие своими типами, сервис наблюдений —
// своими, а перевод живёт рядом с точкой сборки.
type watchAdapter struct {
	svc *watcher.Service
}

// Observe передаёт событие в сервис наблюдений.
func (a watchAdapter) Observe(ctx context.Context, ev natspkg.WatchEvent) {
	if a.svc == nil {
		return
	}

	triggers := make([]watcher.Trigger, 0, len(ev.Triggers))
	for _, tr := range ev.Triggers {
		triggers = append(triggers, watcher.Trigger{Type: tr.Type, Detail: tr.Detail})
	}

	a.svc.Observe(ctx, watcher.Features{
		EventID:        ev.EventID,
		CameraID:       ev.CameraID,
		CameraName:     ev.CameraName,
		ObjectClass:    ev.ObjectClass,
		Color:          ev.Color,
		Kind:           ev.Kind,
		TriggerType:    ev.TriggerType,
		TriggerDetail:  ev.TriggerDetail,
		MatchedName:    ev.MatchedName,
		MatchedID:      ev.MatchedID,
		MatchType:      ev.MatchType,
		PlateText:      ev.PlateText,
		Triggers:       triggers,
		Embedding:      ev.Embedding,
		EmbeddingModel: ev.EmbeddingModel,
		Time:           ev.Time,
		Snapshot:       ev.Snapshot,
	})
}

// watchDeliverer доставляет совпадение адресату задачи.
type watchDeliverer struct {
	notifier *notify.Service
}

// DeliverWatch отправляет адресное уведомление.
func (d watchDeliverer) DeliverWatch(ctx context.Context, hit watcher.Hit) {
	if d.notifier == nil {
		return
	}

	alert := notify.WatchAlert{
		Channel:      hit.Task.Channel,
		Target:       hit.Task.Target,
		Title:        hit.Task.Title,
		EventID:      hit.EventID,
		CameraID:     hit.CameraID,
		CameraName:   hit.CameraName,
		EventType:    hit.EventType,
		Detail:       hit.Detail,
		MatchedName:  hit.MatchedName,
		Time:         hit.Time,
		Snapshot:     hit.Snapshot,
		SendSnapshot: hit.SendSnapshot,
		Suppressed:   hit.SuppressedCount,
	}

	var err error
	if hit.Task.Channel == "push" {
		// В приложении адресат — пользователь, а не чат.
		userID, parseErr := uuid.Parse(hit.Task.Target)
		if parseErr != nil {
			err = parseErr
		} else {
			err = d.notifier.SendWatchPush(ctx, alert, userID)
		}
	} else {
		err = d.notifier.SendWatchAlert(ctx, alert)
	}

	// Снимок уже доставлен; если задача просит видео, ждём клип отдельным
	// сообщением. Ожидание не задерживает саму тревогу.
	if err == nil && hit.Task.SendClip && hit.Task.Channel != "push" {
		d.notifier.NotifyWatchClipWait(ctx, alert)
	}

	if err != nil {
		// Ошибка доставки не должна ломать поток событий: задача остаётся
		// активной, и следующее событие будет новой попыткой.
		log.Warn().Err(err).Str("task", hit.Task.ID.String()).
			Msg("watch: уведомление не доставлено")
	}
}
