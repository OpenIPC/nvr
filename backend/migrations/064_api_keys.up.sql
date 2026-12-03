-- API-ключи для нативных клиентов и автоматизаций.
--
-- Зачем. Токен входа живёт сутки: десктопному клиенту (OpenIPC Viewer),
-- мобильному приложению и скриптам пришлось бы хранить пароль и
-- перелогиниваться каждый день. Ключ живёт до отзыва, выдаётся на
-- конкретного пользователя (права — его, отдельного списка нет) и может
-- иметь срок.
--
-- В базе лежит только SHA-256 от ключа: сам ключ показывается один раз
-- при создании. Потерянный ключ нельзя «посмотреть», можно только
-- отозвать и выдать новый.

CREATE TABLE IF NOT EXISTS api_keys (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Владелец ключа. Удаление пользователя отзывает его ключи.
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- Название для оператора: «Viewer на ресепшене», «скрипт выгрузки».
    name         VARCHAR(120) NOT NULL DEFAULT '',
    -- SHA-256 в hex: 64 символа.
    token_hash   CHAR(64) NOT NULL UNIQUE,
    -- Первые символы ключа: по ним оператор узнаёт ключ в списке,
    -- не показывая его целиком.
    prefix       VARCHAR(16) NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    -- Срок: NULL — бессрочный.
    expires_at   TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_api_keys_user ON api_keys (user_id);
