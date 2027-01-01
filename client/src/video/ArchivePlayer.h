#pragma once

#include <QObject>
#include <QString>
#include <QImage>
#include <QTimer>

// Приёмник кадров упоминается только в сигнатуре обработчика, поэтому
// полный заголовок не нужен — достаточно объявления типа glib.
typedef struct _GstAppSink GstAppSink;

#include <gst/gst.h>

#include "gst/BusPump.h"

/**
 * Проигрыватель одной записи архива (файл mp4 на сервере).
 *
 * От StreamPlayer отличается источником: там живой поток rtsp, здесь файл,
 * который сервер отдаёт по http с поддержкой диапазонов. Поэтому конвейер
 * другой (souphttpsrc + qtdemux), а главное — появляется время: позиция,
 * длительность и переход по шкале.
 *
 * Один объект — одно окно архива. Записи по шкале открываются по очереди:
 * плеер останавливается, собирается заново под новый адрес.
 *
 * Кадры отдаются сигналом `frameReady`, как и у живого потока: окно архива
 * рисует их тем же элементом (VideoItem).
 */
class ArchivePlayer : public QObject
{
    Q_OBJECT

    /** Состояние словами: показывается поверх кадра, пока видео нет. */
    Q_PROPERTY(QString status READ status NOTIFY statusChanged)
    /** Положение воспроизведения внутри записи, миллисекунды. */
    Q_PROPERTY(qint64 positionMs READ positionMs NOTIFY positionChanged)
    /** Длительность записи, миллисекунды. Ноль, пока не известна. */
    Q_PROPERTY(qint64 durationMs READ durationMs NOTIFY durationChanged)
    /** Идёт ли воспроизведение (пауза — нет). */
    Q_PROPERTY(bool playing READ playing NOTIFY playingChanged)
    /** Открыта ли запись вообще. */
    Q_PROPERTY(bool active READ active NOTIFY activeChanged)

public:
    explicit ArchivePlayer(QObject *parent = nullptr);
    ~ArchivePlayer() override;

    QString status() const { return m_status; }
    qint64 positionMs() const { return m_position; }
    qint64 durationMs() const { return m_duration; }
    bool playing() const { return m_playing; }
    bool active() const { return m_pipeline != nullptr; }

    /**
     * Открывает запись по адресу и начинает показ.
     *
     * Показ начинается с первого кадра, а не с середины файла: оператор
     * выбрал запись по шкале, значит, смотреть её надо с начала. Переход
     * внутрь записи — отдельный вызов seek.
     */
    Q_INVOKABLE void open(const QString &url);
    Q_INVOKABLE void play();
    Q_INVOKABLE void pause();
    /** Переход по шкале. Позиция ограничивается длительностью. */
    Q_INVOKABLE void seek(qint64 ms);
    /** Скорость воспроизведения: 0.5, 1, 2, 4. Отрицательная не поддержана. */
    Q_INVOKABLE void setRate(double rate);
    /** Останавливает показ и освобождает декодер. */
    Q_INVOKABLE void stop();

signals:
    void activeChanged();
    void statusChanged();
    void positionChanged();
    void durationChanged();
    void playingChanged();
    /** Новый кадр. Приходит из потока GStreamer, а не из главного. */
    void frameReady(const QImage &image);
    /**
     * Запись доиграна до конца. Окно архива по этому сигналу переходит
     * к следующей записи: непрерывный просмотр важнее остановки на стыке.
     */
    void finished();

private:
    bool buildPipeline(const QString &url);
    void setStatus(const QString &value);
    void setPlaying(bool value);
    void setPosition(qint64 ms);
    void setDuration(qint64 ms);
    /** Опрос позиции и длительности по таймеру: у GStreamer нет сигналов. */
    void poll();
    /**
     * Переоткрывает запись программным декодером.
     *
     * Нужно, когда аппаратный декодер есть в сборке, но не поднимается
     * (нет устройства VAAPI, драйвер видеокарты). Без запасной попытки
     * запись просто не открывалась бы, хотя файл цел.
     */
    void scheduleSoftwareFallback();

    /**
     * Разбор сообщения шины конвейера: ошибки записи и конец файла.
     *
     * Без конца файла окно архива не переходило бы к следующей записи —
     * на Windows так и было, пока шину читал gst_bus_add_watch: там нет
     * главного цикла GLib.
     */
    void handleBusMessage(GstMessage *message);

    /** Обработчик нового кадра: вызывается из потока GStreamer. */
    static GstFlowReturn onNewSample(GstAppSink *sink, gpointer userData);
    void deliverSample(GstSample *sample);

    GstElement *m_pipeline = nullptr;
    /** Чтение шины конвейера (см. BusPump). */
    BusPump m_bus;
    QString m_url;
    QString m_status;
    QString m_decoder;
    /**
     * Адрес, для которого уже перешли на программный декодер.
     *
     * Привязан к адресу: при переходе к другой записи аппаратный
     * пробуется снова, иначе один сбой лишил бы аппаратного
     * декодирования до конца работы окна.
     */
    QString m_softwareForUrl;
    double m_rate = 1.0;
    qint64 m_position = 0;
    qint64 m_duration = 0;
    bool m_playing = false;
    QTimer m_poll;
};
