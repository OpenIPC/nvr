#pragma once

#include <QObject>
#include <QString>
#include <QStringList>
#include <QVariantMap>
#include <QByteArray>
#include <QHash>
#include <QNetworkAccessManager>
#include <QtGlobal>

class ApiClient;
class QNetworkReply;
class QTimer;

/**
 * Потоки событий с серверов: тревоги, проходы, состояние каналов.
 *
 * Своё соединение на каждое подключение: серверы независимы, и обрыв
 * одного не должен лишать тревог с другого. Событие приходит с полем
 * `server` (метка подключения) и с ключом камеры в `camera_id`
 * («подключение|камера») — по нему интерфейс и находит ячейку.
 *
 * Транспорт — Server-Sent Events, а не WebSocket: канал нужен
 * односторонний (сервер сообщает, клиент слушает), а SSE — это обычный
 * HTTP-ответ, который читает тот же QNetworkAccessManager, что и запросы
 * API, и в поставку не нужно добавлять отдельный модуль Qt.
 *
 * Соединения переоткрываются сами: дежурная смена работает сутками, и
 * обрыв (перезагрузка сервера, смена адреса) не должен приводить к тому,
 * что тревоги перестают приходить до перезапуска клиента.
 */
class LiveEvents : public QObject
{
    Q_OBJECT

    /** Есть открытый поток: по этому признаку интерфейс показывает связь. */
    Q_PROPERTY(bool connected READ connected NOTIFY connectedChanged)
    /** Причина, по которой поток не открылся (нет права, нет связи). */
    Q_PROPERTY(QString lastError READ lastError NOTIFY lastErrorChanged)
    /** Последнее событие — карточка тревоги берёт данные отсюда. */
    Q_PROPERTY(QVariantMap lastEvent READ lastEvent NOTIFY eventReceived)
    /**
     * Поправка часов клиента к серверу, миллисекунды.
     *
     * Время события приходит от сервера. Разница между ним и локальными
     * часами — и есть поправка: дежурная машина может отставать, а метка
     * на видео должна совпадать с метками событий и архива.
     */
    Q_PROPERTY(qint64 serverOffsetMs READ serverOffsetMs NOTIFY serverTimeChanged)
    /** Смещение пояса сервера от UTC в секундах (для показа его времени). */
    Q_PROPERTY(int serverTzOffsetSec READ serverTzOffsetSec NOTIFY serverTimeChanged)

public:
    explicit LiveEvents(ApiClient *api, QObject *parent = nullptr);
    ~LiveEvents() override;

    bool connected() const { return m_connected; }
    QString lastError() const { return m_lastError; }
    QVariantMap lastEvent() const { return m_lastEvent; }
    qint64 serverOffsetMs() const { return m_serverOffsetMs; }
    int serverTzOffsetSec() const { return m_serverTzOffsetSec; }

    /** Открывает потоки по всем подключениям, где есть вход. */
    Q_INVOKABLE void start();
    /** Закрывает все потоки (выход из учётной записи, остановка). */
    Q_INVOKABLE void stop();

signals:
    void connectedChanged();
    void lastErrorChanged();
    /** Пришло событие: разбор — на стороне интерфейса. */
    void eventReceived(QVariantMap event);
    /** Обновилась поправка часов сервера (пришло событие со временем). */
    void serverTimeChanged();

private:
    /** Один поток: своё соединение, свой буфер разбора, свой сторож. */
    struct Stream {
        QString connectionId;
        QNetworkReply *reply = nullptr;
        QTimer *watchdog = nullptr;
        QTimer *reconnect = nullptr;
        QByteArray buffer;
        QByteArray eventType;
        QByteArray eventData;
        /** Сервер подтвердил открытие потока (событие ready). */
        bool ready = false;
        /** Остановка по нашей просьбе: переподключаться не нужно. */
        bool stopping = false;
    };

    /** Приводит потоки в соответствие со списком подключений. */
    void syncStreams();
    void openStream(const QString &connectionId);
    void closeStream(const QString &connectionId, bool byRequest);
    void updateConnected();
    void setConnected(bool value);
    void setError(const QString &message);
    void readAvailable(const QString &connectionId);
    void handleLine(const QString &connectionId, const QByteArray &line);

    ApiClient *m_api = nullptr;
    QNetworkAccessManager m_net;
    QHash<QString, Stream *> m_streams;

    bool m_connected = false;
    QString m_lastError;
    QVariantMap m_lastEvent;
    // Поправка часов и пояс сервера — из времени последнего события.
    qint64 m_serverOffsetMs = 0;
    int m_serverTzOffsetSec = 0;
};
