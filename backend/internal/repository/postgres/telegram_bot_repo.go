package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nvr/backend/internal/domain"
)

// botSettingsKey — ключ настроек голосового общения в server_settings.
//
// Отдельным ключом, как каналы уведомлений: страница бота своя, и её
// сохранение не должно затирать настройки Telegram-тревог. По этому же
// ключу бот читает параметры на каждом сообщении — без перезапуска
// контейнера после правки в интерфейсе.
const botSettingsKey = "telegram_bot"

// GetTelegramBotSettings читает настройки бота.
//
// Отсутствие строки — не ошибка: это установка, где бот ещё не настраивали.
// Тогда возвращаются значения по умолчанию, и бот работает с ними.
func (r *DetectionSettingsRepo) GetTelegramBotSettings(ctx context.Context) (*domain.TelegramBotSettings, error) {
	cfg := domain.DefaultTelegramBotSettings()

	var raw []byte
	err := r.db.QueryRow(ctx,
		`SELECT value FROM server_settings WHERE key = $1`, botSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return &cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("прочитать настройки Telegram-бота: %w", err)
	}
	if len(raw) == 0 {
		return &cfg, nil
	}

	// В базе лежит JSON поверх умолчаний: поля, которых там нет, остаются
	// осмысленными. Иначе настройка, добавленная в новой версии, читалась
	// бы нулём и молча выключала поведение.
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("разобрать настройки Telegram-бота: %w", err)
	}
	cfg.Normalize()
	return &cfg, nil
}

// UpdateTelegramBotSettings сохраняет настройки бота.
func (r *DetectionSettingsRepo) UpdateTelegramBotSettings(ctx context.Context, cfg domain.TelegramBotSettings) error {
	cfg.Normalize()
	cfg.UpdatedAt = time.Now()

	b, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("собрать настройки Telegram-бота: %w", err)
	}
	_, err = r.db.Exec(ctx, `
		INSERT INTO server_settings (key, value, updated_at) VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		botSettingsKey, string(b))
	if err != nil {
		return fmt.Errorf("сохранить настройки Telegram-бота: %w", err)
	}
	return nil
}
