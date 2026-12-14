# Внешнее объектное хранилище (S3) для архива

Сервер NVR умеет держать видеоархив не только на своём диске: в настройках
сервера есть режим хранения **S3**. Тогда записи и снимки уходят на отдельную
машину, а на самой NVR остаются база, события и живые потоки.

Этот документ — про такую машину-хранилище: как её поднять, чем она
отличается от обычной NVR и что проверить, если архив не пишется.

## Почему SeaweedFS, а не MinIO

Раньше в комплекте был MinIO, но **публичные образы MinIO убраны из всех
реестров** — Docker Hub, quay.io и ghcr.io отвечают `pull access denied` на
любой тег. Проверить это можно одной командой:

```bash
docker pull minio/minio      # pull access denied
```

Поэтому в комплекте идёт **SeaweedFS** в режиме S3-шлюза: тот же S3 API,
один контейнер, проверено на стенде — создание бакета, загрузка объекта,
выдача по подписанной ссылке (`presign`), удаление. Наш бэкенд работает с
ним через тот же клиент MinIO Go SDK, лог при старте:

```
INF connected to minio bucket=nvr-recordings endpoint=192.168.1.51:9000
```

Имя сервиса в `docker-compose.yml` осталось `minio` (профиль `minio`,
ключи `MINIO_*`) — намеренно, чтобы старые команды и установщик продолжали
работать.

## Что нужно на машине-хранилище

| Требование | Значение |
|---|---|
| Процессор и память | минимальные: хранилище почти не считает, только пишет на диск |
| Диск | отдельный и большой: 1 ТБ даёт около 200 часов архива с четырёх 4K-камер |
| Сеть | гигабит: один час 4K-записи — это 8–10 ГБ |

**Отдельный диск — не формальность.** Если хранилище делит диск с архивом
самой NVR, они начинают мешать друг другу: автоочистка NVR считает занятость
раздела и может удалить записи из-за того, что место занял S3, и наоборот.

## Установка

1. В `.env` машины-хранилища задайте ключи (они же нужны каждой NVR):

```bash
# Ключи доступа. Сгенерируйте свои, не оставляйте minioadmin.
MINIO_ACCESS_KEY=NQHoxpquCY3KAlzp
MINIO_SECRET_KEY=<32+ символа>
# Каталог данных. На машине, где есть NVR, отведите диск, отличный от
# архива NVR (например /nvr/disk1/s3).
S3_DATA_DIR=/nvr/disk1/s3
# Адрес прослушивания. 0.0.0.0 — принимать архив с других машин.
S3_BIND=0.0.0.0
# Размер файла тома, МБ.
S3_VOLUME_MB=1024
```

2. Поднимите сервис:

```bash
docker compose --profile minio up -d minio
docker compose logs -f minio | grep "S3 API"
# Start Seaweed S3 API Server 30GB 3.80 ... at http port 9000
```

3. Создайте бакет. Проще всего на самой NVR: бэкенд создаёт его сам при
первом подключении. Если хочется проверить руками:

```bash
docker run --rm --network host \
  -e AWS_ACCESS_KEY_ID=$MINIO_ACCESS_KEY \
  -e AWS_SECRET_ACCESS_KEY=$MINIO_SECRET_KEY \
  -e AWS_DEFAULT_REGION=us-east-1 \
  -e AWS_REQUEST_CHECKSUM_CALCULATION=when_required \
  amazon/aws-cli --endpoint-url http://192.168.1.51:9000 s3 mb s3://nvr-recordings
```

`AWS_REQUEST_CHECKSUM_CALCULATION=when_required` важен: без него aws-cli
шлёт загрузку в формате `aws-chunked`, а SeaweedFS его не разбирает — объект
сохранится с мусором в начале. Наш бэкенд так не делает, это касается только
ручных проверок через aws-cli.

## Подключение NVR к хранилищу

В `.env` каждой NVR:

```bash
MINIO_ENDPOINT=192.168.1.51:9000
# Адрес, по которому хранилище видит браузер оператора: по нему строятся
# подписанные ссылки на видео.
MINIO_PUBLIC_ENDPOINT=192.168.1.51:9000
MINIO_ACCESS_KEY=<тот же ключ>
MINIO_SECRET_KEY=<тот же секрет>
MINIO_BUCKET=nvr-recordings
MINIO_USE_SSL=false
```

Затем `docker compose up -d backend` и в интерфейсе: **Настройки → Записи
видео → Хранилище → S3**. Глубину хранения и предел диска настраивает уже
хранилище; на NVR эти поля остаются для режима «локально».

В журнале бэкенда должно появиться `connected to minio bucket=...`. Если
вместо этого `minio init failed` — см. ниже.

## Проверка, что архив пишется

```bash
# 1. Бакет и объекты
docker run --rm --network host \
  -e AWS_ACCESS_KEY_ID=$MINIO_ACCESS_KEY \
  -e AWS_SECRET_ACCESS_KEY=$MINIO_SECRET_KEY \
  -e AWS_DEFAULT_REGION=us-east-1 \
  amazon/aws-cli --endpoint-url http://192.168.1.51:9000 s3 ls --recursive s3://nvr-recordings | head

# 2. Подписанная ссылка открывается из браузера оператора
docker run --rm --network host \
  -e AWS_ACCESS_KEY_ID=$MINIO_ACCESS_KEY \
  -e AWS_SECRET_ACCESS_KEY=$MINIO_SECRET_KEY \
  -e AWS_DEFAULT_REGION=us-east-1 \
  amazon/aws-cli --endpoint-url http://192.168.1.51:9000 \
  s3 presign s3://nvr-recordings/<путь к записи> --expires-in 300
```

## Если не работает

| Симптом | Причина | Что делать |
|---|---|---|
| `minio init failed ... access key ID you provided does not exist` | Ключ в `.env` не совпадает с тем, из которого собран `/tmp/s3.json` хранилища, либо переменная перекрыта оболочкой | Сверьте `docker exec nvr-backend-1 printenv MINIO_ACCESS_KEY` и `docker exec nvr-minio-1 cat /tmp/s3.json`. Помните: экспортированная в оболочке переменная **перекрывает `.env`** — проверьте `env \| grep MINIO` |
| `Нет места` в журнале хранилища | Диск заполнен | Увеличьте глубину хранения на NVR или добавьте диск; SeaweedFS освобождает место томами, поэтому после удаления место появляется не сразу |
| Ссылки на видео открываются с `localhost` | Указан адрес без учёта браузера | `MINIO_PUBLIC_ENDPOINT=192.168.1.51:9000` и перезапуск бэкенда |
| Ссылка отдаёт 403 | Истёк срок подписи или другой хост | Подпись живёт час; для внешнего доступа нужен адрес/домен, доступный снаружи |

## Резервное копирование

Данные хранилища — это каталог `S3_DATA_DIR`. Копировать надо при
остановленном сервисе, иначе на диске останутся недописанные тома:

```bash
docker compose --profile minio stop minio
sudo tar czf s3-$(date +%F).tar.gz -C /nvr/disk1 s3
docker compose --profile minio start minio
```

Сама база NVR (`pgdata`) копируется отдельно, как обычно: она знает, какие
записи где лежат.
