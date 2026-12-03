package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// APIKeyRepo — хранение ключей доступа для клиентов и автоматизаций.
//
// Ключ в базе — это только SHA-256 от строки: сам ключ не хранится нигде,
// поэтому «посмотреть выданный ключ» невозможно, можно лишь отозвать его
// и выдать новый. Так утечка дампа базы не даёт доступа к API.
type APIKeyRepo struct {
	db *pgxpool.Pool
}

func NewAPIKeyRepo(db *pgxpool.Pool) *APIKeyRepo {
	return &APIKeyRepo{db: db}
}

// APIKey — строка списка ключей (без самого ключа).
type APIKey struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"user_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// CreateAPIKey записывает новый ключ.
func (r *APIKeyRepo) CreateAPIKey(ctx context.Context, userID uuid.UUID,
	name, tokenHash, prefix string, expiresAt *time.Time) (*APIKey, error) {
	var key APIKey
	err := r.db.QueryRow(ctx, `
		INSERT INTO api_keys (user_id, name, token_hash, prefix, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, user_id, name, prefix, created_at, last_used_at, expires_at, revoked_at
	`, userID, name, tokenHash, prefix, expiresAt).
		Scan(&key.ID, &key.UserID, &key.Name, &key.Prefix, &key.CreatedAt,
			&key.LastUsedAt, &key.ExpiresAt, &key.RevokedAt)
	if err != nil {
		return nil, fmt.Errorf("create api key: %w", err)
	}
	return &key, nil
}

// ListAPIKeys возвращает ключи пользователя, включая отозванные: оператор
// должен видеть историю, а не только действующие.
func (r *APIKeyRepo) ListAPIKeys(ctx context.Context, userID uuid.UUID) ([]APIKey, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, name, prefix, created_at, last_used_at, expires_at, revoked_at
		FROM api_keys
		WHERE user_id = $1
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()

	out := make([]APIKey, 0, 4)
	for rows.Next() {
		var key APIKey
		if err := rows.Scan(&key.ID, &key.UserID, &key.Name, &key.Prefix,
			&key.CreatedAt, &key.LastUsedAt, &key.ExpiresAt, &key.RevokedAt); err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// RevokeAPIKey помечает ключ отозванным. Удалять строку нельзя: по ней
// видно, что ключ был и когда его закрыли.
func (r *APIKeyRepo) RevokeAPIKey(ctx context.Context, userID, keyID uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE api_keys SET revoked_at = now()
		WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`,
		keyID, userID)
	if err != nil {
		return fmt.Errorf("revoke api key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// APIKeyByHash находит ключ по хэшу и возвращает владельца.
//
// Проверки срока и отзыва здесь же: middleware не должен знать про схему,
// а ключ, у которого истёк срок, обязан перестать работать без всякого
// вмешательства.
func (r *APIKeyRepo) APIKeyByHash(ctx context.Context, tokenHash string) (uuid.UUID, error) {
	var userID uuid.UUID
	err := r.db.QueryRow(ctx, `
		SELECT user_id FROM api_keys
		WHERE token_hash = $1
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())`, tokenHash).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, fmt.Errorf("api key by hash: %w", err)
	}
	return userID, nil
}

// TouchAPIKey отмечает использование ключа.
//
// Не чаще раза в минуту: иначе каждый запрос клиента писал бы в базу, а
// точность «когда ключом пользовались» до минуты достаточна.
func (r *APIKeyRepo) TouchAPIKey(ctx context.Context, tokenHash string) {
	_, err := r.db.Exec(ctx, `
		UPDATE api_keys SET last_used_at = now()
		WHERE token_hash = $1
		  AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`,
		tokenHash)
	if err != nil {
		// Отметка не критична: не состоялась — ключ всё равно работает.
		return
	}
}
