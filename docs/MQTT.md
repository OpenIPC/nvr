# MQTT-шина

NVR публикует свои события и состояния в MQTT в формате, совместимом
с Frigate: те же имена полей и виды сообщений, но темы под префиксом
`nvr/`. Всё, что уже написано под MQTT Frigate (автоматизации Home
Assistant, скрипты, сторонние потребители), работает после смены префикса.

MQTT — это **шина**, а не источник сущностей Home Assistant. Frigate тоже
не публикует discovery: сущности в HA создаёт отдельная интеграция.
У нас это `custom_components/openipc_nvr` (REST), и она продолжает
работать независимо.

---

## 1. Настройка

Подключение задаётся переменными окружения бэкенда (обычно в `.env`):

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `MQTT_URL` | пусто | Адрес брокера, например `mqtt://192.168.22.111:1883`. Пусто выключает шину целиком. Учётные данные можно вписать в адрес: `mqtt://user:pass@host:1883`. |
| `MQTT_TOPIC_PREFIX` | `nvr` | Корень тем. |
| `MQTT_CLIENT_ID` | `nvr-<hostname>` | Идентификатор клиента у брокера. |
| `MQTT_CONTROL_ENABLED` | `false` | Включает управляющие `set`-топики. |
| `MQTT_ACCESS_ENABLED` | `false` | Публикует события СКУД (имена людей, номера карт) в `nvr/access`. |
| `MQTT_STATS_INTERVAL` | `60` | Период статистики, секунды. |
| `MQTT_AUDIO_OFF_DELAY` | `30` | Через сколько секунд после звука публикуется `OFF`. |
| `MQTT_EVENT_TTL` | `600` | Через сколько секунд событие закрывается, если клип так и не сохранился. |

Шина выключается пустым `MQTT_URL` — это штатное состояние установки
без брокера.

Если брокер требует пароль, он указывается только в `MQTT_URL`. В логи
адрес не попадает.

**О шифровании.** `mqtt://` передаёт данные открытым текстом: снимки
камер, имена людей и пароль брокера видит любой в том же сегменте сети.
Обычный (`mqtt://`) вариант допустим только для доверенной локальной
сети. Если брокер за её пределами, используйте `mqtts://` с проверенным
сертификатом (системные корни).

**О командах.** Не публикуйте управляющие сообщения с флагом retain:
брокер повторяет их при каждой подписке, и NVR применил бы старую команду
после перезапуска. NVR такие повторы игнорирует, но другие потребители
могут не уметь.

---

## 2. Общие темы

| Тема | Значение |
|---|---|
| `nvr/available` | `online` при запуске, `stopped` при штатной остановке, `offline` — брокер публикует сам при обрыве (Will). Retained. |
| `nvr/events` | Журнал событий объектов: `new`, `update`, `end`. |
| `nvr/tracked_object_update` | Обновления уже известного события: `description`, `face`, `lpr`. |
| `nvr/reviews` | Review-элементы: `new`, `update`, `end`. |
| `nvr/stats` | Статистика сервера (подмножество полей Frigate). Retained. |
| `nvr/camera_activity` | Состояние камер в ответ на команду `nvr/onConnect`. |
| `nvr/access` | События СКУД (дверь, карта, человек, результат доступа). Публикуются только при `MQTT_ACCESS_ENABLED=true`: имена и номера карт требуют отдельного согласия и ACL на чтение темы. |

---

## 3. Темы камер

Камера в темах обозначается slug-ом имени: строчные латинские буквы
(кириллица транслитерируется), цифры и `_`. `Прихожая` → `prihozhaya`,
`Front Door` → `front_door`. Пустое имя даёт `cam_<8 символов UUID>`,
совпадение имён двух камер разрешается суффиксом из UUID.

Переименование камеры меняет темы (у Frigate переименование камеры в
конфиге делает то же самое). Старые retained-топики в этом запуске
очищаются; после перезапуска старый slug уже неизвестен, и его нужно
удалить вручную.

| Тема | Значение |
|---|---|
| `nvr/<cam>/<class>` | Число объектов класса. Retained. |
| `nvr/<cam>/<class>/active` | То же для активных объектов. Retained. |
| `nvr/<cam>/<class>/snapshot` | JPEG последнего объекта класса. Retained. |
| `nvr/<cam>/audio/<class>` | `ON` при звуке класса, `OFF` после задержки. Retained. |
| `nvr/<cam>/audio/all` | `ON`, пока активен любой звук. Retained. |
| `nvr/<cam>/audio/dBFS` | Громкость последнего звукового события. |
| `nvr/<cam>/status/detect` | `online`, `offline` или `disabled`. |
| `nvr/<cam>/status/record` | То же для записи. |
| `nvr/<cam>/status/audio` | То же для аудиодетекции. |
| `nvr/<cam>/detect/state` | `ON`/`OFF`. Retained. |
| `nvr/<cam>/recordings/state` | `ON`/`OFF`. Retained. |
| `nvr/<cam>/snapshots/state` | `ON`/`OFF`. Retained. |
| `nvr/<cam>/audio/state` | `ON`/`OFF`. Retained. |
| `nvr/<cam>/motion/state` | `ON`/`OFF`. Retained. |
| `nvr/<cam>/motion` | `ON` при событии движения, `OFF` после задержки. |
| `nvr/<cam>/ptz` | Команды: `preset_<имя>`, `MOVE_LEFT/RIGHT/UP/DOWN`, `ZOOM_IN/OUT`, `STOP`. |
| `nvr/<cam>/ptz_autotracker/state` | `ON`/`OFF`. |
| `nvr/<cam>/ptz_autotracker/active` | `ON`, пока идёт слежение за целью. |

Событие движения (`object_class: motion`) публикуется только в
`nvr/<cam>/motion` и не попадает в `nvr/events`/`nvr/reviews`: у Frigate
движение тоже не является событием объекта.

`status` отличается от `state`: `state` — включена ли функция,
`status` — доступна ли она сейчас (камера на связи и функция включена).
`disabled` означает «камера на связи, но функция выключена», `offline` —
«камеры нет». Камера со статусом `recording` считается на связи.

Ограничение счётчиков: детектор не присылает пустой кадр, когда в сцене
никого нет, поэтому счётчик класса гаснет не мгновенно, а через 10 секунд
тишины (или сразу при офлайне камеры и выключенной детекции). Retained-
значения прошлого запуска сбрасываются в 0 при старте.

---

## 4. Управление (`set`)

Работает только при `MQTT_CONTROL_ENABLED=true`. Значения `ON`/`OFF`.

| Тема | Действие |
|---|---|
| `nvr/<cam>/detect/set` | Включить/выключить детекцию. |
| `nvr/<cam>/recordings/set` | `ON` включает запись по событиям, `OFF` выключает. |
| `nvr/<cam>/snapshots/set` | Сохранение снимков. |
| `nvr/<cam>/audio/set` | Аудиодетекция. |
| `nvr/<cam>/motion/set` | Приём событий движения от камеры. |
| `nvr/<cam>/ptz_autotracker/set` | Слежение PTZ за человеком. |
| `nvr/<cam>/ptz` | Команды PTZ (см. выше). |

Управление меняет те же настройки в базе, что и интерфейс: они
переживают перезапуск. Авторизация топиков — задача ACL брокера.

---

## 5. `nvr/events`

```json
{
  "type": "new",
  "before": { "...": "..." },
  "after": {
    "id": "6f0c2c4e-...",
    "camera": "dvor",
    "camera_id": "11111111-...",
    "frame_time": 1765300000.5,
    "snapshot": {
      "frame_time": 1765300000.5,
      "box": [10, 20, 40, 60],
      "area": 1200,
      "region": [10, 20, 40, 60],
      "score": 0.9,
      "attributes": []
    },
    "label": "person",
    "sub_label": null,
    "top_score": 0.9,
    "false_positive": false,
    "start_time": 1765300000.5,
    "end_time": null,
    "score": 0.9,
    "box": [10, 20, 40, 60],
    "area": 1200,
    "ratio": 0.75,
    "region": [10, 20, 40, 60],
    "current_zones": [],
    "entered_zones": [],
    "thumbnail": null,
    "has_snapshot": true,
    "has_clip": false,
    "active": true,
    "stationary": false,
    "motionless_count": 0,
    "position_changes": 0,
    "attributes": {},
    "current_attributes": [],
    "recognized_license_plate": null,
    "recognized_license_plate_score": null
  }
}
```

Жизненный цикл:

- `new` — событие сохранено. `before` повторяет `after` (как у Frigate).
- `update` — появилась подпись модели (`attributes.description`) или
  сохранился клип (`has_clip: true`).
- `end` — клип сохранён (`end_time` — конец клипа) или истёк
  `MQTT_EVENT_TTL` (запись выключена). `update` после `end` не
  публикуется.

Поля, которых у NVR нет (`thumbnail`, зоны, stationary, скорости),
передаются пустыми значениями, а не выдуманными.

---

## 6. `nvr/access`

Плоский объект: `id`, `door_id`, `controller_id`, `person_name`,
`card_number`, `access_granted`, `timestamp`, `camera`, `snapshot_url`.
Аналога у Frigate нет, поэтому это наш контракт.

---

## 7. Чего нет и почему

| Тема Frigate | Почему нет |
|---|---|
| `frigate/restart` | Нет безопасного аналога: перезапуск сервера делает агент на хосте. |
| `profile/*`, `notifications/*` | У NVR нет профилей и системы уведомлений Frigate. |
| `<cam>/audio/rms`, `audio/transcription` | ASR в NVR не работает непрерывно. |
| `<cam>/enabled/*` | Нет выключателя камеры целиком (есть детекция и запись). |
| `<cam>/birdseye*`, `improve_contrast`, `motion_threshold`, `motion_contour_area`, `motion_mask`, `object_mask`, `zone` | Этих функций в NVR нет. |
| `<cam>/review_alerts/*`, `review_detections/*`, `review_status` | Review в NVR не хранится; `nvr/reviews` строится из событий. |
| `<cam>/notifications/*`, `object_descriptions`, `review_descriptions`, `classification` | Нет соответствующих подсистем. |
| `<zone>/<object>` | Именованных зон в NVR нет. |
| `frigate/stats` целиком | Публикуется подмножество: `cpu_usages`, `service`, `cameras`. |

---

## 8. Проверка

Подписка на все темы (пароль не нужен, если брокер без авторизации):

```bash
mosquitto_sub -h 192.168.22.111 -t 'nvr/#' -v
```

При движении перед камерой должны появиться `nvr/events` с `type: new`,
счётчики `nvr/<cam>/person`, а после сохранения клипа — `update` и `end`.
