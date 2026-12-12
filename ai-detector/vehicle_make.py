"""Атрибутика машины по кропу — движок mm2.

Включается PLATE_VEHICLE_MAKE=mm2; без переменной стек не меняется.
Модель global_mm2 считает по кропу сразу всё: пару «марка + модель»
(один софтмакс на 1234 пары, тип кузова — из таблицы пар), цвет
(9 классов), ракурс (Front/Rear — машина видна спереди или сзади),
направление движения в градусах и год выпуска интервалом. Таблицы в
model_ids.json: пары [id, марка, модель, тип кузова] и список лет.
Кроп на все головы один, инференс один.

Замер на корпусе 600 кадров: марка верна в 60.5% топ-1, пара
«марка + модель» — в 39.5%; уверенность при этом калибрована —
0.70 в среднем у верных марок против 0.42 у неверных, поэтому порог
0.5 (PLATE_MM2_THRESHOLD) отсекает большую часть ошибок. Порог
относится только к марке/модели/типу кузова; цвет, ракурс,
направление и год публикуются всегда, с сырыми оценками — отсеивать
их по уверенности достанётся читателю метаданных, а не движку.
Атрибуты необязательны: сбой движка или слабая уверенность оставляют
событие о номере без полей машины.

Веса и таблицы в репозиторий и образ не входят, кладутся в том
plate_models в /app/models/mm2/:
  saved_model.xml + saved_model.bin — инференс (~22 МБ);
  model_ids.json — таблицы пар и лет.
Принести их можно руками или автоматикой: при заданном
PLATE_MM2_MODEL_URL ensure_mm2_model качает файлы в фоне
(раздел «авто-доставка» внизу модуля).
"""
from __future__ import annotations

import hashlib
import json
import logging
import math
import os
import time
import urllib.request
from dataclasses import dataclass

import cv2
import numpy as np

logger = logging.getLogger("ai-detector.vehicle_make")

# --- контракт модели ---------------------------------------------------------
# Вход: кроп машины BGR — приводится к входу в letterbox (ниже).
INPUT_SIZE = 224
# Выход: пять голов. make_model_softmax [n, 1234] — один софтмакс на
# все пары, поэтому марка не выбирается отдельно от модели: назвать
# движок может только пару из model_ids.json (бренда в таблице нет —
# марки не будет; замер показал, что Jaecoo и Haval F7 в таблице
# отсутствуют). Запись пары: [id, марка, модель, тип кузова].
OUTPUT_NAME = "make_model_softmax"
# Остальные головы: цвет, ракурс, направление и год.
COLOR_OUTPUT = "color_softmax"
ORIENTATION_OUTPUT = "orientation_softmax"
DIRECTION_OUTPUT = "direction"    # [ux, uy, kappa] — см. decode_direction
YEAR_OUTPUT = "year"             # [mu, log_sigma] — см. decode_year
# Классы цветом и ракурсом, в порядке выходов софтмаксов.
COLOR_CLASSES = ("black", "blue", "brown", "green", "red",
                 "silver", "white", "yellow", "unknown")
ORIENTATION_CLASSES = ("Front", "Rear", "Unknown")
# Запас года: mu ± K·sigma в индексах таблицы лет.
YEAR_RANGE_K = 2.0
# В событие уходит одна пара: марка в событии одна, списки кандидатов
# (как у OCR) тут не нужны.
TOP_N = 1


def letterbox(crop: np.ndarray, size: int = INPUT_SIZE) -> np.ndarray:
    """Приводит кроп к size×size, сохраняя пропорции; поля чёрные.

    Так модель обучена: растягивать кроп в квадрат нельзя. Совпадение
    с эталонной реализацией проверено побитово — см. тесты.
    """
    h, w = crop.shape[:2]
    ratio = size / max(h, w)
    nh, nw = int(h * ratio), int(w * ratio)
    resized = cv2.resize(crop, (nw, nh), interpolation=cv2.INTER_LINEAR)
    dh, dw = size - nh, size - nw
    return cv2.copyMakeBorder(
        resized, dh // 2, dh - dh // 2, dw // 2, dw - dw // 2,
        cv2.BORDER_CONSTANT, value=(0, 0, 0))


def top_make_model(probs: np.ndarray,
                   pairs: list[list]) -> list[tuple[str, str, str, float]]:
    """Лучшие пары (марка, модель, тип кузова, уверенность).

    pairs — таблица из model_ids.json: записи [id, марка, модель, тип].
    Число пар обязано совпадать с шириной софтмакса: рассинхрон значит,
    что веса и таблица от разных версий модели, и это ошибка загрузки,
    а не плохое чтение.
    """
    if len(pairs) != len(probs):
        raise RuntimeError(
            f"таблица пар ({len(pairs)}) не совпадает с софтмаксом "
            f"({len(probs)}): "
            "веса и model_ids.json от разных версий mm2")
    order = np.argsort(probs)[::-1][:TOP_N]
    # Оценку не округляем: 0.4996 после округления до трёх знаков
    # превращается в 0.5 и проходит порог, который должен браковать.
    # Поймано на сверке с эталонной реализацией.
    return [(str(pairs[i][1]), str(pairs[i][2]),
             str(pairs[i][3]), float(probs[i]))
            for i in order]


def decode_direction(raw) -> tuple[int, float]:
    """[ux, uy, kappa] → (направление 0–359°, уверенность).

    Градус — угол единичного вектора головы direction: atan2(ux, uy)
    по часовой стрелке от направления «вверх кадра». Уверенность —
    tanh(kappa): кучность распределения вокруг вектора. Формулы из
    эталонной реализации; калибровка по эксплуатационным замерам не
    проводилась, направление считается предварительным.
    """
    ux, uy, kappa = float(raw[0]), float(raw[1]), float(raw[2])
    deg = int(math.degrees(math.atan2(ux, uy)) % 360)
    return deg, math.tanh(kappa)


def decode_year(raw, years: list) -> tuple[int, int, float]:
    """[mu, log_sigma] → (год от, год до, уверенность).

    mu и sigma живут в индексах таблицы лет model_ids.json; диапазон —
    mu ± YEAR_RANGE_K·sigma, уверенность — вероятность нормального
    закона попасть в диапазон. Год 0 — служебное значение таблицы,
    означает «до 2000». Как направление, предварительное.
    """
    mu, log_sigma = float(raw[0]), float(raw[1])
    sigma = math.exp(log_sigma)
    lo = min(max(int(round(mu - YEAR_RANGE_K * sigma)), 0), len(years) - 1)
    hi = min(max(int(round(mu + YEAR_RANGE_K * sigma)), 0), len(years) - 1)
    conf = math.erf(0.5 / (math.sqrt(2) * sigma)) if sigma > 1e-12 else 1.0
    return int(years[lo]), int(years[hi]), conf


@dataclass
class VehicleAttrs:
    """Всё, что mm2 говорит о машине; пустое поле — «не определено».

    Порог читателя относится к марке/модели/типу кузова вместе;
    цвет, ракурс, направление и год читаются независимо и приходят с
    сырыми оценками.
    """

    make: str = ""
    model: str = ""
    body_type: str = ""
    make_confidence: float = 0.0
    color: str = ""
    color_confidence: float = 0.0
    orientation: str = ""
    orientation_confidence: float = 0.0
    direction: int | None = None
    direction_confidence: float = 0.0
    year_from: int | None = None
    year_to: int | None = None
    year_confidence: float = 0.0

    def metadata(self) -> dict:
        """Поля для метаданных события: только определённые.

        Округление оценок — здесь, на публикации: ридер обязан отдавать
        сырые значения, чтобы порог срабатывал до округления.
        """
        out: dict = {}
        if self.make:
            out["make"] = self.make
            out["model"] = self.model
            out["body_type"] = self.body_type
            out["make_confidence"] = round(self.make_confidence, 4)
        if self.color:
            out["color"] = self.color
            out["color_confidence"] = round(self.color_confidence, 4)
        if self.orientation:
            out["orientation"] = self.orientation
            out["orientation_confidence"] = round(
                self.orientation_confidence, 4)
        if self.direction is not None:
            out["direction"] = self.direction
            out["direction_confidence"] = round(
                self.direction_confidence, 4)
        if self.year_from is not None:
            out["year_from"] = self.year_from
            out["year_to"] = self.year_to
            out["year_confidence"] = round(self.year_confidence, 4)
        return out


# --- сам ридер --------------------------------------------------------------
class MakeModelReader:
    """OpenVINO-инференс mm2, один вызов read(crop) на кроп машины.

    Импорт openvino внутри __init__: тесты бегают без него.
    """

    def __init__(self, model_path: str, ids_path: str,
                 threshold: float = 0.5):
        from openvino.runtime import Core

        net = Core().compile_model(model_path, "CPU")
        ports = {out.get_any_name(): out for out in net.outputs}
        if OUTPUT_NAME not in ports:
            raise RuntimeError(
                f"в модели mm2 нет выхода {OUTPUT_NAME}: {list(ports)}")
        with open(ids_path) as f:
            ids = json.load(f)
        self.pairs = ids["models"]
        self.years = ids.get("years") or [0] + list(range(2000, 2027))
        self.net = net
        self.mm_port = ports[OUTPUT_NAME]
        # Остальные головы не требуются жёстко: чтение переживёт веса
        # без части голов, атрибуты несуществующих голов останутся
        # пустыми. Каких голов нет — видно в журнале старта.
        self.color_port = ports.get(COLOR_OUTPUT)
        self.orientation_port = ports.get(ORIENTATION_OUTPUT)
        self.direction_port = ports.get(DIRECTION_OUTPUT)
        self.year_port = ports.get(YEAR_OUTPUT)
        self.threshold = threshold
        logger.info("mm2: головы %s", ", ".join(sorted(ports)))

    def read(self, crop: np.ndarray) -> VehicleAttrs:
        """Кроп машины BGR → атрибутика VehicleAttrs.

        Марка/модель/тип кузова ниже порога — пустые, остальное
        возвращается как есть с сырыми оценками. Пустой кроп —
        пустые атрибуты без инференса. Ошибка инференса
        пробрасывается: сбой кропа не должен выглядеть как «машина
        без атрибутов».
        """
        if crop is None or crop.shape[0] < 1 or crop.shape[1] < 1:
            return VehicleAttrs()
        # letterbox-224, BGR→RGB, /255 — контракт входа mm2.
        batch = np.ascontiguousarray(
            letterbox(crop)[:, :, ::-1].astype(np.float32) / 255.0)[None]
        res = self.net(batch)
        make, model, body_type, conf = top_make_model(
            res[self.mm_port][0], self.pairs)[0]
        attrs = VehicleAttrs()
        if conf >= self.threshold:
            attrs.make, attrs.model = make, model
            attrs.body_type, attrs.make_confidence = body_type, conf
        if self.color_port is not None:
            probs = res[self.color_port][0]
            i = int(np.argmax(probs))
            # Класс unknown — отказ модели, а не цвет.
            if COLOR_CLASSES[i] != "unknown":
                attrs.color = COLOR_CLASSES[i]
                attrs.color_confidence = float(probs[i])
        if self.orientation_port is not None:
            probs = res[self.orientation_port][0]
            i = int(np.argmax(probs))
            if ORIENTATION_CLASSES[i] != "Unknown":
                attrs.orientation = ORIENTATION_CLASSES[i]
                attrs.orientation_confidence = float(probs[i])
        if self.direction_port is not None:
            attrs.direction, attrs.direction_confidence = decode_direction(
                res[self.direction_port][0])
        if self.year_port is not None:
            attrs.year_from, attrs.year_to, attrs.year_confidence = \
                decode_year(res[self.year_port][0], self.years)
        return attrs


# --- авто-доставка файлов движка --------------------------------------------
def files_complete(model_path: str, ids_path: str) -> bool:
    """Все ли три файла движка на месте: xml, парный bin и таблица пар.

    Один xml — не готовность: закачка идёт тремя файлами, и xml без
    пары означает «качается», а не «скачано». По тому же критерию
    _read_vehicle в recognition.py решает, самоисправится ли ошибка
    загрузки: «отключено до перезапуска» ставится только при полном
    наборе файлов.
    """
    return all(os.path.exists(p) for p in (
        model_path,
        os.path.splitext(model_path)[0] + ".bin",
        ids_path))


def mm2_plan() -> list[tuple[str, str]]:
    """Файлы закачки: (имя в источнике, локальный путь).

    Имя в источнике не выводится из локального имени: базовый URL
    отдаёт три канонических файла, а локальные пути настраиваются
    переменными и могли быть оператором переименованы. xml — последним:
    частично укомплектованный каталог без xml не выглядит готовым ни
    для человека, ни для загрузчика.
    """
    xml = os.getenv("PLATE_MM2_MODEL", "/app/models/mm2/saved_model.xml")
    return [
        ("model_ids.json",
         os.getenv("PLATE_MM2_IDS", "/app/models/mm2/model_ids.json")),
        ("saved_model.bin", os.path.splitext(xml)[0] + ".bin"),
        ("saved_model.xml", xml),
    ]


def _digest_map() -> dict[str, str]:
    """PLATE_MM2_SHA256 в виде {имя файла в источнике: хеш}.

    Формат — «имя=хеш» через пробел. Пустая переменная — проверка
    выключена: файлы, принесённые руками, идут без хешей.
    """
    digests: dict[str, str] = {}
    for item in os.getenv("PLATE_MM2_SHA256", "").split():
        name, sep, value = item.partition("=")
        if sep:
            digests[name] = value
    return digests


def _fetch(url: str, path: str, sha256: str | None) -> bool:
    """Скачивание в два хода: временный файл, потом замена. True — успех.

    Качать сразу в конечное имя нельзя: обрыв связи оставит битый файл,
    а следующий старт принимает существование файла за «скачано».
    Временное имя фиксированное и в том же каталоге: os.replace атомарен
    только внутри одной файловой системы, а обрывок прошлой попытки
    перезаписывается, а не копится.
    """
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".part"
    digest = hashlib.sha256()
    try:
        # Таймаут на операцию чтения, а не на закачку целиком: канал
        # может быть медленным, но живым.
        with urllib.request.urlopen(url, timeout=30) as src, \
                open(tmp, "wb") as dst:
            while True:
                chunk = src.read(65536)
                if not chunk:
                    break
                dst.write(chunk)
                digest.update(chunk)
        if sha256 and digest.hexdigest() != sha256:
            # Несовпавший хеш — не сетевой сбой: источник отдаёт не те
            # файлы, повторять бессмысленно. Файл не публикуем,
            # предупреждение называет причину оператору.
            raise ValueError(
                f"ожидали sha256 {sha256}, получили {digest.hexdigest()}")
        os.replace(tmp, path)
        logger.info(f"mm2: загружен {os.path.basename(path)}")
        return True
    except Exception as e:
        if os.path.exists(tmp):
            os.unlink(tmp)
        logger.warning(f"mm2: не удалось скачать {url}: {e}")
        return False


def download_missing() -> bool:
    """Один заход закачки недостающих файлов. True — полный набор.

    Выделен из цикла повторов ensure_mm2_model: одиночный заход
    проверяется в тестах, не дожидаясь пауз между попытками.
    """
    url = os.getenv("PLATE_MM2_MODEL_URL", "").rstrip("/")
    plan = mm2_plan()
    if all(os.path.exists(path) for _, path in plan):
        return True
    if not url:
        # Источник не задан — это настройка «файлы принесут руками»,
        # а не сбой.
        return False
    digests = _digest_map()
    for name, path in plan:
        if os.path.exists(path):
            continue
        if not _fetch(f"{url}/{name}", path, digests.get(name)):
            return False
    return True


def ensure_mm2_model() -> None:
    """Фоновая закачка файлов движка с повторами, до полного набора.

    Ридер скачивать не умеет, а канал до источника может быть недоступен
    именно в момент старта; без повторов движок остался бы выключенным
    до перезапуска контейнера. Пауза растёт от минуты до десяти, чтобы
    надолго упавший источник не писал в журнал поминутно.
    """
    if not os.getenv("PLATE_MM2_MODEL_URL", ""):
        return
    delay = 60
    while not download_missing():
        time.sleep(delay)
        delay = min(delay * 2, 600)
