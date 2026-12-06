#!/bin/sh
# Сборка APK приложения в контейнере.
#
#   ./scripts/build-mobile.sh              # debug-сборка, аналитика на паузе
#   ./scripts/build-mobile.sh --release    # release-сборка
#   ./scripts/build-mobile.sh --all        # остановить весь стек на время сборки
#   ./scripts/build-mobile.sh --keep       # ничего не останавливать
#
# Зачем в контейнере: на сервере нет ни JDK 17, ни Android SDK, а ставить их
# на рабочий объект ради редкой сборки незачем. Образ
# `reactnativecommunity/react-native-android` несёт JDK 17, Node и SDK.
#
# ПОЧЕМУ НА ВРЕМЯ СБОРКИ ОСТАНАВЛИВАЕТСЯ АНАЛИТИКА
#
# Сборка занимает 4-5 ГБ памяти: Gradle и Kotlin держат по 2 ГБ, плюс AAPT2
# и Node для бандла. Рабочий стек занимает около 9 ГБ (подписи — 5 ГБ,
# детектор — 2 ГБ, публикатор кадров — 1.5 ГБ). На 14-гигабайтной машине
# это 13.5 ГБ из 15: подкачка заполняется целиком, система уходит в thrash
# и перестаёт отвечать по ssh, хотя ни один процесс не убит.
#
# Поэтому по умолчанию на время сборки останавливаются три службы аналитики:
# ai-detector, frame-publisher и ollama. Запись в архив, веб-интерфейс,
# домофония и push продолжают работать — теряются только события детекции за
# время сборки. Если нужен весь стек — `--keep` (есть риск зависания на
# маленькой машине) или `--all` (наоборот, остановить всё, включая запись).
set -e

cd "$(dirname "$0")/.."

IMAGE=reactnativecommunity/react-native-android:latest
CONTAINER=nvr-apk
GRADLE_VOLUME=nvr-gradle-home

VARIANT=debug
STOP_MODE=analytics

for arg in "$@"; do
    case "$arg" in
        --release) VARIANT=release ;;
        --debug) VARIANT=debug ;;
        --all) STOP_MODE=all ;;
        --keep) STOP_MODE=none ;;
        -h|--help)
            sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
            exit 0
            ;;
        *)
            echo "неизвестный ключ: $arg (см. --help)" >&2
            exit 2
            ;;
    esac
done

# Docker на этой машине доступен только группе docker. Если оболочка запущена
# без неё, команду можно выполнить через sg — иначе сборка падала бы с
# «permission denied разъёма», и причина была бы неочевидна.
DK=""
if ! docker info >/dev/null 2>&1; then
    if command -v sg >/dev/null 2>&1 && sg docker -c 'docker info' >/dev/null 2>&1; then
        DK="sg docker -c"
    else
        echo "нет доступа к docker: запустите через «sg docker -c ./scripts/build-mobile.sh» или добавьте пользователя в группу docker" >&2
        exit 1
    fi
fi

dk() {
    if [ -n "$DK" ]; then
        sg docker -c "$*"
    else
        sh -c "$*"
    fi
}

echo "== подготовка образа =="
dk "docker image inspect $IMAGE >/dev/null 2>&1 || docker pull $IMAGE"

# Контейнер переиспользуется: в нём живут скачанный дистрибутив Gradle и
# платформа Android. Удалять его после сборки — значит заново тянуть 230 МБ
# дистрибутива на следующей.
if ! dk "docker inspect $CONTAINER >/dev/null 2>&1"; then
    echo "== создаю контейнер сборки =="
    # Каталог Gradle выносим в том: кэш зависимостей — это гигабайты, и
    # терять его при каждом пересоздании контейнера бессмысленно.
    dk "docker volume create $GRADLE_VOLUME >/dev/null"
    dk "docker run -d --name $CONTAINER -v '$PWD/mobile:/app' -v '$GRADLE_VOLUME:/opt/gradle-home' -w /app/android $IMAGE sleep infinity >/dev/null"
elif ! dk "docker inspect -f '{{.State.Running}}' $CONTAINER | grep -qx true"; then
    # Контейнер есть, но остановлен (например, после перезагрузки или
    # `docker stop`): сам он не поднимется, а `docker exec` в него падает
    # с «container ... is not running». Запускаем и продолжаем.
    echo "== запускаю контейнер сборки =="
    dk "docker start $CONTAINER >/dev/null"
fi

echo "== платформа Android =="
# В образе только свежая платформа, проекту нужна 34-я (compileSdk 34).
if ! dk "docker exec $CONTAINER sh -c 'ls /opt/android/platforms | grep -qx android-34'"; then
    dk "docker exec $CONTAINER sh -c 'yes | sdkmanager --licenses >/dev/null 2>&1; sdkmanager \"platforms;android-34\" \"build-tools;34.0.0\" >/dev/null'"
fi

# --- Освобождение памяти ---

STARTED=""
stop_service() {
    name=$1
    if dk "docker ps --format '{{.Names}}' | grep -qx nvr-$name-1"; then
        echo "   останавливаю nvr-$name-1"
        dk "docker stop nvr-$name-1 >/dev/null"
        STARTED="$STARTED $name"
    fi
}

start_back() {
    if [ -n "$STARTED" ]; then
        echo "== возвращаю службы =="
        for name in $STARTED; do
            dk "docker start nvr-$name-1 >/dev/null" || echo "   nvr-$name-1 не поднялся — проверьте docker compose logs" >&2
        done
    fi
}

echo "== память =="
case "$STOP_MODE" in
    analytics)
        echo "   аналитика на паузе: сборка требует 4-5 ГБ, стек уже занял почти всё"
        stop_service ai-detector
        stop_service frame-publisher
        stop_service ollama
        ;;
    all)
        echo "   останавливаю весь стек: запись в архив тоже встанет"
        for name in webui backend ai-detector frame-publisher ollama go2rtc rtsp-proxy nats postgres; do
            stop_service "$name"
        done
        ;;
    none)
        echo "   ничего не останавливаю (--keep): на 14 ГБ это может увести систему в подкачку"
        ;;
esac

# Возвращаем службы при любом исходе: упавшая сборка не должна оставить
# объект без детекции до чьей-то ручной команды.
trap start_back EXIT INT TERM

case "$VARIANT" in
    debug) TASK=assembleDebug ;;
    release) TASK=assembleRelease ;;
esac

echo "== сборка ($VARIANT) =="
# Вывод Gradle уводим в файл, а не в пайп: `| tail` съедал код возврата, и
# упавшая сборка выглядела успешной — скрипт бодро сообщал «готово» и
# копировал APK от прошлого раза (уже случалось: Kotlin-библиотека не
# собралась, а артефакт «обновился» с тем же md5).
if ! dk "docker exec $CONTAINER sh -c 'cd /app/android && ANDROID_HOME=/opt/android ./gradlew $TASK --console=plain > /tmp/gradle.log 2>&1'"; then
    echo "== сборка НЕ удалась, последние строки ==" >&2
    dk "docker exec $CONTAINER sh -c 'tail -30 /tmp/gradle.log'" >&2
    exit 1
fi
dk "docker exec $CONTAINER sh -c 'tail -5 /tmp/gradle.log'"

APK="mobile/android/app/build/outputs/apk/$VARIANT/app-$VARIANT.apk"
if [ ! -f "$APK" ]; then
    echo "APK не появился: $APK" >&2
    exit 1
fi

mkdir -p artifacts
STAMP=$(date +%Y-%m-%d)
TARGET="artifacts/nvr-mobile-$STAMP-$VARIANT.apk"
cp "$APK" "$TARGET"

echo "== готово =="
ls -lh "$TARGET" | awk '{print "   " $9 " — " $5}'
md5sum "$TARGET" 2>/dev/null | awk '{print "   md5 " $1}'
echo "   установка: adb install -r $TARGET"
