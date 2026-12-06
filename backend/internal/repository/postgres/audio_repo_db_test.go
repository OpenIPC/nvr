package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nvr/backend/internal/domain"
)

// audioTestPool открывает отдельную БД для тестов репозитория.
//
// Помощник свой, а не общий testPool: в апстриме такого нет (он живёт только
// в ветке форка), а без него пакет не компилируется. Имя отдельное, чтобы
// после слияния форка с апстримом не оказалось двух определений testPool.
// Без TEST_DSN тест пропускается: писать в рабочую базу NVR он не должен.
func audioTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DSN")
	if dsn == "" {
		t.Skip("TEST_DSN is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Первый PATCH для камеры без строки настроек звука должен применять запрос.
//
// Раньше INSERT писал только camera_id, а ON CONFLICT не срабатывал на
// существующей строке, если она ещё не создана: OFF ставился, а поток
// микрофона не открывался. На живом стенде это выглядело так: начальник
// нажимал «говорить», камера не издавала ни звука, потому что кнопка
// включалась по состоянию записи в базе, а запись создавалась с
// speaker_enabled=false (кухня, 06.12.2026).
func TestFirstAudioUpdateAppliesTheRequestOnAFreshCamera(t *testing.T) {
	pool := audioTestPool(t)
	ctx := context.Background()
	repo := NewAudioRepo(pool)

	camID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO cameras (id, name, rtsp_url) VALUES ($1, $2, $3)`,
		camID, "test-"+camID.String()[:8], "rtsp://127.0.0.1/test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM cameras WHERE id = $1`, camID) })

	enabled := true
	got, err := repo.UpdateSettings(ctx, camID, domain.UpdateAudioSettingsRequest{
		SpeakerEnabled: &enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.SpeakerEnabled {
		t.Fatal("первый PATCH создал строку со speaker_enabled=false")
	}
}
