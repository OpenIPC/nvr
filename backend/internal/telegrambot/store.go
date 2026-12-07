package telegrambot

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore читает сведения для сводки из PostgreSQL.
//
// Запросы узкие и с ограничением по времени: бот отвечает человеку, который
// ждёт ответа в чате, и тяжёлая аналитика здесь неуместна. Подробную
// статистику показывает страница «Статистика» — там свои запросы.
type PGStore struct {
	db *pgxpool.Pool
}

// NewPGStore собирает хранилище.
func NewPGStore(db *pgxpool.Pool) *PGStore {
	return &PGStore{db: db}
}

// KnownFaces возвращает справочник лиц для разрешения имён в задачах.
//
// Берём только включённые записи: выключенное лицо в распознавании не
// участвует, и подписка на него никогда бы не сработала.
func (s *PGStore) KnownFaces(ctx context.Context) ([]FaceRef, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("база недоступна")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx,
		`SELECT id, name FROM known_faces WHERE enabled ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FaceRef
	for rows.Next() {
		var f FaceRef
		if err := rows.Scan(&f.ID, &f.Name); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Cameras возвращает камеры в порядке имени.
func (s *PGStore) Cameras(ctx context.Context) ([]Camera, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("база недоступна")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx,
		`SELECT id, name, COALESCE(status, ''), enabled, COALESCE(ip, '')
		   FROM cameras ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cameras []Camera
	for rows.Next() {
		var c Camera
		if err := rows.Scan(&c.ID, &c.Name, &c.Status, &c.Enabled, &c.IP); err != nil {
			return nil, err
		}
		cameras = append(cameras, c)
	}
	return cameras, rows.Err()
}

// Summary считает события за период и запоминает последнее по каждой камере.
func (s *PGStore) Summary(ctx context.Context, since time.Time) (Summary, error) {
	out := Summary{Since: since, LastSeen: map[string]time.Time{}}
	if s == nil || s.db == nil {
		return out, fmt.Errorf("база недоступна")
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx,
		`SELECT object_class, COUNT(*)
		   FROM detection_events
		  WHERE timestamp >= $1
		  GROUP BY object_class
		  ORDER BY COUNT(*) DESC`, since)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	for rows.Next() {
		var c ClassCount
		if err := rows.Scan(&c.Class, &c.Count); err != nil {
			return out, err
		}
		out.Total += c.Count
		out.ByClass = append(out.ByClass, c)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	// Последнее событие по камере: по нему видно, какие камеры «молчат»,
	// хотя формально на связи.
	lastRows, err := s.db.Query(ctx,
		`SELECT COALESCE(c.name, 'камера без имени'), MAX(e.timestamp)
		   FROM detection_events e
		   LEFT JOIN cameras c ON c.id = e.camera_id
		  WHERE e.timestamp >= $1
		  GROUP BY c.name`, since)
	if err != nil {
		return out, err
	}
	defer lastRows.Close()

	for lastRows.Next() {
		var name string
		var when time.Time
		if err := lastRows.Scan(&name, &when); err != nil {
			return out, err
		}
		out.LastSeen[name] = when
	}
	return out, lastRows.Err()
}

// RecentEvents отдаёт последние события с подписями и триггерами.
func (s *PGStore) RecentEvents(ctx context.Context, since time.Time, limit int) ([]Event, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("база недоступна")
	}
	if limit <= 0 {
		limit = 10
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx,
		`SELECT e.timestamp,
		        COALESCE(c.name, 'камера без имени'),
		        e.object_class,
		        e.confidence,
		        COALESCE(e.caption, ''),
		        COALESCE(e.matched_name, ''),
		        COALESCE(e.triggers, '[]'::jsonb)
		   FROM detection_events e
		   LEFT JOIN cameras c ON c.id = e.camera_id
		  WHERE e.timestamp >= $1
		  ORDER BY e.timestamp DESC
		  LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var e Event
		var triggers []struct {
			Type   string `json:"type"`
			Detail string `json:"detail"`
		}
		if err := rows.Scan(&e.Time, &e.Camera, &e.Class, &e.Conf, &e.Caption, &e.Matched, &triggers); err != nil {
			return nil, err
		}
		for _, t := range triggers {
			switch {
			case t.Type != "" && t.Detail != "":
				e.Triggers = append(e.Triggers, t.Type+": "+t.Detail)
			case t.Type != "":
				e.Triggers = append(e.Triggers, t.Type)
			case t.Detail != "":
				e.Triggers = append(e.Triggers, t.Detail)
			}
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
