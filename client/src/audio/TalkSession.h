#pragma once

#include <QObject>
#include <QString>
#include <QByteArray>

#include <gst/gst.h>

#include "gst/BusPump.h"

class ApiClient;
typedef struct _GstAppSink GstAppSink;

/**
 * Двусторонняя связь: микрофон оператора → динамик камеры.
 *
 * Захват звука делает GStreamer (`autoaudiosrc`), кодирование — сервер:
 * он поднимает ffmpeg и публикует поток в обратный канал камеры. Клиент
 * отдаёт сырой PCM 8 кГц моно — то, что принимают камеры в обратном канале.
 *
 * Чанки отправляются по мере поступления, а не накоплением: разговор
 * не терпит задержки, а лишние буферы приходится отбрасывать.
 */
class TalkSession : public QObject
{
    Q_OBJECT

    /** Микрофон открыт: показывается состояние кнопки разговора. */
    Q_PROPERTY(bool active READ active NOTIFY activeChanged)
    /** Состояние словами: «микрофон захвачен», «нет устройства записи». */
    Q_PROPERTY(QString status READ status NOTIFY statusChanged)

public:
    explicit TalkSession(ApiClient *api, QObject *parent = nullptr);
    ~TalkSession() override;

    bool active() const { return m_pipeline != nullptr; }
    QString status() const { return m_status; }

    /** Начинает разговор с камерой: открывает микрофон и просит сервер начать. */
    Q_INVOKABLE void start(const QString &cameraId);
    /** Заканчивает разговор: закрывает микрофон и останавливает сервер. */
    Q_INVOKABLE void stop();

signals:
    void activeChanged();
    void statusChanged();

private:
    bool buildPipeline();
    void setStatus(const QString &value);
    /** Останавливает захват, не трогая сервер. */
    void stopCapture();
    /**
     * Разбор сообщения шины: причина, по которой микрофон не открылся
     * (нет устройства записи, доступ закрыт политикой Windows).
     *
     * Раньше шину не читал никто: при отказе микрофона оператор видел
     * только молчание кнопки. Забирает сообщения BusPump — таймером Qt,
     * потому что gst_bus_add_watch на Windows не работает.
     */
    void handleBusMessage(GstMessage *message);

    /** Приём порции звука: вызывается из потока GStreamer. */
    static GstFlowReturn onNewSample(GstAppSink *sink, gpointer userData);
    void deliverSample(GstSample *sample);

    ApiClient *m_api = nullptr;
    GstElement *m_pipeline = nullptr;
    /** Источник звука (autoaudiosrc или подменённый NVR_TALK_SRC): по нему
     *  видно, какое устройство записи выбрал автоопределитель. */
    GstElement *m_source = nullptr;
    /** Чтение шины конвейера захвата (см. BusPump). */
    BusPump m_bus;
    QString m_cameraId;
    QString m_status;
    /** Сколько порций звука ушло на сервер: видно в журнале при разборе. */
    qint64 m_chunksSent = 0;
};
