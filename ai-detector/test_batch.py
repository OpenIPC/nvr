"""Проверка пакетной детекции против поштучной.

Смысл проверки: пакет не должен менять события. Для одних и тех же кадров
поштучный путь и пакетный обязаны дать одинаковые классы, рамки и — главное —
одинаковые track_id, потому что от track_id зависит пересечение линии.

Запуск в контейнере:
    python test_batch.py /tmp/bench_sub
"""
import os
import sys
import glob
import logging

logging.basicConfig(level=logging.WARNING)

from main import AIDetector  # noqa: E402


def summarize(events):
    return [(e["object_class"], e["track_id"], round(e["confidence"], 3),
             tuple(round(v, 1) for v in e["bbox"].values()))
            for e in events]


def main():
    frames_dir = sys.argv[1] if len(sys.argv) > 1 else "/tmp/bench_sub"
    files = sorted(glob.glob(os.path.join(frames_dir, "*.jpg")))
    if not files:
        print(f"нет кадров в {frames_dir}")
        return 1
    limit = int(os.environ.get("LIMIT", "12"))
    files = files[:limit]
    blobs = [open(f, "rb").read() for f in files]

    det = AIDetector(model_path=os.getenv("MODEL_PATH", "yolov8s.pt"),
                     device=os.getenv("DEVICE", "0"),
                     conf=float(os.getenv("CONFIDENCE", "0.25")),
                     iou=0.5, track=True)

    # Поштучно. Одна и та же камера, кадры по порядку — трек должен идти.
    single = []
    for i, blob in enumerate(blobs):
        ev, _ = det.detect(blob, "cam-one", 1000 + i)
        single.append(summarize(ev))
    ids_single = sorted({e[1] for step in single for e in step if e[1]})

    # Пакетом, в том же порядке и той же камерой (после сброса состояния).
    det.trackers_by_cam.clear()
    det.last_shape.clear()
    batch_items = [("cam-one", blob, 1000 + i) for i, blob in enumerate(blobs)]
    results = det.detect_batch(batch_items)
    batch = [summarize(ev) for ev, _ in results]
    ids_batch = sorted({e[1] for step in batch for e in step if e[1]})

    same = single == batch
    print(f"кадров: {len(files)}")
    print(f"событий поштучно: {sum(len(s) for s in single)}, "
          f"пакетом: {sum(len(s) for s in batch)}")
    print(f"track_id поштучно: {ids_single}")
    print(f"track_id пакетом: {ids_batch}")
    # Две камеры в одном пакете: трекеры не должны мешать друг другу.
    det.trackers_by_cam.clear()
    det.last_shape.clear()
    mixed = []
    for i, blob in enumerate(blobs):
        mixed.append((f"cam-{'ab'[i % 2]}", blob, 2000 + i))
    outs = det.detect_batch(mixed)
    per_cam = {}
    for (cid, _, _), (ev, _) in zip(mixed, outs):
        per_cam.setdefault(cid, []).append(
            [e[1] for e in summarize(ev) if e[1]])
    print("две камеры в пакете:")
    for cid, steps in sorted(per_cam.items()):
        ids = [i for step in steps for i in step]
        print(f"  {cid}: track_id {ids}")

    print("совпадает:", same)
    if not same:
        for i, (a, b) in enumerate(zip(single, batch)):
            if a != b:
                print(f"  кадр {i}: поштучно {a}")
                print(f"  кадр {i}: пакетом  {b}")
    return 0 if same else 2


if __name__ == "__main__":
    sys.exit(main())
