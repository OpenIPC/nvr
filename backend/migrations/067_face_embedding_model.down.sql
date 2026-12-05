-- Откат метки модели у векторов лиц.
--
-- Сами векторы не трогаются: откат схемы не должен лишать распознавание
-- данных. Теряется только знание о том, чем вектор посчитан.
DROP INDEX IF EXISTS idx_event_faces_model;
ALTER TABLE known_faces DROP COLUMN IF EXISTS model;
ALTER TABLE event_faces DROP COLUMN IF EXISTS model;
