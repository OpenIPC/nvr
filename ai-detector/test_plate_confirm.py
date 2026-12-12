"""Тесты подтверждения номеров по кадрам.

Главные сценарии — с реальных камер и корпусного замера:

1. Одна и та же машина читается с «гуляющей» длиной: полное чтение и
   усечённое (проглочен последний символ) раньше не складывались в
   одну группу — событием мог стать более слабый усечённый текст.

2. Лучшее чтение выбирается по уверенности с гистерезисом: новое
   чтение занимает место текущего, только когда заметно увереннее.

3. Направление движения считается по центрам рамок и приходит
   кратным 15°, в шкале атрибутики машин (верх кадра — 0°).
"""
import sys
import os

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from dataclasses import dataclass, field, replace

import plate_confirm as pc

failures = []


def check(name, cond, extra=""):
    if cond:
        print(f"  OK   {name} {extra}")
    else:
        print(f"  FAIL {name} {extra}")
        failures.append(name)


@dataclass
class Probe:
    text: str
    confidence: float
    bbox: dict = field(default_factory=dict)


def bbox(x, y):
    return {"x": x, "y": y, "w": 10, "h": 4}


print("\n=== дистанция редактирования ===")
check("равные строки похожи", pc.edit_distance_at_most_one("A123BC77", "A123BC77"))
check("один символ заменён", pc.edit_distance_at_most_one("E217HT14", "E217HT16"))
check("последний символ проглочен",
      pc.edit_distance_at_most_one("A123BC777", "A123BC77"))
check("лишний символ вставлен",
      pc.edit_distance_at_most_one("A123BC77", "A123BC777"))
check("два отличия не похожи", pc.edit_distance_at_most_one("A123BC77", "A123BC66") is False)
check("разные длины на два символа не похожи",
      pc.edit_distance_at_most_one("A123BC775", "A123BC7") is False)

print("\n=== подтверждение подряд ===")
c = pc.PlateConfirm(confirm_frames=2)
ok = c.feed("cam", [Probe("A123BC77", 0.9)], now=1.0)
check("первый кадр не подтверждает", ok == [])
ok = c.feed("cam", [Probe("A123BC77", 0.9)], now=1.4)
check("второй кадр подтверждает", len(ok) == 1 and ok[0].probe.text == "A123BC77")

# Пропуск кадра обнуляет счётчик: подтверждение требует подряд, а не
# накопление, и один кадр текстуры не может дотянуть до события.
c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC77", 0.9)], now=1.0)
c.feed("cam", [Probe("B999XX99", 0.5)], now=1.4)
ok = c.feed("cam", [Probe("A123BC77", 0.9)], now=1.8)
check("разрыв сбрасывает счётчик", ok == [])

print("\n=== усечённое и полное чтение ===")
c = pc.PlateConfirm(confirm_frames=3)
c.feed("cam", [Probe("A123BC77", 0.99)], now=1.0)          # усечённое, но уверенное
c.feed("cam", [Probe("A123BC77", 0.99)], now=1.4)
ok = c.feed("cam", [Probe("A123BC777", 0.93)], now=1.8)     # полное, чуть слабее
check("полное чтение вытесняет усечённое при ничьей",
      len(ok) == 1 and ok[0].probe.text == "A123BC777")

# Явно слабое усечённое чтение не сместит уверенное полное.
c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC777", 0.95)], now=1.0)
ok = c.feed("cam", [Probe("A123BC77", 0.60)], now=1.4)
check("слабое усечённое не смещает полное",
      len(ok) == 1 and ok[0].probe.text == "A123BC777")

print("\n=== гистерезис уверенности ===")
c = pc.PlateConfirm(confirm_frames=3)
c.feed("cam", [Probe("E217HT16", 0.90)], now=1.0)
c.feed("cam", [Probe("E217HT14", 0.91)], now=1.4)
ok = c.feed("cam", [Probe("E217HT16", 0.90)], now=1.8)
check("ничтожный перевес не смещает чтение",
      len(ok) == 1 and ok[0].probe.text == "E217HT16")

c = pc.PlateConfirm(confirm_frames=3)
c.feed("cam", [Probe("E217HT16", 0.70)], now=1.0)
c.feed("cam", [Probe("E217HT16", 0.70)], now=1.4)
ok = c.feed("cam", [Probe("E217HT14", 0.95)], now=1.8)
check("заметный перевес смещает чтение",
      len(ok) == 1 and ok[0].probe.text == "E217HT14")

print("\n=== по одному событию на группу ===")
c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC77", 0.9), Probe("A123BC777", 0.9)], now=1.0)
ok = c.feed("cam", [Probe("A123BC77", 0.9), Probe("A123BC777", 0.9)], now=1.4)
check("двойное чтение — одно событие", len(ok) == 1)

print("\n=== направление ===")
c = pc.PlateConfirm(confirm_frames=2)
p = Probe("A123BC77", 0.9, bbox(0, 100))
p2 = Probe("A123BC77", 0.9, bbox(0, 50))       # вверх по кадру
ok = c.feed("cam", [p], now=1.0)
ok += c.feed("cam", [p2], now=1.4)
ok[-1].probe.bbox = bbox(0, 50)
check("движение вверх — 0°", ok[-1].direction == 0, f"→ {ok[-1].direction}")

c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC77", 0.9, bbox(0, 0))], now=1.0)
ok = c.feed("cam", [Probe("A123BC77", 0.9, bbox(50, 0))], now=1.4)
check("движение вправо — 90°", ok[-1].direction == 90, f"→ {ok[-1].direction}")

c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC77", 0.9, bbox(0, 0))], now=1.0)
ok = c.feed("cam", [Probe("A123BC77", 0.9, bbox(0, 100))], now=1.4)
check("движение вниз — 180°", ok[-1].direction == 180, f"→ {ok[-1].direction}")

c = pc.PlateConfirm(confirm_frames=2)
c.feed("cam", [Probe("A123BC77", 0.9, bbox(100, 0))], now=1.0)
ok = c.feed("cam", [Probe("A123BC77", 0.9, bbox(0, 0))], now=1.4)
check("движение влево — 270°", ok[-1].direction == 270, f"→ {ok[-1].direction}")

print("\n=== гейт движения ждёт незакрытое подтверждение ===")
c = pc.PlateConfirm(confirm_frames=2)
check("пустая камера не ждёт", c.pending("cam", 1.0) is False)
c.feed("cam", [Probe("A123BC77", 0.9)], now=1.0)
check("активная группа ждёт", c.pending("cam", 1.4) is True)
check("через 15с тишины не ждёт", c.pending("cam", 16.0) is False)

print()
if failures:
    print(f"ПРОВАЛЕНО: {len(failures)} — {failures}")
    raise SystemExit(1)
print("Все тесты пройдены")
