-- Массив триггеров события.
--
-- Одно событие часто вызвано несколькими срабатываниями сразу: человек
-- (object), его лицо (face) и, если он приехал на машине, номер (plate).
-- До сих пор в записи сохранялся ОДИН триггер по приоритету, и остальные
-- терялись: по журналу нельзя было понять, что в кадре было ещё и лицо.
--
-- Теперь пишем все срабатывания одним массивом:
--   [{"type":"plate","detail":"А123ВС45"},{"type":"object","detail":"person"}]
--
-- trigger_type/trigger_detail при этом остаются: их читают уведомления,
-- вебхуки, интеграции и старые клиенты, и они должны видеть «главный»
-- триггер, а не список.
ALTER TABLE detection_events ADD COLUMN IF NOT EXISTS triggers JSONB;

-- Поиск «покажи события, где было лицо» идёт по массиву: без GIN это
-- последовательное чтение всей таблицы.
CREATE INDEX IF NOT EXISTS idx_detection_events_triggers
    ON detection_events USING GIN (triggers);

-- Журнал записей архива: клип по событию тоже может быть вызван несколькими
-- срабатываниями, и в списке записей нужно видеть их все.
ALTER TABLE recordings ADD COLUMN IF NOT EXISTS triggers JSONB;

CREATE INDEX IF NOT EXISTS idx_recordings_triggers
    ON recordings USING GIN (triggers);

COMMENT ON COLUMN detection_events.triggers IS
    'Все срабатывания события по приоритету: [{type, detail}]';
COMMENT ON COLUMN recordings.triggers IS
    'Все срабатывания, из-за которых собрана запись: [{type, detail}]';
