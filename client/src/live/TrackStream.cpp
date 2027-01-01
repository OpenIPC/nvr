#include "live/TrackStream.h"

#include <QDebug>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QUrl>
#include <QVariantMap>

namespace {

/**
 * Задержка перед повторным открытием потока рамок.
 *
 * Пять секунд, как и у потока тревог: сразу после обрыва сервер может быть
 * ещё недоступен, а частые попытки создавали бы поток запросов.
 */
constexpr int kReconnectMs = 5000;

} // namespace

TrackStream::TrackStream(QObject *parent)
    : QObject(parent)
{
    m_reconnect.setSingleShot(true);
    m_reconnect.setInterval(kReconnectMs);
    connect(&m_reconnect, &QTimer::timeout, this, [this]() {
        if (!m_url.isEmpty() && !m_stopping) {
            start(m_url);
        }
    });
}

TrackStream::~TrackStream()
{
    stop();
}

void TrackStream::setError(const QString &message)
{
    if (m_error == message) {
        return;
    }
    m_error = message;
    emit errorChanged();
}

void TrackStream::setBoxes(const QVariantList &boxes)
{
    m_boxes = boxes;
    emit boxesChanged();
}

void TrackStream::start(const QString &url)
{
    if (url.isEmpty()) {
        stop();
        return;
    }
    if (m_reply && m_url == url) {
        return;
    }

    stop();

    m_url = url;
    m_stopping = false;
    m_buffer.clear();
    m_eventType.clear();
    m_eventData.clear();
    setError(QString());

    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Accept", "text/event-stream");
    // Ответ на поток не берём из кэша: после переоткрытия пришли бы старые
    // рамки, и наложение отставало бы от картинки.
    request.setAttribute(QNetworkRequest::CacheLoadControlAttribute,
                         QNetworkRequest::AlwaysNetwork);

    m_reply = m_net.get(request);
    connect(m_reply, &QNetworkReply::readyRead, this, &TrackStream::readAvailable);
    connect(m_reply, &QNetworkReply::finished, this, [this]() {
        readAvailable();

        const int status = m_reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const QString errorText = m_reply->errorString();
        m_reply->deleteLater();
        m_reply = nullptr;

        // Рамок больше нет: держать старые на экране значило бы показывать
        // объекты, которых в кадре уже нет.
        setBoxes(QVariantList());
        emit activeChanged();

        if (m_stopping) {
            return;
        }
        // Отказ по правам повторять бессмысленно: пока право не выдадут,
        // поток будет отклоняться.
        if (status == 403) {
            setError(tr("Нет доступа к рамкам этой камеры"));
            return;
        }
        if (status == 401) {
            setError(tr("Требуется вход"));
            return;
        }
        if (status == 503) {
            setError(tr("Рамки недоступны: детектор не передаёт их"));
            return;
        }
        if (!errorText.isEmpty()) {
            qWarning("Поток рамок прерван: %s", qPrintable(errorText));
            setError(errorText);
        }
        scheduleReconnect();
    });

    emit activeChanged();
}

void TrackStream::stop()
{
    m_stopping = true;
    m_reconnect.stop();

    if (m_reply) {
        // abort вызовет обработчик завершения, где соединение и закроется.
        m_reply->abort();
    }
    m_url.clear();
    if (!m_boxes.isEmpty()) {
        setBoxes(QVariantList());
    }
}

void TrackStream::scheduleReconnect()
{
    if (!m_stopping && !m_url.isEmpty()) {
        m_reconnect.start();
    }
}

void TrackStream::readAvailable()
{
    if (!m_reply || !m_reply->isOpen()) {
        return;
    }

    m_buffer += m_reply->readAll();

    int newline = -1;
    while ((newline = m_buffer.indexOf('\n')) >= 0) {
        QByteArray line = m_buffer.left(newline);
        m_buffer.remove(0, newline + 1);
        // Разделителем строк в SSE может быть и CRLF: лишний \r сломал бы
        // сравнение полей.
        if (line.endsWith('\r')) {
            line.chop(1);
        }
        handleLine(line);
    }
}

void TrackStream::handleLine(const QByteArray &line)
{
    // Пустая строка — конец события.
    if (line.isEmpty()) {
        if (m_eventType == "tracks" && !m_eventData.isEmpty()) {
            handleSnapshot(m_eventData);
        }
        m_eventType.clear();
        m_eventData.clear();
        return;
    }
    // Строки-комментарии (начинаются с «:») — это тревога о тишине, их
    // содержимое не нужно.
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
        m_eventType = value;
    } else if (field == "data") {
        if (!m_eventData.isEmpty()) {
            m_eventData += '\n';
        }
        m_eventData += value;
    }
}

void TrackStream::handleSnapshot(const QByteArray &data)
{
    const QJsonDocument doc = QJsonDocument::fromJson(data);
    if (!doc.isObject()) {
        return;
    }
    const QJsonObject snapshot = doc.object();

    // Рамки приходят в пикселях кадра. Переводим в доли: наложение тогда
    // не зависит от размера ячейки, а основной и субпоток камеры дают
    // разные разрешения — в пикселях рамки «уехали» бы при переключении.
    const double frameW = snapshot.value(QStringLiteral("frame_w")).toDouble();
    const double frameH = snapshot.value(QStringLiteral("frame_h")).toDouble();
    if (frameW <= 0 || frameH <= 0) {
        setBoxes(QVariantList());
        return;
    }

    QVariantList boxes;
    const QJsonArray array = snapshot.value(QStringLiteral("boxes")).toArray();
    for (const QJsonValue &value : array) {
        const QJsonObject box = value.toObject();
        QVariantMap item;
        item.insert(QStringLiteral("x"), box.value(QStringLiteral("x")).toDouble() / frameW);
        item.insert(QStringLiteral("y"), box.value(QStringLiteral("y")).toDouble() / frameH);
        item.insert(QStringLiteral("w"), box.value(QStringLiteral("w")).toDouble() / frameW);
        item.insert(QStringLiteral("h"), box.value(QStringLiteral("h")).toDouble() / frameH);
        item.insert(QStringLiteral("cls"), box.value(QStringLiteral("class")).toString());
        // У номеров есть распознанный текст — его и подписываем.
        item.insert(QStringLiteral("text"), box.value(QStringLiteral("text")).toString());
        boxes.append(item);
    }
    setBoxes(boxes);
}
