package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// FaceReembedRow — лицо, которое нужно пересчитать: событие и его снимок.
type FaceReembedRow struct {
	EventID      uuid.UUID
	SnapshotPath string
}

// KnownFaceReembedRow — эталон лица, который нужно пересчитать.
type KnownFaceReembedRow struct {
	ID        uuid.UUID
	PhotoPath string
}

// FaceReembedPending считает, сколько векторов посчитаны не той моделью,
// что указана, и сколько пересчитать не удалось.
//
// Сравнение с NULL через IS DISTINCT FROM, а не <>: у вектора, посчитанного
// до появления метки, модель неизвестна, и именно он пересчитывается первым.
//
// Пустая строка в model — «пробовали этой моделью, вектора не получилось»:
// снимок не дал лица (лицо мелкое, отвернулось, файл пропал). Без такой
// метки эти записи оставались бы в очереди навсегда, и счётчик остатка
// никогда не дошёл бы до нуля, а каждый повтор снова и снова прогонял бы
// те же безнадёжные снимки.
func (r *RecognitionRepo) FaceReembedPending(ctx context.Context, model string) (events int, known int, failed int, err error) {
	err = r.db.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM event_faces ef
			 JOIN detection_events e ON e.id = ef.event_id
			 WHERE ef.model IS DISTINCT FROM $1 AND ef.model IS DISTINCT FROM ''
			   AND COALESCE(e.snapshot_path, '') <> ''),
			(SELECT count(*) FROM known_faces
			 WHERE model IS DISTINCT FROM $1 AND model IS DISTINCT FROM ''
			   AND COALESCE(photo_path, '') <> ''),
			(SELECT count(*) FROM event_faces WHERE model = '')`,
		model).Scan(&events, &known, &failed)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("face reembed pending: %w", err)
	}
	return events, known, failed, nil
}

// MarkEventFaceReembedFailed помечает событие как «этой моделью не вышло».
//
// Вектор при этом не удаляется: если модель не менялась, старый вектор
// остаётся рабочим, и стирать его значило бы чинить несуществующую поломку.
// Метка говорит только о том, что пересчитать не удалось.
func (r *RecognitionRepo) MarkEventFaceReembedFailed(ctx context.Context, eventID uuid.UUID) error {
	_, err := r.db.Exec(ctx,
		`UPDATE event_faces SET model = '' WHERE event_id = $1`, eventID)
	if err != nil {
		return fmt.Errorf("mark event face reembed failed: %w", err)
	}
	return nil
}

// FaceEventsForReembed берёт очередную порцию событий для пересчёта.
//
// Порядок — от свежих к старым: если оператор запустил пересчёт и ушёл,
// полезнее иметь правильные векторы у вчерашних событий, чем у событий
// полугодовой давности.
func (r *RecognitionRepo) FaceEventsForReembed(ctx context.Context,
	model string, limit int) ([]FaceReembedRow, error) {
	rows, err := r.db.Query(ctx, `
		SELECT ef.event_id, e.snapshot_path
		FROM event_faces ef
		JOIN detection_events e ON e.id = ef.event_id
		WHERE ef.model IS DISTINCT FROM $1 AND ef.model IS DISTINCT FROM ''
		  AND COALESCE(e.snapshot_path, '') <> ''
		ORDER BY ef.timestamp DESC
		LIMIT $2`, model, limit)
	if err != nil {
		return nil, fmt.Errorf("face events for reembed: %w", err)
	}
	defer rows.Close()

	out := make([]FaceReembedRow, 0, limit)
	for rows.Next() {
		var row FaceReembedRow
		if err := rows.Scan(&row.EventID, &row.SnapshotPath); err != nil {
			return nil, fmt.Errorf("face events for reembed scan: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// KnownFacesForReembed берёт эталоны, посчитанные не той моделью.
func (r *RecognitionRepo) KnownFacesForReembed(ctx context.Context,
	model string, limit int) ([]KnownFaceReembedRow, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, photo_path
		FROM known_faces
		WHERE model IS DISTINCT FROM $1 AND model IS DISTINCT FROM ''
		  AND COALESCE(photo_path, '') <> ''
		ORDER BY updated_at DESC
		LIMIT $2`, model, limit)
	if err != nil {
		return nil, fmt.Errorf("known faces for reembed: %w", err)
	}
	defer rows.Close()

	out := make([]KnownFaceReembedRow, 0, limit)
	for rows.Next() {
		var row KnownFaceReembedRow
		if err := rows.Scan(&row.ID, &row.PhotoPath); err != nil {
			return nil, fmt.Errorf("known faces for reembed scan: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// SaveEventFaceEmbedding записывает пересчитанный вектор события.
func (r *RecognitionRepo) SaveEventFaceEmbedding(ctx context.Context,
	eventID uuid.UUID, embedding []float32, model string) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE event_faces SET embedding = $2, model = $3
		WHERE event_id = $1`, eventID, embedding, model)
	if err != nil {
		return fmt.Errorf("save event face embedding: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveKnownFaceEmbedding записывает пересчитанный вектор эталона.
func (r *RecognitionRepo) SaveKnownFaceEmbedding(ctx context.Context,
	id uuid.UUID, embedding []float32, model string) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE known_faces SET embedding = $2, model = $3, updated_at = now()
		WHERE id = $1`, id, embedding, model)
	if err != nil {
		return fmt.Errorf("save known face embedding: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
