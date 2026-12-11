package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nvr/backend/internal/domain"
	natspkg "github.com/nvr/backend/internal/nats"
	"github.com/nvr/backend/internal/notify"
	"github.com/rs/zerolog/log"
)

// SecurityRuleEngine выполняет правила охраны на событиях.
//
// Зачем отдельный движок, а не проверки в подписчике событий. Правила —
// это данные: их заводят и правят из интерфейса, не трогая код. Движок
// держит их в памяти и отвечает на событие, как watcher отвечает на
// подписки, — но делает действия, а не отправляет сообщение человеку.
type SecurityRuleEngine struct {
	db       *pgxpool.Pool
	security *SecurityService

	// Действия. Любое поле может быть nil: установка без динамиков или без
	// карты работает, просто часть действий не выполняется.
	speak    *SpeakService
	recorder *RecordingManager
	// ptz — переход камеры в пресет. Функция, а не сервис камер: движку
	// правил нужен один вызов, а не весь набор управления камерами.
	ptz      func(ctx context.Context, cameraID uuid.UUID, preset string) error
	notifier interface {
		Notify(ctx context.Context, ev notify.Event)
	}

	mu       sync.RWMutex
	rules    []domain.SecurityRule
	loadedAt time.Time
	// cooldowns — время последнего срабатывания по ключу «правило|камера».
	cooldownsMu sync.Mutex
	cooldowns   map[string]time.Time
}

// NewSecurityRuleEngine создаёт движок правил.
func NewSecurityRuleEngine(db *pgxpool.Pool, security *SecurityService) *SecurityRuleEngine {
	return &SecurityRuleEngine{
		db:        db,
		security:  security,
		cooldowns: make(map[string]time.Time),
	}
}

// WithActions подключает исполнителей действий.
func (e *SecurityRuleEngine) WithActions(speak *SpeakService, recorder *RecordingManager,
	ptz func(ctx context.Context, cameraID uuid.UUID, preset string) error,
	notifier interface {
		Notify(ctx context.Context, ev notify.Event)
	}) *SecurityRuleEngine {
	e.speak = speak
	e.recorder = recorder
	e.ptz = ptz
	e.notifier = notifier
	return e
}

// reload перечитывает правила, если кэш устарел.
func (e *SecurityRuleEngine) reload(ctx context.Context) {
	e.mu.RLock()
	fresh := time.Since(e.loadedAt) < 15*time.Second
	e.mu.RUnlock()
	if fresh {
		return
	}

	rules, err := e.List(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("охрана: не удалось прочитать правила")
		return
	}
	e.mu.Lock()
	e.rules = rules
	e.loadedAt = time.Now()
	e.mu.Unlock()
}

// List возвращает все правила.
func (e *SecurityRuleEngine) List(ctx context.Context) ([]domain.SecurityRule, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	rows, err := e.db.Query(ctx, `
		SELECT id, name, mode_codes, zone_ids, source, object_classes,
		       match_types, actions, cooldown_sec, active, created_at
		FROM security_rules ORDER BY active DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.SecurityRule, 0, 8)
	for rows.Next() {
		var r domain.SecurityRule
		var actionsRaw []byte
		if err := rows.Scan(&r.ID, &r.Name, &r.ModeCodes, &r.ZoneIDs, &r.Source,
			&r.ObjectClasses, &r.MatchTypes, &actionsRaw, &r.CooldownSec,
			&r.Active, &r.CreatedAt); err != nil {
			return nil, err
		}
		if len(actionsRaw) > 0 {
			if err := json.Unmarshal(actionsRaw, &r.Actions); err != nil {
				return nil, fmt.Errorf("разбор действий правила %q: %w", r.Name, err)
			}
		}
		if r.ModeCodes == nil {
			r.ModeCodes = []string{}
		}
		if r.ZoneIDs == nil {
			r.ZoneIDs = []uuid.UUID{}
		}
		if r.ObjectClasses == nil {
			r.ObjectClasses = []string{}
		}
		if r.MatchTypes == nil {
			r.MatchTypes = []string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRule создаёт или обновляет правило.
func (e *SecurityRuleEngine) SaveRule(ctx context.Context, id uuid.UUID, rule domain.SecurityRule) (domain.SecurityRule, error) {
	if rule.Name == "" {
		return domain.SecurityRule{}, fmt.Errorf("у правила должно быть название")
	}
	switch rule.Source {
	case "", "detection", "acs", "external":
	default:
		return domain.SecurityRule{}, fmt.Errorf("неизвестный источник события %q", rule.Source)
	}
	if rule.Source == "" {
		rule.Source = "detection"
	}
	if rule.CooldownSec < 0 {
		rule.CooldownSec = 0
	}
	if rule.ModeCodes == nil {
		rule.ModeCodes = []string{}
	}
	if rule.ZoneIDs == nil {
		rule.ZoneIDs = []uuid.UUID{}
	}
	if rule.ObjectClasses == nil {
		rule.ObjectClasses = []string{}
	}
	if rule.MatchTypes == nil {
		rule.MatchTypes = []string{}
	}

	actions, err := json.Marshal(rule.Actions)
	if err != nil {
		return domain.SecurityRule{}, err
	}

	if id == uuid.Nil {
		err = e.db.QueryRow(ctx, `
			INSERT INTO security_rules
				(name, mode_codes, zone_ids, source, object_classes, match_types,
				 actions, cooldown_sec, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9)
			RETURNING id, created_at`,
			rule.Name, rule.ModeCodes, rule.ZoneIDs, rule.Source,
			rule.ObjectClasses, rule.MatchTypes, actions, rule.CooldownSec,
			rule.Active).Scan(&rule.ID, &rule.CreatedAt)
		if err != nil {
			return domain.SecurityRule{}, err
		}
	} else {
		_, err = e.db.Exec(ctx, `
			UPDATE security_rules
			SET name = $2, mode_codes = $3, zone_ids = $4, source = $5,
			    object_classes = $6, match_types = $7, actions = $8::jsonb,
			    cooldown_sec = $9, active = $10
			WHERE id = $1`,
			id, rule.Name, rule.ModeCodes, rule.ZoneIDs, rule.Source,
			rule.ObjectClasses, rule.MatchTypes, actions, rule.CooldownSec,
			rule.Active)
		if err != nil {
			return domain.SecurityRule{}, err
		}
		rule.ID = id
	}

	e.invalidate()
	return rule, nil
}

// DeleteRule удаляет правило.
func (e *SecurityRuleEngine) DeleteRule(ctx context.Context, id uuid.UUID) error {
	if _, err := e.db.Exec(ctx, `DELETE FROM security_rules WHERE id = $1`, id); err != nil {
		return err
	}
	e.invalidate()
	return nil
}

func (e *SecurityRuleEngine) invalidate() {
	e.mu.Lock()
	e.loadedAt = time.Time{}
	e.mu.Unlock()
}

// Observe выполняет правила на событии.
//
// Вызывается из подписчика событий после сохранения и после задач
// наблюдения: правило реагирует на уже записанное событие. Ошибки действий
// логируются и не прерывают обработку — одно сломанное действие не должно
// отменять остальные.
func (e *SecurityRuleEngine) Observe(ctx context.Context, ev natspkg.WatchEvent) {
	if e == nil {
		return
	}
	e.reload(ctx)

	e.mu.RLock()
	rules := append([]domain.SecurityRule(nil), e.rules...)
	e.mu.RUnlock()
	if len(rules) == 0 {
		return
	}

	mode, ok := e.security.Mode(ctx)
	if !ok {
		return
	}
	// Снято с охраны — правило не срабатывает, если оно явно не просило
	// обратного. Иначе «сняли охрану» означало бы только снятие заголовка,
	// а запись и озвучка продолжались бы.
	if mode.Code == domain.SecurityModeDisarmed {
		explicit := false
		for _, r := range rules {
			if containsStr(r.ModeCodes, domain.SecurityModeDisarmed) {
				explicit = true
				break
			}
		}
		if !explicit {
			return
		}
	}

	for _, rule := range rules {
		if !rule.Active || !ruleMatchesMode(rule, mode.Code) {
			continue
		}
		if !e.ruleMatchesEvent(rule, ev) {
			continue
		}
		if !e.cooldownAllows(rule, ev.CameraID) {
			continue
		}
		e.markCooldown(rule, ev.CameraID)
		e.apply(ctx, rule, ev)
		log.Info().Str("rule", rule.Name).Str("camera", ev.CameraName).
			Str("mode", mode.Code).Msg("охрана: правило сработало")
	}
}

func ruleMatchesMode(rule domain.SecurityRule, modeCode string) bool {
	if len(rule.ModeCodes) == 0 {
		return modeCode != domain.SecurityModeDisarmed
	}
	return containsStr(rule.ModeCodes, modeCode)
}

// ruleMatchesEvent проверяет условия события: источник, класс, справочник,
// зону.
func (e *SecurityRuleEngine) ruleMatchesEvent(rule domain.SecurityRule, ev natspkg.WatchEvent) bool {
	// Источник: внешние сигналы приходят с классом external.
	source := "detection"
	switch ev.ObjectClass {
	case domain.ObjectClassExternal:
		source = "external"
	case "acs":
		source = "acs"
	}
	if rule.Source != "" && rule.Source != source {
		return false
	}

	if len(rule.ObjectClasses) > 0 && !containsStr(rule.ObjectClasses, ev.ObjectClass) {
		return false
	}
	if len(rule.MatchTypes) > 0 && !containsStr(rule.MatchTypes, ev.MatchType) {
		return false
	}

	if len(rule.ZoneIDs) > 0 {
		zones, err := e.security.Zones(context.Background())
		if err != nil {
			return false
		}
		inZone := false
		for _, z := range zones {
			if !containsUUID(rule.ZoneIDs, z.ID) {
				continue
			}
			if containsUUID(z.CameraIDs, ev.CameraID) {
				inZone = true
				break
			}
		}
		if !inZone {
			return false
		}
	}
	return true
}

func (e *SecurityRuleEngine) cooldownAllows(rule domain.SecurityRule, cameraID uuid.UUID) bool {
	if rule.CooldownSec <= 0 {
		return true
	}
	key := rule.ID.String() + "|" + cameraID.String()
	e.cooldownsMu.Lock()
	defer e.cooldownsMu.Unlock()
	if last, ok := e.cooldowns[key]; ok &&
		time.Since(last) < time.Duration(rule.CooldownSec)*time.Second {
		return false
	}
	return true
}

func (e *SecurityRuleEngine) markCooldown(rule domain.SecurityRule, cameraID uuid.UUID) {
	key := rule.ID.String() + "|" + cameraID.String()
	e.cooldownsMu.Lock()
	e.cooldowns[key] = time.Now()
	e.cooldownsMu.Unlock()
}

// apply выполняет действия правила.
func (e *SecurityRuleEngine) apply(ctx context.Context, rule domain.SecurityRule, ev natspkg.WatchEvent) {
	act := rule.Actions

	if act.Record != nil && e.recorder != nil {
		cameras := act.Record.CameraIDs
		if act.Record.Mode == "zone" || len(cameras) == 0 {
			cameras = []uuid.UUID{ev.CameraID}
		}
		for _, camID := range cameras {
			pre, post := act.Record.PreSec, act.Record.PostSec
			trigger := domain.TriggerObject
			if ev.ObjectClass == domain.ObjectClassExternal {
				trigger = domain.TriggerExternal
			}
			e.recorder.HandleRuleClip(ctx, camID, ev.Time, pre, post, trigger,
				rule.Name+": "+ev.TriggerDetail)
		}
	}

	if act.Speak != nil && e.speak != nil && act.Speak.Text != "" {
		text := RenderSpeakText(act.Speak.Text, map[string]string{
			"camera": ev.CameraName,
			"object": ev.ObjectClass,
			"name":   ev.MatchedName,
			"plate":  ev.PlateText,
			"time":   ev.Time.Format("15:04"),
			"detail": ev.TriggerDetail,
		})
		if err := e.speak.Enqueue(ctx, ev.CameraID, text, act.Speak.Voice, 0); err != nil {
			log.Warn().Err(err).Str("rule", rule.Name).Msg("охрана: озвучка не выполнена")
		}
	}

	if act.Notify != nil && e.notifier != nil {
		detail := act.Notify.Detail
		if detail == "" {
			detail = ev.TriggerDetail
		}
		e.notifier.Notify(ctx, notify.Event{
			Type:       string(ev.TriggerType),
			CameraID:   ev.CameraID,
			CameraName: ev.CameraName,
			Detail:     rule.Name + ": " + detail,
			Class:      ev.ObjectClass,
			Time:       ev.Time,
			Snapshot:   ev.Snapshot,
		})
	}

	if act.PTZ != nil && e.ptz != nil && act.PTZ.CameraID != uuid.Nil {
		if err := e.ptz(ctx, act.PTZ.CameraID, act.PTZ.Preset); err != nil {
			log.Warn().Err(err).Str("rule", rule.Name).Msg("охрана: пресет PTZ не применён")
		}
	}

	if act.Webhook != nil {
		// Вебхуки уже отправляются подписчикам на каждое событие детекции;
		// отдельное действие оставлено под будущие сценарии и сейчас только
		// фиксируется в журнале, чтобы не выглядело «настроил и не работает».
		log.Debug().Str("rule", rule.Name).Str("event", act.Webhook.Event).
			Msg("охрана: действие webhook отмечено (используйте подписки вебхуков)")
	}
}

func containsStr(items []string, v string) bool {
	for _, item := range items {
		if item == v {
			return true
		}
	}
	return false
}

func containsUUID(items []uuid.UUID, v uuid.UUID) bool {
	for _, item := range items {
		if item == v {
			return true
		}
	}
	return false
}
