-- Откат: массив триггеров.
--
-- trigger_type/trigger_detail не трогались, поэтому после отката журнал
-- остаётся работоспособным — просто с одним триггером на запись.
DROP INDEX IF EXISTS idx_recordings_triggers;
ALTER TABLE recordings DROP COLUMN IF EXISTS triggers;

DROP INDEX IF EXISTS idx_detection_events_triggers;
ALTER TABLE detection_events DROP COLUMN IF EXISTS triggers;
