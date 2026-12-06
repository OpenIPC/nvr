package handlers

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

// DetectionStatsHandler отдаёт статистику детекции за сутки: по часам и по
// типам срабатываний, нагрузку по камерам и последние решения детектора.
//
// Зачем отдельно от /stats: там состояние железа (процессор, память, диски),
// которое оператор смотрит, когда «что-то не работает». Здесь — что делала
// система: сколько срабатываний, каких именно, на каких камерах и почему.
// Смешивать эти два взгляда в одной странице значит заставить оператора
// искать нужную цифру среди чужих.
type DetectionStatsHandler struct {
	db *pgxpool.Pool
	// guard ограничивает статистику разрешёнными камерами: иначе оператор
	// видел бы нагрузку по камерам, которых ему видеть нельзя.
	guard *AccessGuard
}

// WithGuard подключает проверку доступа к камерам.
func (h *DetectionStatsHandler) WithGuard(guard *AccessGuard) *DetectionStatsHandler {
	h.guard = guard
	return h
}

func NewDetectionStatsHandler(db *pgxpool.Pool) *DetectionStatsHandler {
	return &DetectionStatsHandler{db: db}
}

// kinds — типы срабатываний, по которым считается статистика. Порядок задаёт
// порядок на графике и в легенде: сначала то, что оператор ищет чаще всего.
var detectionStatKinds = []string{"object", "line", "face", "plate"}

// HourlyBucket — один час суток: сколько срабатываний каждого типа.
type HourlyBucket struct {
	Hour   int            `json:"hour"`
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

// CameraLoad — нагрузка одной камеры за выбранный период.
type CameraLoad struct {
	CameraID   string `json:"camera_id"`
	CameraName string `json:"camera_name"`
	// Status — online/offline из справочника камер: по нему видно, откуда
	// ноль событий — камера молчит или просто ничего не происходило.
	Status  string         `json:"status"`
	Enabled bool           `json:"enabled"`
	Counts  map[string]int `json:"counts"`
	Total   int            `json:"total"`
	// Recognized — сколько событий несли распознанное лицо или номер.
	Recognized int `json:"recognized"`
	// AvgConfidence — средняя уверенность детекции: падение говорит о
	// качестве кадра или настройках порогов, а не о «тишине» на объекте.
	AvgConfidence float64 `json:"avg_confidence"`
	// LastEvent — когда на этой камере последний раз что-то произошло.
	LastEvent *time.Time `json:"last_event,omitempty"`
	// EventsPerHour — средняя нагрузка, чтобы камеры сравнивались между
	// собой независимо от того, сколько часов они проработали.
	EventsPerHour float64 `json:"events_per_hour"`
}

// DetectionStats — ответ страницы статистики.
type DetectionStats struct {
	Date    string         `json:"date"`
	Hours   []HourlyBucket `json:"hours"`
	ByKind  map[string]int `json:"by_kind"`
	Total   int            `json:"total"`
	Cameras []CameraLoad   `json:"cameras"`
	// Now — срез «что происходит прямо сейчас», не привязанный к выбранному
	// дню: за последнюю минуту и час. Оператор открывает страницу, чтобы
	// понять, живёт ли система, а не только что было вчера.
	Now NowStats `json:"now"`
}

// NowStats — текущая активность системы.
type NowStats struct {
	LastMinute int `json:"last_minute"`
	LastHour   int `json:"last_hour"`
	// SeenCameras — сколько камер давали события за последний час.
	SeenCameras int `json:"seen_cameras"`
	// TotalCameras — сколько камер включено в детекцию вообще.
	TotalCameras int `json:"total_cameras"`
}

// Get отдаёт статистику за сутки.
//
// Параметры запроса:
//
//	date — день YYYY-MM-DD (по умолчанию сегодня по времени сервера)
func (h *DetectionStatsHandler) Get(w http.ResponseWriter, r *http.Request) {
	zone := localZone()
	day := time.Now().In(zone).Truncate(24 * time.Hour)
	if raw := strings.TrimSpace(r.URL.Query().Get("date")); raw != "" {
		parsed, err := time.ParseInLocation("2006-01-02", raw, zone)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "date — это дата в формате YYYY-MM-DD"})
			return
		}
		day = parsed
	}
	dayEnd := day.Add(24 * time.Hour)

	var allowed []uuid.UUID
	if h.guard != nil {
		allowed = allowedCameraFilter(r, h.guard)
	}

	hours, byKind, err := h.hourly(r, day, dayEnd, allowed)
	if err != nil {
		log.Error().Err(err).Msg("не удалось посчитать статистику по часам")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	cameras, err := h.cameraLoads(r, day, dayEnd, allowed)
	if err != nil {
		log.Error().Err(err).Msg("не удалось посчитать нагрузку по камерам")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	now, err := h.now(r, allowed)
	if err != nil {
		// Ошибка «сейчас» не должна ронять страницу: суточная статистика
		// уже посчитана и полезна сама по себе.
		log.Warn().Err(err).Msg("не удалось посчитать текущую активность")
	}

	total := 0
	for _, v := range byKind {
		total += v
	}

	writeJSON(w, http.StatusOK, DetectionStats{
		Date:    day.Format("2006-01-02"),
		Hours:   hours,
		ByKind:  byKind,
		Total:   total,
		Cameras: cameras,
		Now:     now,
	})
}

// hourly считает срабатывания по часам и типам.
//
// Тип определяется тем же выражением, что и на шкале архива: номер и лицо —
// по классу события, пересечение линии — по признаку в метаданных. Так
// статистика и архив говорят на одном языке.
func (h *DetectionStatsHandler) hourly(r *http.Request, from, to time.Time,
	allowed []uuid.UUID) ([]HourlyBucket, map[string]int, error) {

	kindExpr := detectionKindExpr("e.")
	query := `
		SELECT date_part('hour', e.timestamp AT TIME ZONE $3)::int AS hour,
		       ` + kindExpr + ` AS kind,
		       count(*)
		FROM detection_events e
		WHERE e.timestamp >= $1 AND e.timestamp < $2`
	args := []any{from.UTC(), to.UTC(), localZoneName()}
	if allowed != nil {
		query += ` AND e.camera_id = ANY($4::uuid[])`
		args = append(args, allowed)
	}
	query += ` GROUP BY 1, 2`

	rows, err := h.db.Query(r.Context(), query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	buckets := make([]HourlyBucket, 24)
	byKind := make(map[string]int, len(detectionStatKinds))
	for i := range buckets {
		buckets[i] = HourlyBucket{Hour: i, Counts: map[string]int{}}
	}
	for _, kind := range detectionStatKinds {
		byKind[kind] = 0
	}

	for rows.Next() {
		var hour, count int
		var kind string
		if err := rows.Scan(&hour, &kind, &count); err != nil {
			return nil, nil, err
		}
		if hour < 0 || hour > 23 {
			continue
		}
		if _, known := byKind[kind]; !known {
			// Незнакомый тип (например, audio) не теряем: он попадает в
			// счётчик как есть, иначе сумма часов не сойдётся с итогом.
			byKind[kind] = 0
		}
		byKind[kind] += count
		buckets[hour].Counts[kind] += count
		buckets[hour].Total += count
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return buckets, byKind, nil
}

// cameraLoads считает нагрузку по камерам за период.
func (h *DetectionStatsHandler) cameraLoads(r *http.Request, from, to time.Time,
	allowed []uuid.UUID) ([]CameraLoad, error) {

	kindExpr := detectionKindExpr("e.")
	query := `
		SELECT e.camera_id::text,
		       COALESCE(c.name, ''),
		       COALESCE(c.status, ''),
		       COALESCE(c.enabled, false),
		       ` + kindExpr + ` AS kind,
		       count(*),
		       count(*) FILTER (WHERE COALESCE(e.matched_name, '') <> '') AS recognized,
		       COALESCE(avg(e.confidence), 0)::float8 AS avg_conf,
		       max(e.timestamp) AS last_event
		FROM detection_events e
		LEFT JOIN cameras c ON c.id = e.camera_id
		WHERE e.timestamp >= $1 AND e.timestamp < $2`
	args := []any{from.UTC(), to.UTC()}
	if allowed != nil {
		query += ` AND e.camera_id = ANY($3::uuid[])`
		args = append(args, allowed)
	}
	query += ` GROUP BY 1, 2, 3, 4, 5`

	rows, err := h.db.Query(r.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byCamera := make(map[string]*CameraLoad)
	order := make([]string, 0)
	hours := to.Sub(from).Hours()
	if hours <= 0 {
		hours = 24
	}

	for rows.Next() {
		var (
			cameraID, name, status, kind string
			enabled                      bool
			count, recognized            int
			avgConf                      float64
			lastEvent                    time.Time
		)
		if err := rows.Scan(&cameraID, &name, &status, &enabled, &kind,
			&count, &recognized, &avgConf, &lastEvent); err != nil {
			return nil, err
		}
		item, ok := byCamera[cameraID]
		if !ok {
			item = &CameraLoad{
				CameraID:   cameraID,
				CameraName: name,
				Status:     status,
				Enabled:    enabled,
				Counts:     map[string]int{},
			}
			byCamera[cameraID] = item
			order = append(order, cameraID)
		}
		item.Counts[kind] += count
		item.Total += count
		item.Recognized += recognized
		// Средняя уверенность: считаем взвешенно по числу событий типа,
		// иначе камера с одним событием перебивала бы камеру с сотней.
		item.AvgConfidence += avgConf * float64(count)
		if item.LastEvent == nil || lastEvent.After(*item.LastEvent) {
			t := lastEvent
			item.LastEvent = &t
		}
	}

	out := make([]CameraLoad, 0, len(order))
	for _, id := range order {
		item := byCamera[id]
		if item.Total > 0 {
			item.AvgConfidence /= float64(item.Total)
		}
		item.EventsPerHour = float64(item.Total) / hours
		out = append(out, *item)
	}
	// Сначала самые нагруженные: по ним оператор и смотрит, не сломалась ли
	// камера после настройки.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].CameraName < out[j].CameraName
	})
	return out, nil
}

// now считает активность за последнюю минуту и час.
func (h *DetectionStatsHandler) now(r *http.Request, allowed []uuid.UUID) (NowStats, error) {
	query := `
		SELECT
			count(*) FILTER (WHERE timestamp >= now() - interval '1 minute'),
			count(*) FILTER (WHERE timestamp >= now() - interval '1 hour'),
			count(DISTINCT camera_id) FILTER (WHERE timestamp >= now() - interval '1 hour')
		FROM detection_events
		WHERE timestamp >= now() - interval '1 hour'`
	args := []any{}
	if allowed != nil {
		query += ` AND camera_id = ANY($1::uuid[])`
		args = append(args, allowed)
	}

	var out NowStats
	if err := h.db.QueryRow(r.Context(), query, args...).Scan(
		&out.LastMinute, &out.LastHour, &out.SeenCameras); err != nil {
		return NowStats{}, err
	}

	totalQuery := `SELECT count(*) FROM cameras WHERE enabled`
	if allowed != nil {
		totalQuery += ` AND id = ANY($1::uuid[])`
	}
	if err := h.db.QueryRow(r.Context(), totalQuery, args...).Scan(&out.TotalCameras); err != nil {
		return out, err
	}
	return out, nil
}

// LogEntry — одно решение детектора, глазами оператора.
type LogEntry struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	CameraID    string    `json:"camera_id"`
	CameraName  string    `json:"camera_name"`
	ObjectClass string    `json:"object_class"`
	Kind        string    `json:"kind"`
	Confidence  float64   `json:"confidence"`
	// Triggers — все причины срабатывания: номер, лицо, линия, класс.
	Triggers []TriggerJSON `json:"triggers,omitempty"`
	// Metadata — признаки объекта (цвет, площадь, пересечение): по ним
	// видно, почему событие прошло фильтры.
	Metadata map[string]any `json:"metadata,omitempty"`
	Caption  string         `json:"caption,omitempty"`
	// Match — что дало сравнение со справочником.
	MatchType   string `json:"match_type"`
	MatchedName string `json:"matched_name,omitempty"`
	HasSnapshot bool   `json:"has_snapshot"`
}

// TriggerJSON — срабатывание в ответе API.
type TriggerJSON struct {
	Type   string `json:"type"`
	Detail string `json:"detail,omitempty"`
}

// Log отдаёт последние события с расшифровкой — «что, как и почему».
//
// Отличие от /events: там список для работы с архивом (пагинация, поиск),
// здесь — живая лента последних решений с причиной и признаками. Оператор
// открывает её, чтобы понять, что система делает прямо сейчас.
func (h *DetectionStatsHandler) Log(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var allowed []uuid.UUID
	if h.guard != nil {
		allowed = allowedCameraFilter(r, h.guard)
	}

	kindExpr := detectionKindExpr("e.")
	query := `
		SELECT e.id::text, e.timestamp, e.camera_id::text,
		       COALESCE(c.name, ''), e.object_class, ` + kindExpr + ` AS kind,
		       e.confidence, COALESCE(e.triggers, '[]'), COALESCE(e.metadata, '{}'),
		       COALESCE(ec.text, ''), COALESCE(e.match_type, 'unknown'),
		       COALESCE(e.matched_name, ''),
		       COALESCE(e.snapshot_path, '') <> ''
		FROM detection_events e
		LEFT JOIN cameras c ON c.id = e.camera_id
		LEFT JOIN event_captions ec ON ec.event_id = e.id
		WHERE TRUE`
	args := []any{}
	if allowed != nil {
		query += ` AND e.camera_id = ANY($1::uuid[])`
		args = append(args, allowed)
	}
	query += ` ORDER BY e.timestamp DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit)

	rows, err := h.db.Query(r.Context(), query, args...)
	if err != nil {
		log.Error().Err(err).Msg("не удалось прочитать журнал детекции")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	entries := make([]LogEntry, 0, limit)
	for rows.Next() {
		var (
			entry       LogEntry
			triggersRaw []byte
			metadataRaw []byte
		)
		if err := rows.Scan(&entry.ID, &entry.Timestamp, &entry.CameraID,
			&entry.CameraName, &entry.ObjectClass, &entry.Kind, &entry.Confidence,
			&triggersRaw, &metadataRaw, &entry.Caption, &entry.MatchType,
			&entry.MatchedName, &entry.HasSnapshot); err != nil {
			log.Warn().Err(err).Msg("не удалось прочитать событие журнала детекции")
			continue
		}
		if len(triggersRaw) > 0 {
			json.Unmarshal(triggersRaw, &entry.Triggers)
		}
		if len(metadataRaw) > 0 {
			json.Unmarshal(metadataRaw, &entry.Metadata)
		}
		entries = append(entries, entry)
	}

	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
