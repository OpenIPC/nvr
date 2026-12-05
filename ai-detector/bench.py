"""Замер скорости детектора на реальных кадрах.

Зачем отдельный скрипт. При подборе модели (n/s/m) и точности (FP32/FP16)
нужны числа, а не ощущения: «кажется, стало быстрее» на 27 камерах
превращается в очередь кадров через час. Скрипт берёт сохранённые снимки,
гоняет детекцию и печатает время на кадр.

Запуск внутри контейнера детектора (там уже есть torch, ultralytics и
модели):

    docker compose exec ai-detector python bench.py --limit 30
    docker compose exec ai-detector python bench.py --model yolov8s.pt --out /tmp/yolov8s.pt

Пути к снимкам берутся из /snapshots или из --dir. Кадры читаются один раз
и переиспользуются: диск не должен влиять на замер.
"""

import argparse
import glob
import os
import statistics
import time

import cv2

from main import AIDetector


def load_frames(directory: str, limit: int) -> list:
    """Читает до `limit` кадров JPEG из каталога (рекурсивно)."""
    paths = sorted(glob.glob(os.path.join(directory, "**", "*.jpg"), recursive=True))
    if not paths:
        raise SystemExit(f"в {directory} нет jpg — укажите каталог через --dir")
    # Берём равномерно по всему списку: так в выборку попадают разные камеры
    # и разное время суток, а не первые тридцать файлов из одной папки.
    step = max(1, len(paths) // limit)
    chosen = paths[::step][:limit]
    frames = []
    for p in chosen:
        img = cv2.imread(p)
        if img is not None:
            frames.append(img)
    return frames


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", default="/snapshots", help="каталог со снимками")
    ap.add_argument("--limit", type=int, default=30, help="сколько кадров мерить")
    ap.add_argument("--warmup", type=int, default=5, help="прогрев, не учитывается")
    ap.add_argument("--model", default=os.getenv("MODEL_PATH", "yolov8n.pt"))
    ap.add_argument("--device", default=os.getenv("AI_DEVICE", "cuda"))
    # Без трекера: так видно, сколько стоит сама модель, а сколько — трекинг
    # (у BYTETracker это оптический поток для компенсации движения камеры).
    ap.add_argument("--no-track", action="store_true", help="мерить без трекера")
    args = ap.parse_args()

    frames = load_frames(args.dir, args.limit)
    det = AIDetector(model_path=args.model, device=args.device,
                     track=not args.no_track)

    # Прогрев: первый вызов всегда дольше — загрузка весов, прогрев ядер,
    # выделение памяти. Без него замер показывает не работу, а старт.
    for i in range(min(args.warmup, len(frames))):
        det.detect(cv2.imencode(".jpg", frames[i])[1].tobytes(), "bench", 0)

    times = []
    total_objects = 0
    for img in frames:
        jpeg = cv2.imencode(".jpg", img)[1].tobytes()
        started = time.perf_counter()
        events, _ = det.detect(jpeg, "bench", 0)
        times.append((time.perf_counter() - started) * 1000)
        total_objects += len(events)

    times.sort()
    p50 = statistics.median(times)
    p95 = times[int(len(times) * 0.95) - 1] if len(times) > 1 else times[0]
    print(f"\nмодель: {args.model}, устройство: {det.device}, "
          f"FP16: {getattr(det, 'half', False)}, трекер: {not args.no_track}")
    print(f"кадров: {len(times)}, объектов найдено: {total_objects}")
    print(f"на кадр: среднее {statistics.mean(times):.1f} мс, "
          f"медиана {p50:.1f} мс, p95 {p95:.1f} мс")
    print(f"пропускная способность: {1000 / p50:.1f} кадров/с (по медиане)")


if __name__ == "__main__":
    main()
