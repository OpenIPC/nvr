"""
Подтверждение номера по кадрам: голоса и выбор лучшего чтения.

Кадр даёт список прочитанных номеров с уверенностью. Каждый следующий
кадр сравнивается с группами предыдущего: похожие чтения относятся к
одной группе, у группы растёт счётчик подряд идущих кадров, и пока
счётчик ниже порога, событие не считается подтверждённым — так
отбрасываются одиночные срабатывания на текстурах.

Чтения одной машины от кадра к кадру отличаются: длина может «гулять»
на один символ (усечённое чтение), символы путаются при движении.
Поэтому похожими считаются и строки равной длины с одним отличием, и
строки с дистанцией редактирования не больше единицы — иначе
усечённое и полное чтение одного номера образуют разные группы, и
событием может стать более слабое из них.

Внутри группы события ждёт лучшее чтение, а не первое: новое чтение
смещает текущее, только если заметно увереннее (гистерезис), а при
спорном соотношении длиннее — полное чтение несёт больше информации,
чем усечённое.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field, replace
from typing import Iterable

# Дробим гистерезис: новое чтение обязано быть в HYSTERESIS раз
# увереннее текущего, чтобы занять его место. Меньше единицы — потому
# что условие записано как «новое * коэффициент > старое»: 0.85 требует
# превосходства примерно на 18%.
HYSTERESIS = 0.85

# Через сколько секунд тишины (ни одной активной группы) гейт движения
# перестаёт экономить и запускает распознавание принудительно.
PENDING_TTL = 10.0


def edit_distance_at_most_one(a: str, b: str) -> bool:
    """Дистанция редактирования между строками не больше единицы.

    В отличие от похожести равных длин, ловит и случай «проглочен
    символ»: чтения одной машины разной длины отличаются ровно этим.
    Номера короткие, поэтому однопроходного прохода достаточно.
    """
    if a == b:
        return True
    if abs(len(a) - len(b)) > 1:
        return False
    if len(a) == len(b):
        return sum(x != y for x, y in zip(a, b)) <= 1
    if len(a) > len(b):
        a, b = b, a
    i = j = diff = 0
    while i < len(a) and j < len(b):
        if a[i] == b[j]:
            i += 1
            j += 1
        else:
            diff += 1
            if diff > 1:
                return False
            j += 1
    return True


def similar_reading(a: str, b: str) -> bool:
    """Похоже ли чтение на уже известное: один символ с любой стороны."""
    return edit_distance_at_most_one(a, b)


@dataclass
class _Group:
    """Один номер в памяти подтверждения.

    best_text / best_conf — текущий кандидат на публикацию; streak —
    сколько кадров подряд группа наблюдается; centers — центры рамок,
    по ним считается направление движения.
    """

    best_text: str
    best_conf: float
    streak: int = 1
    centers: list[tuple[float, float]] = field(default_factory=list)
    seen_at: float = 0.0


@dataclass
class ConfirmedPlate:
    """Подтверждённый номер с выбранным лучшим чтением."""

    probe: object            # PlateProbe с заменённым текстом и уверенностью
    direction: int | None    # движение номера в кадре, градусы, или None


class PlateConfirm:
    """Счётчики подтверждения по камерам.

    Аналог прежних плоских голосов (номер -> сколько кадров подряд),
    но группа хранит лучшее чтение, а не первое. Состояние живёт один
    кадр: неподтвердившаяся группа исчезает, поэтому накопить счётчик
    нельзя — только пронаблюдать номер подряд.
    """

    def __init__(self, confirm_frames: int):
        self.confirm_frames = max(1, int(confirm_frames))
        self._groups: dict[str, list[_Group]] = {}
        self._conf_ema: dict[str, float] = {}

    # -- состояние для гейта движения ------------------------------------

    def pending(self, camera_id: str, now: float) -> bool:
        """Ждёт ли камера следующего кадра для подтверждения.

        Это сообщение гейту движения: пропускать кадр нельзя, пока есть
        шанс закрыть подтверждение — иначе срезаем собственный порог.
        """
        groups = self._groups.get(camera_id)
        if not groups:
            return False
        return any(now - g.seen_at <= PENDING_TTL for g in groups)

    def conf_ema(self, camera_id: str) -> float:
        """Скользящее среднее уверенности чтений камеры.

        База для адаптивной нормы качества: у каждой камеры свой шум,
        и фиксированный порог то режет хорошее, то пропускает хлам.
        Пока используется диагностически; браться за отсечение можно
        только с накопленной статистикой живых камер.
        """
        return self._conf_ema.get(camera_id, 0.0)

    # -- подтверждение ---------------------------------------------------

    def feed(self, camera_id: str, probes: list, now: float) -> list:
        """Принимает чтения кадра, возвращает подтверждённые.

        На выходе — по одному зонду на подтверждённую группу: текст и
        уверенность заменены на лучшие в группе, рамка и атрибуты —
        от зонда текущего кадра. Неподтверждённые и вторые зонды той
        же группы отбрасываются: событие о номере должно быть одно.
        """
        cur_groups: list[_Group] = []
        confirmed: list[tuple[_Group, object]] = []
        prev = self._groups.get(camera_id, [])
        taken: set[int] = set()

        # Существующая группа забирает первый похожий зонд кадра — ровно
        # один на группу. Иначе два варианта одного номера надували бы
        # счётчик за единственный кадр.
        for g in prev:
            for idx, p in enumerate(probes):
                if idx in taken or not similar_reading(p.text, g.best_text):
                    continue
                taken.add(idx)
                g.streak += 1
                g.seen_at = now
                cur_groups.append(g)
                center = _probe_center(p)
                if center is not None:
                    g.centers.append(center)
                decisively_better = p.confidence * HYSTERESIS > g.best_conf
                decisively_worse = g.best_conf * HYSTERESIS > p.confidence
                fuller = len(p.text) > len(g.best_text)
                if decisively_better or not decisively_worse and fuller:
                    g.best_text = p.text
                    g.best_conf = p.confidence
                if g.streak >= self.confirm_frames:
                    confirmed.append((g, p))
                break

        # Зонды, не доставшиеся ни одной группе, начинают новые. Зонд,
        # похожий на уже созданную в этом кадре группу, её не дублирует:
        # усечённое и полное чтение одной машины — один номер, не два.
        for idx, p in enumerate(probes):
            if idx in taken:
                continue
            if any(similar_reading(p.text, g.best_text) for g in cur_groups):
                continue
            g = _Group(p.text, p.confidence, seen_at=now)
            center = _probe_center(p)
            if center is not None:
                g.centers.append(center)
            cur_groups.append(g)

        ema = self._conf_ema.get(camera_id)
        for p in probes:
            if ema is None:
                ema = p.confidence
            else:
                ema = 0.9 * ema + 0.1 * p.confidence
        self._conf_ema[camera_id] = ema if ema is not None else 0.0
        self._groups[camera_id] = cur_groups

        out: list[ConfirmedPlate] = []
        for g, p in confirmed:
            best = replace(p, text=g.best_text, confidence=g.best_conf)
            out.append(ConfirmedPlate(probe=best,
                                      direction=_direction(g.centers)))
        return out


def _probe_center(probe) -> tuple[float, float] | None:
    """Центр рамки зонда в пикселях, если рамка задана."""
    bbox = getattr(probe, "bbox", None)
    if not bbox:
        return None
    try:
        x = float(bbox.get("x", 0)) + float(bbox.get("w", 0)) / 2
        y = float(bbox.get("y", 0)) + float(bbox.get("h", 0)) / 2
    except (TypeError, ValueError):
        return None
    return x, y


def _direction(centers: Iterable[tuple[float, float]]) -> int | None:
    """Направление движения номера по цепочке центров, кратное 15°.

    Угол поворачивается к оси «вверх кадра — 0°, по часовой», как у
    атрибутики машин: потребитель метаданных не должен различать два
    источника направления. Градус приравнивается к ближайшему из
    кратных пятнадцати: точность центров по кадрам зоны невысока, и
    плавная шкала — ложная точность.
    """
    pts = list(centers)
    if len(pts) < 2:
        return None
    x1, y1 = pts[0]
    x2, y2 = pts[-1]
    dx = x2 - x1
    dy = y1 - y2  # в экранных координатах ось Y смотрит вниз
    norm = math.hypot(dx, dy)
    if norm < 1e-9:
        return None
    # арккосинус даёт угол 0..180° от горизонтали; знак по dy различает
    # верх и низ, приводя к полному кругу
    angle = math.degrees(math.acos(max(-1.0, min(1.0, dx / norm))))
    if dy < 0:
        angle = 360.0 - angle
    compass = (90.0 - angle) % 360.0
    return int(round(compass / 15.0) * 15) % 360
