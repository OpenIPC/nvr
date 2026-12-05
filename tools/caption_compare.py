"""Сравнение зрячих моделей на настоящих снимках событий.

Зачем. Подпись события — единственное место, где оператор читает словами, что
произошло. Модель 3b быстрая, но путает детали; перед тем как менять её на
крупную, нужно увидеть разницу на СВОИХ кадрах: ночных ИК, машин вдалеке, людей
в тени. Тест задаёт один и тот же вопрос тем же промптом, что и сервис подписей
(см. captionPrompt в backend/internal/llm/client.go), и печатает ответ вместе со
временем.

Запуск (на хосте, Ollama доступна на 127.0.0.1:11434):

    python3 tools/caption_compare.py --models qwen2.5vl:3b qwen2.5vl:7b --limit 6

На хосте без Pillow кадр уменьшается через OpenCV — запускать можно и внутри
контейнера детектора:

    docker run --rm --network host --entrypoint python \
        -v /opt/nvr/snapshots:/snaps:ro -v /opt/nvr/tools:/tools:ro \
        nvr-ai-detector /tools/caption_compare.py --dir /snaps
"""
import argparse
import base64
import io
import json
import os
import sys
import time
import urllib.request

# Тот же промпт, что в backend/internal/llm/client.go: иначе сравниваем не то,
# что увидит оператор.
CAPTION_PROMPT = """Опиши кадр с камеры видеонаблюдения одним коротким предложением по-русски, не больше 20 слов.
Укажи, кто или что в кадре, цвет одежды человека или цвет машины и обстановку (двор, дорога, калитка), если она видна.
Не придумывай того, чего не видно. Без вступлений и без кавычек."""

# Тот же предел стороны кадра, что у сервиса подписей (maxCaptionSide в
# backend/internal/llm/client.go). Кадр больше этого предела до модели не
# доходит, и мерить скорость на полном кадре — значит мерить не то.
MAX_SIDE = 800


def shrink(path: str) -> bytes:
    """Уменьшает кадр так же, как shrinkForCaption в бэкенде.

    PIL на хосте может отсутствовать, а в контейнерах детектора есть OpenCV:
    результат тот же — длинная сторона не больше MAX_SIDE, JPEG качества 82.
    """
    try:
        from PIL import Image
    except ImportError:
        Image = None
    if Image is not None:
        src = Image.open(path)
        if max(src.size) <= MAX_SIDE:
            return open(path, "rb").read()
        scale = MAX_SIDE / max(src.size)
        dst = src.resize((int(src.width * scale), int(src.height * scale)))
        buf = io.BytesIO()
        dst.convert("RGB").save(buf, format="JPEG", quality=82)
        return buf.getvalue()

    import cv2
    img = cv2.imread(path)
    if img is None:
        return open(path, "rb").read()
    h, w = img.shape[:2]
    if max(h, w) > MAX_SIDE:
        scale = MAX_SIDE / max(h, w)
        img = cv2.resize(img, (int(w * scale), int(h * scale)))
    return cv2.imencode(".jpg", img, [int(cv2.IMWRITE_JPEG_QUALITY), 82])[1].tobytes()


def caption(base_url: str, model: str, jpeg: bytes, timeout: float = 180.0):
    body = json.dumps({
        "model": model,
        "messages": [{
            "role": "user",
            "content": [
                {"type": "text", "text": CAPTION_PROMPT},
                {"type": "image_url", "image_url": {
                    "url": "data:image/jpeg;base64,"
                           + base64.b64encode(jpeg).decode()}},
            ],
        }],
        "temperature": 0,
        "stream": False,
        "max_tokens": 120,
    }).encode()
    req = urllib.request.Request(
        base_url.rstrip("/") + "/chat/completions", data=body,
        headers={"Content-Type": "application/json"})
    started = time.perf_counter()
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        data = json.load(resp)
    elapsed = time.perf_counter() - started
    text = data["choices"][0]["message"]["content"].strip().replace("\n", " ")
    return text, elapsed


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", default=os.getenv(
        "AI_LLM_BASE_URL", "http://127.0.0.1:11434/v1"))
    ap.add_argument("--models", nargs="+",
                    default=["qwen2.5vl:3b", "qwen2.5vl:7b"])
    ap.add_argument("--limit", type=int, default=6)
    ap.add_argument("--dir", default="/opt/nvr/snapshots",
                    help="каталог со снимками событий")
    args = ap.parse_args()

    paths = []
    for root, _dirs, files in os.walk(args.dir):
        for name in sorted(files):
            if name.endswith(".jpg"):
                paths.append(os.path.join(root, name))
    if not paths:
        print(f"в {args.dir} нет снимков", file=sys.stderr)
        return 1
    # Берём равномерно по всему списку: снимки в каталоге лежат по камерам и
    # датам, и «первые шесть» были бы с одной камеры в одну минуту.
    step = max(1, len(paths) // args.limit)
    paths = paths[::step][: args.limit]

    print(f"снимков: {len(paths)}\n")
    totals = {m: [] for m in args.models}
    for path in paths:
        jpeg = shrink(path)
        print(os.path.relpath(path, args.dir))
        for model in args.models:
            try:
                text, elapsed = caption(args.base_url, model, jpeg)
            except Exception as e:  # noqa: BLE001
                print(f"  {model:16} ОШИБКА: {e}")
                continue
            totals[model].append(elapsed)
            print(f"  {model:16} {elapsed:5.1f} с  {text}")
        print()

    print("итог:")
    for model, times in totals.items():
        if times:
            print(f"  {model:16} среднее {sum(times) / len(times):.1f} с "
                  f"на подпись ({len(times)} кадров)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
