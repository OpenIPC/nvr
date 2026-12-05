-- Пороги распознавания, заданные на камеру.
--
-- Порог сравнения один на всю систему — и это неверно. Ракурс, высота,
-- освещение и объектив у камер разные: на камере у ворот лицо видно
-- анфас и крупно, а на камере в глубине двора — наклонённым и мелким.
-- Один порог в такой паре либо склеивает двух разных людей (дробление
-- неопознанных в одну группу) на «лёгкой» камере, либо дробит одного
-- человека на десятки групп на «трудной».
--
-- Поэтому у камеры появляются два необязательных порога. NULL означает
-- «как в общих настройках распознавания»: не заданный порог не должен
-- превращаться в ноль.
--
-- face_cluster_threshold — порог группировки НЕОПОЗНАННЫХ лиц на этой
-- камере. Сравнение лиц с разными камерами по-прежнему идёт по общему
-- порогу: там разные ракурсы, и местный порог одной камеры к ним не
-- относится.
--
-- search_threshold — порог поиска по смыслу для кадров этой камеры.
-- Косинус CLIP зависит от того, что вообще попадает в кадр: в тёмном
-- коридоре он systematically ниже, и общий порог отсекает всё.
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS face_cluster_threshold REAL;

ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS search_threshold REAL;

-- Ограничения диапазона: порог — это косинус, он лежит в 0..1. Значения
-- вне диапазона означали бы «ничего не найдётся» или «найдётся всё», и
-- ловить это в интерфейсе поздно.
ALTER TABLE cameras
    DROP CONSTRAINT IF EXISTS cameras_face_cluster_threshold_range;
ALTER TABLE cameras
    ADD CONSTRAINT cameras_face_cluster_threshold_range
    CHECK (face_cluster_threshold IS NULL
           OR (face_cluster_threshold >= 0 AND face_cluster_threshold <= 1));

ALTER TABLE cameras
    DROP CONSTRAINT IF EXISTS cameras_search_threshold_range;
ALTER TABLE cameras
    ADD CONSTRAINT cameras_search_threshold_range
    CHECK (search_threshold IS NULL
           OR (search_threshold >= 0 AND search_threshold <= 1));
