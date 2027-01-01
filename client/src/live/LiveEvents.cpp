#include "live/LiveEvents.h"

#include "api/ApiClient.h"

#include <QDebug>
#include <QDateTime>
#include <QJsonDocument>
#include <QJsonObject>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QTimer>
#include <QUrl>
#include <QVariantMap>

namespace {

/**
 * Задержка перед повторным открытием потока.
 *
 * Пять секунд: сервер может перезагружаться, и частые попытки создавали бы
 * поток лишних запросов, а редкие — заметную паузу, в которую тревоги
 * не приходят.
 */
constexpr int kReconnectMs = 5000;

/**
 * Тревога о тишине.
 *
 * Сервер присылает комментарий каждые двадцать секунд, поэтому минута
 * молчания означает, что соединение мертво. Свой таймер нужен потому,
 * что оборванная через промежуточный узел связь может не дать ни ошибки,
 * ни закрытия сокета — клиент ждал бы тревог впустую.
 */
constexpr int kSilenceMs = 60000;

} // namespace

LiveEvents::LiveEvents(ApiClient *api, QObject *parent)
    : QObject(parent)
    , m_api(api)
{
    // До первого события OSD показывает время в поясе рабочей машины:
    // смещение 0 дало бы UTC и метку на несколько часов неверную.
    m_serverTzOffsetSec = QDateTime::currentDateTime().offsetFromUtc();

    if (m_api) {
        // Список подключений меняется (вход, выход, удаление сервера), и
        // потоки должны следовать за ним, а не открываться один раз.
        connect(m_api, &ApiClient::authenticatedChanged, this, &LiveEvents::syncStreams);
        connect(m_api, &ApiClient::connectionsChanged, this, &LiveEvents::syncStreams);
    }
}

LiveEvents::~LiveEvents()
{
    stop();
}

void LiveEvents::setConnected(bool value)
{
    if (m_connected == value) {
        return;
    }
    m_connected = value;
    emit connectedChanged();
}

void LiveEvents::setError(const QString &message)
{
    if (m_lastError == message) {
        return;
    }
    m_lastError = message;
    emit lastErrorChanged();
}

void LiveEvents::updateConnected()
{
    bool any = false;
    for (const Stream *s : m_streams) {
        if (s->ready) {
            any = true;
            break;
        }
    }
    setConnected(any);
}

void LiveEvents::start()
{
    syncStreams();
}

void LiveEvents::stop()
{
    const QStringList ids = m_streams.keys();
    for (const QString &id : ids) {
        closeStream(id, true);
    }
    updateConnected();
}

void LiveEvents::syncStreams()
{
    if (!m_api) {
        return;
    }

    const QStringList wanted = m_api->authenticatedConnections();

    // Закрываем потоки подключений, где вход пропал (выход, удаление
    // сервера из списка).
    const QStringList existing = m_streams.keys();
    for (const QString &id : existing) {
        if (!wanted.contains(id)) {
            closeStream(id, true);
        }
    }

    for (const QString &id : wanted) {
        Stream *s = m_streams.value(id);
        if (s && s->reply) {
            continue;
        }
        openStream(id);
    }
    updateConnected();
}

void LiveEvents::openStream(const QString &connectionId)
{
    if (!m_api) {
        return;
    }
    const QString url = m_api->liveStreamUrl(connectionId);
    if (url.isEmpty()) {
        return;
    }

    Stream *s = m_streams.value(connectionId);
    if (!s) {
        s = new Stream;
        s->connectionId = connectionId;

        s->reconnect = new QTimer(this);
        s->reconnect->setSingleShot(true);
        s->reconnect->setInterval(kReconnectMs);
        connect(s->reconnect, &QTimer::timeout, this, [this, connectionId]() {
            openStream(connectionId);
        });

        s->watchdog = new QTimer(this);
        s->watchdog->setSingleShot(true);
        s->watchdog->setInterval(kSilenceMs);
        connect(s->watchdog, &QTimer::timeout, this, [this, connectionId]() {
            Stream *st = m_streams.value(connectionId);
            if (!st || !st->reply) {
                return;
            }
            qWarning("Поток событий (%s) молчит дольше минуты — переподключаюсь",
                     qPrintable(connectionId));
            setError(tr("Связь с потоком событий потеряна"));
            // Обрыв без ошибки: закрываем сами, чтобы сработал общий путь
            // переподключения в обработчике завершения.
            st->reply->abort();
        });
        m_streams.insert(connectionId, s);
    }

    if (s->reply) {
        return;
    }

    s->stopping = false;
    s->ready = false;
    s->buffer.clear();
    s->eventType.clear();
    s->eventData.clear();

    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Accept", "text/event-stream");
    // Всегда из сети: ответ на поток событий не должен браться из кэша,
    // иначе после переподключения пришли бы старые тревоги.
    request.setAttribute(QNetworkRequest::CacheLoadControlAttribute,
                         QNetworkRequest::AlwaysNetwork);

    QNetworkReply *reply = m_net.get(request);
    s->reply = reply;

    connect(reply, &QNetworkReply::readyRead, this, [this, connectionId]() {
        readAvailable(connectionId);
    });
    connect(reply, &QNetworkReply::finished, this, [this, connectionId, reply]() {
        // Дочитываем остаток: последняя строка могла прийти вместе
        // с закрытием соединения.
        readAvailable(connectionId);

        const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const QNetworkReply::NetworkError error = reply->error();
        const QString errorText = reply->errorString();
        reply->deleteLater();

        Stream *st = m_streams.value(connectionId);
        if (!st) {
            return;
        }
        if (st->reply == reply) {
            st->reply = nullptr;
        }
        st->ready = false;
        if (st->watchdog) {
            st->watchdog->stop();
        }
        updateConnected();

        if (st->stopping) {
            return;
        }

        // Отказ по правам повторять бессмысленно: пока право не выдадут,
        // поток будет отклоняться.
        if (status == 403) {
            setError(tr("Нет права на события: тревоги недоступны"));
            return;
        }
        if (status == 401) {
            setError(tr("Требуется вход"));
            return;
        }

        if (error != QNetworkReply::NoError) {
            qWarning("Поток событий прерван: %s", qPrintable(errorText));
            setError(errorText);
        }
        if (st->reconnect) {
            st->reconnect->start();
        }
    });

    // Сторож запускаем сразу: молчание считается и до первого события,
    // иначе подключение к недоступному серверу висело бы без сообщений.
    s->watchdog->start();
    updateConnected();
}

void LiveEvents::closeStream(const QString &connectionId, bool byRequest)
{
    Stream *s = m_streams.take(connectionId);
    if (!s) {
        return;
    }
    s->stopping = byRequest;
    if (s->reconnect) {
        s->reconnect->stop();
    }
    if (s->watchdog) {
        s->watchdog->stop();
    }
    if (s->reply) {
        // abort вызовет обработчик завершения, а он ищет поток в списке —
        // поток уже вынут, поэтому просто закрываем соединение здесь.
        QNetworkReply *reply = s->reply;
        s->reply = nullptr;
        reply->abort();
        reply->deleteLater();
    }
    if (s->reconnect) {
        s->reconnect->deleteLater();
    }
    if (s->watchdog) {
        s->watchdog->deleteLater();
    }
    delete s;
}

void LiveEvents::readAvailable(const QString &connectionId)
{
    Stream *s = m_streams.value(connectionId);
    if (!s || !s->reply || !s->reply->isOpen()) {
        return;
    }

    if (s->watchdog) {
        s->watchdog->start();
    }
    s->buffer += s->reply->readAll();

    int newline = -1;
    while ((newline = s->buffer.indexOf('\n')) >= 0) {
        QByteArray line = s->buffer.left(newline);
        s->buffer.remove(0, newline + 1);
        // Разделителем строк в SSE может быть и CRLF: сервер или прокси
        // вправе так сделать, и лишний \r сломал бы сравнение полей.
        if (line.endsWith('\r')) {
            line.chop(1);
        }
        handleLine(connectionId, line);
    }
}

void LiveEvents::handleLine(const QString &connectionId, const QByteArray &line)
{
    Stream *s = m_streams.value(connectionId);
    if (!s) {
        return;
    }

    // Пустая строка — конец события. Поля собираются до неё, потому что
    // данные могут прийти несколькими строками `data:`.
    if (line.isEmpty()) {
        const QByteArray type = s->eventType;
        const QByteArray data = s->eventData;
        s->eventType.clear();
        s->eventData.clear();

        if (type == "ready") {
            // Сервер подтвердил открытие потока — именно здесь связь
            // считается установленной, а не в момент запроса.
            s->ready = true;
            updateConnected();
            setError(QString());
            return;
        }
        if (type.isEmpty() && data.isEmpty()) {
            return;
        }

        const QJsonDocument doc = QJsonDocument::fromJson(data);
        if (!doc.isObject()) {
            qWarning("Поток событий: не разобран объект события (тип %s)", type.constData());
            return;
        }

        QVariantMap event = doc.object().toVariantMap();
        if (!type.isEmpty()) {
            event.insert(QStringLiteral("type"), QString::fromUtf8(type));
        }

        // Подключение и ключ камеры: у двух серверов одинаковые номера
        // камер не редкость, и по одному идентификатору ячейку не найти.
        event.insert(QStringLiteral("server"), connectionId);
        const QString cameraId = event.value(QStringLiteral("camera_id")).toString();
        if (!cameraId.isEmpty()) {
            event.insert(QStringLiteral("camera_id"),
                         connectionId + QLatin1Char('|') + cameraId);
        }

        // Время события пришло от сервера. Разница с локальными часами —
        // поправка для OSD: метка на видео должна совпадать с событиями
        // и архивом, даже если часы дежурной машины сбиты.
        const QString timeText = event.value(QStringLiteral("time")).toString();
        QDateTime serverTime = QDateTime::fromString(timeText, Qt::ISODateWithMs);
        if (!serverTime.isValid()) {
            // Go отдаёт доли секунды переменной длины; не всякая сборка Qt
            // разбирает их как ISODateWithMs.
            serverTime = QDateTime::fromString(timeText, Qt::ISODate);
        }
        if (serverTime.isValid()) {
            const qint64 offset = serverTime.toMSecsSinceEpoch()
                - QDateTime::currentMSecsSinceEpoch();
            const int tzOffset = serverTime.offsetFromUtc();
            if (offset != m_serverOffsetMs || tzOffset != m_serverTzOffsetSec) {
                m_serverOffsetMs = offset;
                m_serverTzOffsetSec = tzOffset;
                emit serverTimeChanged();
            }
        }

        // Служебное событие часов: интерфейсу оно не показывается, нужна
        // только поправка выше. Иначе карточка тревоги приняла бы его за
        // событие и показала пустую плашку.
        if (type == "clock") {
            return;
        }

        m_lastEvent = event;
        emit eventReceived(event);
        return;
    }

    // Строка-комментарий: так сервер подтверждает, что связь жива.
    if (line.startsWith(':')) {
        return;
    }

    const int colon = line.indexOf(':');
    const QByteArray field = colon < 0 ? line : line.left(colon);
    QByteArray value = colon < 0 ? QByteArray() : line.mid(colon + 1);
    if (value.startsWith(' ')) {
        value.remove(0, 1);
    }

    if (field == "event") {
        s->eventType = value;
    } else if (field == "data") {
        if (!s->eventData.isEmpty()) {
            s->eventData += '\n';
        }
        s->eventData += value;
    }
}
