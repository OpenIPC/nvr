package watcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nvr/backend/internal/vector"
	"github.com/rs/zerolog/log"
)

// ErrEmptyTask — задача без критериев.
//
// Такая подписка срабатывала бы на каждое событие парка, то есть
// превратилась бы в поток мусора. Лучше отказать на создании, чем
// объяснять оператору, почему телефон разрывается.
var ErrEmptyTask = errors.New("задача без критериев: укажите камеру, номер, человека или объект")

// TextEmbedder считает вектор текста запроса для смысловых задач.
//
// Интерфейс, а не клиент NATS: сервис не должен зависеть от транспорта,
// а в тестах достаточно заглушки.
type TextEmbedder interface {
	EmbedText(ctx context.Context, text string) ([]float32, string, float64, float64, error)
}

// cachedVector — вектор текста задачи, посчитанный один раз.
type cachedVector struct {
	vector []float32
	model  string
	at     time.Time
}

// Service хранит задачи наблюдения и сопоставляет их с событиями.
//
// Активные задачи держим в памяти и перечитываем раз в несколько секунд:
// событий бывает несколько в минуту, и обращаться к базе на каждое — лишняя
// работа. Ту же схему использует кэш сохранённых поисков.
type Service struct {
	db *pgxpool.Pool

	mu          sync.RWMutex
	cache       []Task
	loadedAt    time.Time
	reloadEvery time.Duration

	// embedder и queryVectors — смысловые задачи. Без модели задачи по
	// точным признакам работают как обычно, а смысловые просто не
	// срабатывают: присылать всё подряд было бы хуже, чем ничего.
	embedder     TextEmbedder
	queryVectors map[uuid.UUID]cachedVector

	// deliverer отправляет совпадения адресату. nil допустим: сервис
	// работает в режиме только-сопоставления (например, в тестах).
	deliverer Deliverer

	// speaker озвучивает фразу на динамике камеры, если задача это просит.
	// nil — озвучки нет, задачи без SpeakText работают как раньше.
	speaker Speaker

	// cooldowns — время последней доставки по ключу «задача|личность|камера».
	cooldownsMu sync.Mutex
	cooldowns   map[string]time.Time
	// suppressed — сколько совпадений подавлено окном повторов по задаче.
	// Считаем по задаче, а не по ключу: в сводке «ещё N событий» речь о
	// подписке целиком, а не об одной машине.
	suppressed map[uuid.UUID]int
}

// NewService создаёт сервис с пустым кэшем.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{
		db:           db,
		reloadEvery:  15 * time.Second,
		queryVectors: make(map[uuid.UUID]cachedVector),
		cooldowns:    make(map[string]time.Time),
		suppressed:   make(map[uuid.UUID]int),
	}
}

// WithDeliverer подключает доставку уведомлений.
func (s *Service) WithDeliverer(d Deliverer) *Service {
	s.deliverer = d
	return s
}

// Speaker произносит фразу на динамике камеры.
//
// Функция, а не сервис: наблюдениям не нужно знать про синтез и
// обратный канал, а в тестах достаточно записать вызов.
type Speaker func(ctx context.Context, cameraID uuid.UUID, text, voice string)

// WithSpeaker подключает озвучку фраз при срабатывании задачи.
//
// Без него поле SpeakText всё равно сохраняется: установка без динамиков
// продолжает работать, а задача не обрастает ошибками.
func (s *Service) WithSpeaker(fn Speaker) *Service {
	s.speaker = fn
	return s
}

// WithEmbedder подключает модель «текст → вектор» для смысловых задач.
func (s *Service) WithEmbedder(e TextEmbedder) *Service {
	s.embedder = e
	return s
}

// List возвращает все задачи, включая выключенные: по ним строится
// страница управления, и человек должен видеть, что он когда-то завёл.
func (s *Service) List(ctx context.Context) ([]Task, error) {
	rows, err := s.db.Query(ctx, selectTasks+` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Task, 0, 8)
	for rows.Next() {
		item, scanErr := scanTask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListForTarget возвращает задачи конкретного адресата.
//
// Нужен боту и приложению: человек должен видеть СВОИ задачи, а не весь
// список объекта. Фильтр идёт в запросе, а не в памяти: задач со временем
// может быть много.
func (s *Service) ListForTarget(ctx context.Context, channel, target string) ([]Task, error) {
	rows, err := s.db.Query(ctx, selectTasks+`
		WHERE channel = $1 AND target = $2
		ORDER BY created_at DESC`, channel, target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Task, 0, 8)
	for rows.Next() {
		item, scanErr := scanTask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Create добавляет задачу наблюдения.
func (s *Service) Create(ctx context.Context, input Input, createdBy uuid.UUID) (*Task, error) {
	normalizeInput(&input)

	if !hasCriteria(input) {
		return nil, ErrEmptyTask
	}
	if strings.TrimSpace(input.Target) == "" {
		return nil, errors.New("не указан адресат: задача должна знать, кому сообщать")
	}

	semantic := input.Semantic != nil && *input.Semantic
	if semantic && strings.TrimSpace(input.QueryText) == "" {
		return nil, errors.New("смысловая задача требует текста запроса")
	}

	sendSnapshot := true
	if input.SendSnapshot != nil {
		sendSnapshot = *input.SendSnapshot
	}
	// Клип включён по умолчанию: задача наблюдения нужна ради доказательства,
	// а снимок один не всегда отвечает на вопрос «что произошло». Если
	// запись по событию выключена, доставщик отправит только снимок.
	sendClip := true
	if input.SendClip != nil {
		sendClip = *input.SendClip
	}
	once := input.Once != nil && *input.Once
	cooldown := 10
	if input.Cooldown != nil {
		cooldown = *input.Cooldown
	}
	if cooldown < 0 {
		cooldown = 0
	}
	minScore := float32(0.2)
	if input.MinScore != nil && *input.MinScore > 0 && *input.MinScore <= 1 {
		minScore = *input.MinScore
	}

	patternsJSON, _ := json.Marshal(nonNilPatterns(input.PlatePatterns))

	row := s.db.QueryRow(ctx, `
		INSERT INTO watch_tasks
			(title, source_text, created_by, channel, target,
			 detection_kinds, object_classes, colors, camera_ids, match_types,
			 person_names, face_ids, plate_patterns, semantic, query_text, min_score,
			 send_snapshot, send_clip, speak_text, speak_voice,
			 cooldown_minutes, once, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)
		RETURNING `+taskColumns,
		titleFor(input), strings.TrimSpace(input.SourceText), nullableUUID(createdBy),
		input.Channel, strings.TrimSpace(input.Target),
		emptyIfNil(input.DetectionKinds), emptyIfNil(input.ObjectClasses),
		emptyIfNil(input.Colors), emptyIfNil(input.CameraIDs),
		emptyIfNil(input.MatchTypes), emptyIfNil(input.PersonNames),
		emptyIfNil(input.FaceIDs), patternsJSON,
		semantic, strings.TrimSpace(input.QueryText), minScore,
		sendSnapshot, sendClip,
		strings.TrimSpace(input.SpeakText), strings.TrimSpace(input.SpeakVoice),
		cooldown, once, input.ExpiresAt,
	)

	item, err := scanTask(row)
	if err != nil {
		return nil, err
	}
	s.invalidate()
	return &item, nil
}

// UpdateInput — частичное изменение задачи.
type UpdateInput struct {
	Title    *string `json:"title,omitempty"`
	Active   *bool   `json:"active,omitempty"`
	Cooldown *int    `json:"cooldown_minutes,omitempty"`
	// SpeakText и SpeakVoice меняются отдельно от критериев: фразу
	// охранного оповещения часто правят после первых срабатываний,
	// когда слышно, как она звучит в живую.
	SpeakText  *string `json:"speak_text,omitempty"`
	SpeakVoice *string `json:"speak_voice,omitempty"`
}

// Update меняет заголовок, активность и задержку повторов.
//
// Критерии здесь не меняются намеренно: правка критериев — это, по сути,
// новая задача. Так человек, отменяя одну задачу, случайно не изменит
// другую с тем же названием.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in UpdateInput) error {
	if in.Title == nil && in.Active == nil && in.Cooldown == nil &&
		in.SpeakText == nil && in.SpeakVoice == nil {
		return errors.New("нечего менять")
	}
	_, err := s.db.Exec(ctx, `
		UPDATE watch_tasks SET
			title = COALESCE($2, title),
			active = COALESCE($3, active),
			cooldown_minutes = COALESCE($4, cooldown_minutes),
			speak_text = COALESCE($5, speak_text),
			speak_voice = COALESCE($6, speak_voice)
		WHERE id = $1`,
		id, in.Title, in.Active, in.Cooldown, in.SpeakText, in.SpeakVoice)
	if err == nil {
		s.invalidate()
	}
	return err
}

// Delete удаляет задачу.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.Exec(ctx, `DELETE FROM watch_tasks WHERE id = $1`, id)
	if err == nil {
		s.invalidate()
	}
	return err
}

// Observe сопоставляет событие с активными задачами и доставляет совпадения.
//
// Вызывается на каждое сохранённое событие. Проверки идут от дешёвых к
// дорогим: камера и тип, потом личность и номер, и только затем смысл
// (для него нужен косинус по вектору).
func (s *Service) Observe(ctx context.Context, f Features) {
	s.reload()

	s.mu.RLock()
	tasks := make([]Task, len(s.cache))
	copy(tasks, s.cache)
	s.mu.RUnlock()

	now := time.Now()
	for _, task := range tasks {
		if task.ExpiresAt != nil && !task.ExpiresAt.After(now) {
			continue
		}
		if !task.matchesCriteria(f) {
			continue
		}
		if !s.matchesSemantic(task, f) {
			continue
		}

		key := cooldownKey(task, f)
		if !s.cooldownAllows(task, key, now) {
			// Событие есть, но о нём уже сообщили недавно. Считаем его,
			// чтобы в следующем сообщении сказать «ещё N», а не соврать,
			// что ничего не было.
			s.bumpSuppressed(task.ID)
			continue
		}

		hit := buildHit(task, f)
		hit.SuppressedCount = s.takeSuppressed(task.ID)
		// Историю пишем до доставки: доставка уходит в горутину и может не
		// дойти (Telegram недоступен, приложение закрыто), а сам факт
		// срабатывания должен остаться в журнале задачи.
		s.recordHit(ctx, hit)
		if s.deliverer != nil {
			// Доставка не должна задерживать обработку следующих событий:
			// поход в Telegram занимает секунды, а события идут очередью.
			go s.deliverer.DeliverWatch(context.Background(), hit)
		}
		// Озвучка идёт параллельно доставке: синтез занимает секунды, а
		// фраза нужна там, где стоит человек, — то есть сразу. Кулдаун
		// уже проверен, поэтому повторов не будет.
		if s.speaker != nil && task.SpeakText != "" {
			if text := speakTextFor(task.SpeakText, f); text != "" {
				go s.speaker(context.Background(), f.CameraID, text, task.SpeakVoice)
			}
		}
		s.markCooldown(key, now)
		s.MarkTriggered(ctx, task.ID, task.Once)

		log.Info().
			Str("task", task.ID.String()).
			Str("camera", f.CameraName).
			Str("event", f.ObjectClass).
			Str("detail", f.TriggerDetail).
			Msg("watch: событие совпало с задачей наблюдения")
	}
}

// MarkTriggered увеличивает счётчик и при once выключает задачу.
func (s *Service) MarkTriggered(ctx context.Context, id uuid.UUID, once bool) {
	if once {
		_, err := s.db.Exec(ctx, `
			UPDATE watch_tasks
			SET triggered_count = triggered_count + 1,
			    last_triggered_at = now(),
			    active = false
			WHERE id = $1`, id)
		if err != nil {
			log.Warn().Err(err).Str("task", id.String()).Msg("watch: не удалось выключить задачу")
			return
		}
		s.invalidate()
		return
	}

	_, err := s.db.Exec(ctx, `
		UPDATE watch_tasks
		SET triggered_count = triggered_count + 1, last_triggered_at = now()
		WHERE id = $1`, id)
	if err != nil {
		log.Warn().Err(err).Str("task", id.String()).Msg("watch: не удалось обновить счётчик")
	}
}

// --- смысловое сравнение ---

func (s *Service) matchesSemantic(task Task, f Features) bool {
	if !task.Semantic {
		return true
	}
	if len(f.Embedding) == 0 || s.embedder == nil {
		// Вектор не посчитан или модели нет — уведомление не шлём:
		// лучше пропустить, чем присылать всё подряд.
		return false
	}
	vec, model, ok := s.queryVector(task)
	if !ok {
		return false
	}
	if f.EmbeddingModel != "" && model != "" && f.EmbeddingModel != model {
		return false
	}
	return vector.Cosine(f.Embedding, vec) >= task.MinScore
}

func (s *Service) queryVector(task Task) ([]float32, string, bool) {
	if s.embedder == nil || strings.TrimSpace(task.QueryText) == "" {
		return nil, "", false
	}

	now := time.Now()
	s.mu.RLock()
	cached, ok := s.queryVectors[task.ID]
	s.mu.RUnlock()
	if ok && now.Sub(cached.at) < 6*time.Hour {
		return cached.vector, cached.model, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	vec, model, _, _, err := s.embedder.EmbedText(ctx, task.QueryText)
	if err != nil || len(vec) == 0 {
		log.Warn().Err(err).Str("task", task.ID.String()).
			Msg("watch: не удалось посчитать вектор запроса")
		return nil, "", false
	}

	s.mu.Lock()
	s.queryVectors[task.ID] = cachedVector{vector: vec, model: model, at: now}
	s.mu.Unlock()
	return vec, model, true
}

// --- антиповтор ---

func cooldownKey(task Task, f Features) string {
	return task.ID.String() + "|" + task.identity(f) + "|" + f.CameraID.String()
}

func (s *Service) cooldownAllows(task Task, key string, now time.Time) bool {
	// Ноль означает «сообщать каждый раз»: так задают задачу про конкретный
	// номер, который появится один раз, и ждут каждое появление.
	if task.CooldownMinutes <= 0 {
		return true
	}

	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	last, ok := s.cooldowns[key]
	if !ok {
		return true
	}
	return now.Sub(last) >= time.Duration(task.CooldownMinutes)*time.Minute
}

func (s *Service) markCooldown(key string, now time.Time) {
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	s.cooldowns[key] = now
	// Раз в несколько тысяч записей чистим старые: иначе карта растёт
	// вместе с числом разных номеров за всё время работы.
	if len(s.cooldowns) > 5000 {
		for k, at := range s.cooldowns {
			if now.Sub(at) > 24*time.Hour {
				delete(s.cooldowns, k)
			}
		}
	}
}

// bumpSuppressed запоминает подавленное совпадение.
func (s *Service) bumpSuppressed(id uuid.UUID) {
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	if s.suppressed == nil {
		s.suppressed = make(map[uuid.UUID]int)
	}
	s.suppressed[id]++
}

// takeSuppressed отдаёт и сбрасывает счётчик подавленных совпадений.
func (s *Service) takeSuppressed(id uuid.UUID) int {
	s.cooldownsMu.Lock()
	defer s.cooldownsMu.Unlock()
	n := s.suppressed[id]
	delete(s.suppressed, id)
	return n
}

// --- кэш ---

func (s *Service) reload() {
	s.mu.RLock()
	fresh := time.Since(s.loadedAt) < s.reloadEvery
	s.mu.RUnlock()
	if fresh {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx, selectTasks+` WHERE active AND (expires_at IS NULL OR expires_at > now())`)
	if err != nil {
		log.Warn().Err(err).Msg("watch: не удалось перечитать задачи")
		return
	}
	defer rows.Close()

	items := make([]Task, 0, 8)
	for rows.Next() {
		item, scanErr := scanTask(rows)
		if scanErr != nil {
			log.Warn().Err(scanErr).Msg("watch: не удалось прочитать задачу")
			continue
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		log.Warn().Err(rows.Err()).Msg("watch: не удалось перечитать задачи")
		return
	}

	s.mu.Lock()
	s.cache = items
	s.loadedAt = time.Now()
	s.mu.Unlock()
}

func (s *Service) invalidate() {
	s.mu.Lock()
	s.loadedAt = time.Time{}
	// Векторы сброшенных задач тоже чистим: их id больше не встретятся.
	s.queryVectors = make(map[uuid.UUID]cachedVector)
	s.mu.Unlock()

	// Счётчики подавленных совпадений относятся к старым критериям: после
	// правки задачи «ещё N» могло бы относиться уже к другому вопросу.
	s.cooldownsMu.Lock()
	s.suppressed = make(map[uuid.UUID]int)
	s.cooldownsMu.Unlock()
}

// --- вспомогательное ---

const taskColumns = `id, title, source_text, created_by, channel, target,
	detection_kinds, object_classes, colors, camera_ids, match_types,
	person_names, face_ids, plate_patterns, semantic, query_text, min_score,
        send_snapshot, send_clip, speak_text, speak_voice,
        cooldown_minutes, once, active, expires_at,
	triggered_count, last_triggered_at, created_at`
const selectTasks = `SELECT ` + taskColumns + ` FROM watch_tasks`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (Task, error) {
	var item Task
	var patternsRaw []byte
	err := row.Scan(
		&item.ID, &item.Title, &item.SourceText, &item.CreatedBy, &item.Channel, &item.Target,
		&item.DetectionKinds, &item.ObjectClasses, &item.Colors, &item.CameraIDs,
		&item.MatchTypes, &item.PersonNames, &item.FaceIDs, &patternsRaw,
		&item.Semantic, &item.QueryText, &item.MinScore,
		&item.SendSnapshot, &item.SendClip, &item.SpeakText, &item.SpeakVoice,
		&item.CooldownMinutes, &item.Once,
		&item.Active, &item.ExpiresAt, &item.TriggeredCount, &item.LastTriggeredAt, &item.CreatedAt,
	)
	if err != nil {
		return Task{}, err
	}
	if len(patternsRaw) > 0 {
		if err := json.Unmarshal(patternsRaw, &item.PlatePatterns); err != nil {
			return Task{}, fmt.Errorf("watch: разбор plate_patterns: %w", err)
		}
	}
	if item.PlatePatterns == nil {
		item.PlatePatterns = []PlatePattern{}
	}
	if item.DetectionKinds == nil {
		item.DetectionKinds = []string{}
	}
	if item.ObjectClasses == nil {
		item.ObjectClasses = []string{}
	}
	if item.Colors == nil {
		item.Colors = []string{}
	}
	if item.CameraIDs == nil {
		item.CameraIDs = []uuid.UUID{}
	}
	if item.MatchTypes == nil {
		item.MatchTypes = []string{}
	}
	if item.PersonNames == nil {
		item.PersonNames = []string{}
	}
	if item.FaceIDs == nil {
		item.FaceIDs = []uuid.UUID{}
	}
	return item, nil
}

func buildHit(task Task, f Features) Hit {
	eventType := f.TriggerType
	if eventType == "" {
		eventType = f.Kind
	}
	detail := f.TriggerDetail
	if detail == "" {
		detail = f.MatchedName
	}
	if detail == "" {
		detail = f.ObjectClass
	}
	return Hit{
		Task:         task,
		EventID:      f.EventID,
		CameraID:     f.CameraID,
		CameraName:   f.CameraName,
		EventType:    eventType,
		Detail:       detail,
		MatchedName:  f.MatchedName,
		ObjectClass:  f.ObjectClass,
		Time:         f.Time,
		Snapshot:     f.Snapshot,
		SendSnapshot: task.SendSnapshot,
	}
}

func normalizeInput(in *Input) {
	in.Channel = strings.ToLower(strings.TrimSpace(in.Channel))
	if in.Channel == "" {
		in.Channel = "telegram"
	}
	if in.Title == "" {
		in.Title = strings.TrimSpace(in.SourceText)
	}
}

func titleFor(in Input) string {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = strings.TrimSpace(in.SourceText)
	}
	if title == "" {
		title = "Задача наблюдения"
	}
	return title
}

func hasCriteria(in Input) bool {
	return len(in.DetectionKinds) > 0 || len(in.ObjectClasses) > 0 ||
		len(in.Colors) > 0 || len(in.CameraIDs) > 0 || len(in.MatchTypes) > 0 ||
		len(in.PersonNames) > 0 || len(in.FaceIDs) > 0 || len(in.PlatePatterns) > 0 ||
		(in.Semantic != nil && *in.Semantic && strings.TrimSpace(in.QueryText) != "")
}

func nonNilPatterns(items []PlatePattern) []PlatePattern {
	if items == nil {
		return []PlatePattern{}
	}
	return items
}

func emptyIfNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func nullableUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

// speakTextFor собирает фразу из шаблона и полей события.
//
// Подстановка своя, а не общая из пакета озвучки: наблюдения не должны
// тянуть зависимость на сервис звука ради пяти строк замены.
func speakTextFor(tpl string, f Features) string {
	vars := map[string]string{
		"{camera}": f.CameraName,
		"{object}": objectWord(f.ObjectClass),
		// Имя и номер — только когда они правда известны: фраза
		// «внимание, прошёл неизвестный» на улице звучит странно.
		"{name}":   f.MatchedName,
		"{plate}":  f.PlateText,
		"{detail}": f.TriggerDetail,
		"{time}":   f.Time.Format("15:04"),
	}
	out := tpl
	for k, v := range vars {
		if v == "" {
			continue
		}
		out = strings.ReplaceAll(out, k, v)
	}
	// Незаменённые подстановки убираем: «камера » с висящим словом
	// человек на улице воспринимает как обрыв связи.
	for k := range vars {
		out = strings.ReplaceAll(out, k, "")
	}
	return strings.Join(strings.Fields(out), " ")
}

// objectWord переводит класс объекта в слово для речи.
// «person» в озвучке звучит как код, а не как предупреждение.
func objectWord(class string) string {
	switch class {
	case "person":
		return "человек"
	case "car", "vehicle", "truck", "bus":
		return "автомобиль"
	case "dog", "cat":
		return "животное"
	default:
		return ""
	}
}
