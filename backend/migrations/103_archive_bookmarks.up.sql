-- Закладки в архиве: метка времени с пояснением, к которой возвращаются.
--
-- Зачем. Разбирая запись, оператор находит место, к которому надо вернуться
-- («вот здесь машина выехала», «с этого момента начали копать») — и через
-- полчаса искать его заново приходится по шкале. Закладка хранит момент и
-- короткий комментарий; на шкале суток она видна отдельной меткой.
--
-- Камера обязательна: закладка про конкретное место съёмки. При удалении
-- камеры закладки уходят вместе с ней — они без неё бессмысленны.
-- Автор необязателен (пользователя могли удалить): история метки важнее
-- авторства.
CREATE TABLE IF NOT EXISTS archive_bookmarks (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    camera_id  uuid NOT NULL REFERENCES cameras(id) ON DELETE CASCADE,
    ts         timestamptz NOT NULL,
    comment    text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Шкала спрашивает закладки одной камеры за отрезок времени — по нему и
-- индексируем: без индекса запрос читал бы всю таблицу.
CREATE INDEX IF NOT EXISTS idx_archive_bookmarks_camera_ts
    ON archive_bookmarks (camera_id, ts);
