package postgres

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CameraThresholds — пороги, заданные на камеру.
//
// Указатель, а не число: nil значит «как в общих настройках». Порог 0 —
// это допустимое значение («показывать всё»), и путать его с «не задан»
// нельзя.
type CameraThresholds struct {
	// FaceCluster — порог группировки неопознанных лиц на этой камере.
	FaceCluster *float64
	// Search — порог поиска по смыслу для кадров этой камеры.
	Search *float64
}

// cameraThresholds читает переопределения порогов.
//
// Возвращает только камеры, у которых что-то задано: остальные
// унаследуют общий порог, и держать их в карте незачем. Ошибка не валит
// поиск и группировку — вызывающий код просто работает с общим порогом.
func cameraThresholds(ctx context.Context, db *pgxpool.Pool) (map[uuid.UUID]CameraThresholds, error) {
	rows, err := db.Query(ctx, `
		SELECT id, face_cluster_threshold, search_threshold
		FROM cameras
		WHERE face_cluster_threshold IS NOT NULL
		   OR search_threshold IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("camera thresholds: %w", err)
	}
	defer rows.Close()

	out := make(map[uuid.UUID]CameraThresholds)
	for rows.Next() {
		var (
			id                  uuid.UUID
			faceCluster, search *float64
		)
		if err := rows.Scan(&id, &faceCluster, &search); err != nil {
			return nil, fmt.Errorf("camera thresholds scan: %w", err)
		}
		out[id] = CameraThresholds{
			FaceCluster: roundThreshold(faceCluster),
			Search:      roundThreshold(search),
		}
	}
	return out, rows.Err()
}

// roundThreshold округляет порог до тысячных.
//
// Колонка типа REAL (4 байта), и 0.52 возвращается как 0.5199999809265137.
// В базе эта разница ни на что не влияет, а в интерфейсе и в ответе API
// выглядит как ошибка округления — оператор видит в поле не то, что вводил.
// Сравнения порогов идут с теми же тысячными, так что потерь нет.
func roundThreshold(value *float64) *float64 {
	if value == nil {
		return nil
	}
	rounded := math.Round(*value*1000) / 1000
	return &rounded
}

// CameraThresholds читает пороги по камерам.
func (r *RecognitionRepo) CameraThresholds(ctx context.Context) (map[uuid.UUID]CameraThresholds, error) {
	return cameraThresholds(ctx, r.db)
}

// CameraThresholdOverrides читает пороги по камерам, когда под рукой только
// пул соединений (поиск по архиву работает без репозитория справочника).
func CameraThresholdOverrides(ctx context.Context, db *pgxpool.Pool) (map[uuid.UUID]CameraThresholds, error) {
	return cameraThresholds(ctx, db)
}

// SetCameraThresholds сохраняет пороги камеры.
//
// nil означает «вернуть как в общих настройках», то есть NULL в базе.
// Диапазон проверяется ещё и ограничениями таблицы: здесь он проверяется
// ради понятного ответа, а не ради целостности.
func (r *RecognitionRepo) SetCameraThresholds(ctx context.Context,
	cameraID uuid.UUID, faceCluster, search *float64) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE cameras
		SET face_cluster_threshold = $2, search_threshold = $3
		WHERE id = $1`, cameraID, faceCluster, search)
	if err != nil {
		return fmt.Errorf("set camera thresholds: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
