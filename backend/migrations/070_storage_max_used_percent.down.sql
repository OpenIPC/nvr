-- Возврат к прежнему поведению: ограничения по занятости диска нет.
UPDATE server_settings
SET value = value::jsonb - 'max_used_percent',
    updated_at = now()
WHERE key = 'storage'
  AND value::jsonb->>'backend' = 'local';
