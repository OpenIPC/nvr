-- История срабатываний задач наблюдения.
--
-- Зачем отдельная таблица. В watch_tasks есть только счётчик и время
-- последнего срабатывания: этого хватает для строки списка, но не даёт
-- ответить на вопрос «что именно поймала задача и когда». Человек видит
-- «срабатывала 12 раз» и не может проверить, не ошибается ли система.
--
-- Событие храним ссылкой (event_id), а не копией: снимок и клип уже есть
-- у события, и дублировать байты в истории незачем. Ссылка без внешнего
-- ключа намеренно — чистка архива удаляет события, но история подписки
-- должна остаться, иначе пропадёт весь смысл журнала.
CREATE TABLE IF NOT EXISTS watch_task_hits (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL REFERENCES watch_tasks(id) ON DELETE CASCADE,
    -- Какое событие совпало. NULL допустим: событие могли удалить раньше,
    -- чем мы записали историю.
    event_id uuid,
    camera_id uuid,
    -- Название камеры на момент срабатывания: камеру могут переименовать
    -- или удалить, а в истории должно остаться то, что видел человек.
    camera_name text NOT NULL DEFAULT '',
    -- Тип срабатывания: object, plate, face, line, acs, audio.
    event_type text NOT NULL DEFAULT '',
    -- Короткое описание: номер, имя человека, класс объекта.
    detail text NOT NULL DEFAULT '',
    matched_name text NOT NULL DEFAULT '',
    object_class text NOT NULL DEFAULT '',
    -- Сколько совпадений подавила задержка повторов к этому моменту.
    -- Без этого числа журнал выглядел бы так, будто событие было одно.
    suppressed_count int NOT NULL DEFAULT 0,
    occurred_at timestamptz NOT NULL DEFAULT now()
);

-- Основной запрос — «последние срабатывания этой задачи»: сортировка по
-- времени и отсечение по идентификатору задачи.
CREATE INDEX IF NOT EXISTS idx_watch_task_hits_task_time
    ON watch_task_hits (task_id, occurred_at DESC);

COMMENT ON TABLE watch_task_hits IS
    'История срабатываний задач наблюдения';
COMMENT ON COLUMN watch_task_hits.event_id IS
    'Событие детекции; без внешнего ключа, чтобы история пережила чистку архива';
