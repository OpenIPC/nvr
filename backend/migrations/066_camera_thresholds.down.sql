-- Откат порогов по камерам.
--
-- Удаляются только добавленные ограничения и колонки: настройки
-- распознавания в целом эта миграция не трогала, и восстанавливать
-- нечего — до неё порог был один на систему.
ALTER TABLE cameras DROP CONSTRAINT IF EXISTS cameras_search_threshold_range;
ALTER TABLE cameras DROP CONSTRAINT IF EXISTS cameras_face_cluster_threshold_range;
ALTER TABLE cameras DROP COLUMN IF EXISTS search_threshold;
ALTER TABLE cameras DROP COLUMN IF EXISTS face_cluster_threshold;
