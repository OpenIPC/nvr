package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/repository/postgres"
	"github.com/rs/zerolog/log"
)

// APIKeyPrefix — начало ключа. По нему middleware отличает ключ от JWT,
// не заглядывая в базу, а оператор видит, что это ключ, а не токен сессии.
const APIKeyPrefix = "nvr_"

// APIKeyService выдаёт и проверяет ключи доступа.
//
// Ключ — альтернатива паролю для нативных клиентов и скриптов: токен входа
// живёт сутки, а клиенту на десктопе не нужно перелогиниваться каждый день
// и хранить пароль. Права у ключа те же, что у владельца: отдельного набора
// прав у ключа нет намеренно — иначе пришлось бы объяснять, что произойдёт
// при смене прав пользователя.
type APIKeyService struct {
	repo  *postgres.APIKeyRepo
	users *UserService
}

func NewAPIKeyService(repo *postgres.APIKeyRepo, users *UserService) *APIKeyService {
	return &APIKeyService{repo: repo, users: users}
}

// CreateAPIKey выдаёт новый ключ.
//
// Возвращает сам ключ (единственный раз: в базе лежит только хэш) и его
// описание для списка.
func (s *APIKeyService) CreateAPIKey(ctx context.Context, userID uuid.UUID,
	name string, ttlDays int) (string, *postgres.APIKey, error) {
	if s == nil || s.repo == nil {
		return "", nil, errors.New("выдача ключей недоступна")
	}
	if s.users != nil {
		if _, err := s.users.GetCachedByID(ctx, userID); err != nil {
			return "", nil, err
		}
	}

	name = strings.TrimSpace(name)
	if name == "" {
		name = "ключ доступа"
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate api key: %w", err)
	}
	token := APIKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)

	var expiresAt *time.Time
	if ttlDays > 0 {
		// Срок считаем от «сейчас» с запасом в сутки: клиенту нужен день,
		// в который ключ ещё действует, а не доля суток.
		at := time.Now().AddDate(0, 0, ttlDays)
		expiresAt = &at
	}

	key, err := s.repo.CreateAPIKey(ctx, userID, name, HashAPIKey(token),
		prefixOf(token), expiresAt)
	if err != nil {
		return "", nil, err
	}
	log.Info().Str("user_id", userID.String()).Str("key", key.ID.String()).
		Str("name", name).Msg("выдан ключ доступа")
	return token, key, nil
}

// ListAPIKeys — ключи пользователя.
func (s *APIKeyService) ListAPIKeys(ctx context.Context, userID uuid.UUID) ([]postgres.APIKey, error) {
	if s == nil || s.repo == nil {
		return nil, errors.New("ключи недоступны")
	}
	return s.repo.ListAPIKeys(ctx, userID)
}

// RevokeAPIKey отзывает ключ.
func (s *APIKeyService) RevokeAPIKey(ctx context.Context, userID, keyID uuid.UUID) error {
	if s == nil || s.repo == nil {
		return errors.New("ключи недоступны")
	}
	return s.repo.RevokeAPIKey(ctx, userID, keyID)
}

// UserByToken находит владельца ключа.
//
// Возвращает пользователя вместе с правами: дальше проверка прав идёт тем
// же путём, что и для токена сессии, — отдельной ветки «ключ» в правилах
// доступа нет.
func (s *APIKeyService) UserByToken(ctx context.Context, token string) (*domain.User, bool) {
	if s == nil || s.repo == nil || s.users == nil {
		return nil, false
	}
	if !IsAPIKey(token) {
		return nil, false
	}
	hash := HashAPIKey(token)
	userID, err := s.repo.APIKeyByHash(ctx, hash)
	if err != nil {
		return nil, false
	}
	user, err := s.users.GetCachedByID(ctx, userID)
	if err != nil || user == nil {
		return nil, false
	}
	// Блокировка закрывает и ключи: «отключить человека» должно значить
	// «отключить все его способы входа», а не только пароль.
	if user.Blocked {
		return nil, false
	}
	// Отметку использования пишем в фоне: она не нужна для ответа.
	go s.repo.TouchAPIKey(context.WithoutCancel(ctx), hash)
	return user, true
}

// IsAPIKey сообщает, похожа ли строка на ключ доступа.
func IsAPIKey(token string) bool {
	return strings.HasPrefix(token, APIKeyPrefix)
}

// HashAPIKey считает SHA-256 в hex — в таком виде ключ лежит в базе.
func HashAPIKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// prefixOf оставляет начало ключа для списка: по нему оператор узнаёт
// ключ, не раскрывая его целиком.
func prefixOf(token string) string {
	const keep = 12
	if len(token) <= keep {
		return token
	}
	return token[:keep]
}
