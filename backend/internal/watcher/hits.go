package watcher

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// HitRecord — запись журнала срабатываний задачи.
//
// Отличается от Hit тем, что это уже сохранённая история, а не готовое к
// отправке уведомление: здесь нет снимка и текста сообщения, зато есть
// идентификаторы, по которым можно открыть событие.
type HitRecord struct {
	ID     uuid.UUID `json:"id"`
	TaskID uuid.UUID `json:"task_id"`
	// EventID может быть пустым: событие могли удалить раньше записи
	// истории, а иногда срабатывание приходит без события (например, СКУД).
	EventID         *uuid.UUID `json:"event_id,omitempty"`
	CameraID        *uuid.UUID `json:"camera_id,omitempty"`
	CameraName      string     `json:"camera_name"`
	EventType       string     `json:"event_type"`
	Detail          string     `json:"detail"`
	MatchedName     string     `json:"matched_name"`
	ObjectClass     string     `json:"object_class"`
	SuppressedCount int        `json:"suppressed_count"`
	OccurredAt      time.Time  `json:"occurred_at"`
}

// recordHit сохраняет срабатывание в журнал.
//
// Ошибку только пишем в журнал сервера: история — вспомогательная вещь, и
// срывать из-за неё доставку уведомления нельзя. Человек ждёт сообщения о
// событии, а не строки в списке.
func (s *Service) recordHit(ctx context.Context, hit Hit) {
	if s.db == nil {
		return
	}

	var eventID, cameraID *uuid.UUID
	if hit.EventID != uuid.Nil {
		id := hit.EventID
		eventID = &id
	}
	if hit.CameraID != uuid.Nil {
		id := hit.CameraID
		cameraID = &id
	}

	// Время события может прийти нулевым (источник его не заполнил).
	// Записывать в журнал 0001 год нельзя: список истории сортируется по
	// времени, и такая запись оказалась бы в самом конце навсегда.
	occurredAt := hit.Time
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO watch_task_hits
			(task_id, event_id, camera_id, camera_name, event_type,
			 detail, matched_name, object_class, suppressed_count, occurred_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		hit.Task.ID, eventID, cameraID, hit.CameraName, hit.EventType,
		hit.Detail, hit.MatchedName, hit.ObjectClass, hit.SuppressedCount, occurredAt)
	if err != nil {
		log.Warn().Err(err).Str("task", hit.Task.ID.String()).
			Msg("watch: не удалось записать срабатывание в историю")
	}
}

// Hits возвращает последние срабатывания задачи.
//
// before — курсор для «показать более ранние»: список листается по времени,
// а не по смещению, иначе при новых срабатываниях страницы съезжают и
// человек видит повторы.
func (s *Service) Hits(ctx context.Context, taskID uuid.UUID, limit int, before *time.Time) ([]HitRecord, error) {
	if s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	query := `
		SELECT id, task_id, event_id, camera_id, camera_name, event_type,
		       detail, matched_name, object_class, suppressed_count, occurred_at
		FROM watch_task_hits
		WHERE task_id = $1`
	args := []any{taskID}
	if before != nil {
		query += ` AND occurred_at < $2`
		args = append(args, *before)
	}
	query += ` ORDER BY occurred_at DESC LIMIT ` + itoa(limit)

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HitRecord, 0, limit)
	for rows.Next() {
		var item HitRecord
		if err := rows.Scan(
			&item.ID, &item.TaskID, &item.EventID, &item.CameraID, &item.CameraName,
			&item.EventType, &item.Detail, &item.MatchedName, &item.ObjectClass,
			&item.SuppressedCount, &item.OccurredAt,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// itoa переводит небольшое положительное число в строку.
//
// Плейсхолдер для LIMIT не работает в pgx как параметр запроса (это часть
// синтаксиса, а не значение), поэтому число подставляется в текст. Входное
// значение уже ограничено диапазоном выше, так что подстановка безопасна.
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	buf := make([]byte, 0, 4)
	for v > 0 {
		buf = append([]byte{byte('0' + v%10)}, buf...)
		v /= 10
	}
	return string(buf)
}
