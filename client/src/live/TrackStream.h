#pragma once

#include <QByteArray>
#include <QNetworkAccessManager>
#include <QObject>
#include <QString>
#include <QTimer>
#include <QVariantList>

class QNetworkReply;

/**
 * Поток живых рамок детекций одной камеры.
 *
 * Сервер отдаёт последний набор рамок по SSE (`GET /cameras/{id}/tracks`):
 * класс объекта, положение в пикселях кадра и распознанный номер. Клиент
 * показывает их поверх видео — оператор видит, что детектор видит сейчас,
 * а не только то, что попалось в тревогу.
 *
 * Один объект — одно окно или одна ячейка: рамки нужны только там, где
 * картинку смотрят. Шестнадцать потоков сразу (по одному на ячейку)
 * сервер бы не потянул, поэтому в стене рамки включаются отдельным
 * переключателем и только для видимых ячеек.
 *
 * Рамки приходят в пикселях кадра (`frame_w`/`frame_h`), а рисуются
 * в долях: так наложение не зависит от размера ячейки и от того, какой
 * поток (основной или суб) открыт в данный момент.
 */
class TrackStream : public QObject
{
    Q_OBJECT

    /** Идёт ли приём рамок (соединение открыто). */
    Q_PROPERTY(bool active READ active NOTIFY activeChanged)
    /**
     * Последние рамки: {x, y, w, h, cls, text}. Координаты — доли кадра.
     *
     * Пустой список означает «рамок сейчас нет»: объекты ушли из кадра.
     */
    Q_PROPERTY(QVariantList boxes READ boxes NOTIFY boxesChanged)
    /** Причина, по которой рамок нет: нет права, нет связи. */
    Q_PROPERTY(QString error READ error NOTIFY errorChanged)

public:
    explicit TrackStream(QObject *parent = nullptr);
    ~TrackStream() override;

    bool active() const { return m_reply != nullptr; }
    QVariantList boxes() const { return m_boxes; }
    QString error() const { return m_error; }

    /**
     * Открывает поток рамок по адресу.
     *
     * Адрес строит ApiClient: в нём и адрес сервера, и токен. Повторный
     * вызов с тем же адресом ничего не делает — иначе перерисовка
     * интерфейса переоткрывала бы соединение на каждом кадре.
     */
    Q_INVOKABLE void start(const QString &url);
    /** Закрывает поток. */
    Q_INVOKABLE void stop();

signals:
    void activeChanged();
    void boxesChanged();
    void errorChanged();

private:
    void readAvailable();
    void handleLine(const QByteArray &line);
    void handleSnapshot(const QByteArray &data);
    void scheduleReconnect();
    void setError(const QString &message);
    void setBoxes(const QVariantList &boxes);

    QNetworkAccessManager m_net;
    QNetworkReply *m_reply = nullptr;
    QTimer m_reconnect;
    QByteArray m_buffer;
    QByteArray m_eventType;
    QByteArray m_eventData;
    QString m_url;
    QString m_error;
    QVariantList m_boxes;
    bool m_stopping = false;
};
