"""Тесты распознавания речи: декодирование звука.

Модель здесь не загружается — она весит сотни мегабайт и качается при
первом запуске. Проверяется то, что ломается тихо: декодирование OGG/Opus
из Telegram. Если ffmpeg не поймёт формат, бот ответит «речь не разобрал»
на любое голосовое, и причина будет неочевидна.

Запуск: python3 test_asr.py
"""
import os
import subprocess
import sys
import tempfile

import numpy as np

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import asr

failures = []


def check(name, condition, detail=""):
    if condition:
        print(f"  ok   {name}")
    else:
        print(f"  FAIL {name} {detail}")
        failures.append(name)


def make_ogg(seconds=1.0, rate=48000):
    """Готовит OGG/Opus с тоном: так выглядит голосовое из Telegram."""
    with tempfile.NamedTemporaryFile(suffix=".ogg", delete=False) as f:
        path = f.name
    cmd = [
        "ffmpeg", "-v", "error", "-y",
        "-f", "lavfi", "-i", f"sine=frequency=440:duration={seconds}:sample_rate={rate}",
        "-c:a", "libopus", "-b:a", "32k", path,
    ]
    proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if proc.returncode != 0:
        # libopus может отсутствовать в сборке ffmpeg — тогда берём WAV:
        # проверка та же, формат контейнера другой.
        os.unlink(path)
        path = path.replace(".ogg", ".wav")
        cmd = [
            "ffmpeg", "-v", "error", "-y",
            "-f", "lavfi", "-i", f"sine=frequency=440:duration={seconds}:sample_rate={rate}",
            "-c:a", "pcm_s16le", path,
        ]
        subprocess.run(cmd, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    with open(path, "rb") as f:
        data = f.read()
    os.unlink(path)
    return data


print("== декодирование звука ==")
raw = make_ogg(seconds=1.0)
check("файл создан", len(raw) > 1000, f"байт: {len(raw)}")

samples, duration = asr.decode_to_pcm(raw)
check("частота 16 кГц", abs(duration - 1.0) < 0.15, f"длительность: {duration:.2f} с")
check("моно", samples.ndim == 1, f"размерность: {samples.ndim}")
check("есть звук", float(np.abs(samples).max()) > 0.05, f"пик: {float(np.abs(samples).max()):.3f}")
check("значения в диапазоне", float(np.abs(samples).max()) <= 1.0)

print("== мусор вместо звука ==")
try:
    asr.decode_to_pcm(b"not an audio file at all")
    check("мусор отвергнут", False)
except ValueError as e:
    check("мусор отвергнут", "декодировать" in str(e), str(e))

print("== пустой вход ==")
samples, duration = asr.decode_to_pcm(b"")
check("пустой вход даёт пусто", samples.size == 0 and duration == 0.0)

print("== выбор устройства ==")
cpu = asr.SpeechRecognizer(model_name="tiny", device="cpu")
check("на процессоре одна попытка", cpu._attempts() == [("cpu", "int8")], str(cpu._attempts()))

cuda = asr.SpeechRecognizer(model_name="tiny", device="cuda")
attempts = cuda._attempts()
check("на видеокарте есть откат на процессор",
      attempts[0][0] == "cuda" and attempts[-1][0] == "cpu", str(attempts))
# Тип вычислений должен быть из поддерживаемых: на P100 float16 недоступен,
# и модель молча уходила на процессор.
try:
    import ctranslate2
    supported = ctranslate2.get_supported_compute_types(attempts[0][0])
    check("тип вычислений поддержан", attempts[0][1] in supported,
          f"{attempts[0][1]} не из {sorted(supported)}")
except ImportError:
    pass
except Exception:
    # Драйвера CUDA в тестовом контейнере может не быть — тогда список
    # типов недоступен, и проверять нечего.
    check("при недоступной CUDA выбран float32", attempts[0][1] == "float32",
          str(attempts))

not_ready = asr.SpeechRecognizer(model_name="tiny", device="cpu")
try:
    not_ready.transcribe(b"data")
    check("без модели распознавание отвергнуто", False)
except RuntimeError as e:
    check("без модели распознавание отвергнуто", "не загружена" in str(e), str(e))

print()
if failures:
    print(f"провалено: {len(failures)}")
    for name in failures:
        print(f"  - {name}")
    sys.exit(1)
print("все проверки пройдены")
