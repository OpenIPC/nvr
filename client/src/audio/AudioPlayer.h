#pragma once

#include <QAtomicInteger>
#include <QObject>
#include <QString>

#include <gst/gst.h>

#include "gst/BusPump.h"

/**
 * Звук одной камеры: прослушивание.
 *
 * Отдельный конвейер, а не ветка в проигрывателе видео:
 * во-первых, звук нужен только при просмотре одной камеры (в сетке
 * шестнадцать потоков слились бы в кашу), во-вторых, камера может не
 * отдавать аудио вовсе, и тогда видео должно продолжать работать.
 *
 * Воспроизведение делает GStreamer (`autoaudiosink`), а не Qt Multimedia:
 * Multimedia мы намеренно не подключаем — его библиотека требовалась при
 * запуске, но отсутствовала в поставке, и приложение падало, не показав
 * окна. GStreamer уже есть, умеет звук и на Windows, и на Linux.
 */
class AudioPlayer : public QObject
{
    Q_OBJECT

    /** Идёт ли воспроизведение звука сейчас. */
    Q_PROPERTY(bool active READ active NOTIFY activeChanged)
    /** Состояние словами: «нет звука у камеры», «подключение…». */
    Q_PROPERTY(QString status READ status NOTIFY statusChanged)
    /** Звук выключен, но соединение осталось: громкость в ноль. */
    Q_PROPERTY(bool muted READ muted WRITE setMuted NOTIFY mutedChanged)
    /** Громкость 0..1 — приглушение не должно её терять. */
    Q_PROPERTY(double volume READ volume WRITE setVolume NOTIFY volumeChanged)

public:
    explicit AudioPlayer(QObject *parent = nullptr);
    ~AudioPlayer() override;

    bool active() const { return m_pipeline != nullptr; }
    QString status() const { return m_status; }
    bool muted() const { return m_muted; }
    double volume() const { return m_volume; }

    void setMuted(bool value);
    void setVolume(double value);

    /** Начинает прослушивание потока. Повторный вызов с тем же адресом — ничего. */
    Q_INVOKABLE void start(const QString &url);
    /** Останавливает звук и освобождает устройство вывода. */
    Q_INVOKABLE void stop();

signals:
    void activeChanged();
    void statusChanged();
    void mutedChanged();
    void volumeChanged();

private:
    bool buildPipeline(const QString &url);
    /** Освобождает конвейер, но НЕ трогает текст состояния.
     *
     * Разделение нужно потому, что при неудачной сборке текст причины уже
     * выставлен, а обычная остановка его затирала бы — оператор видел бы
     * тишину без объяснения (на стенде это и произошло). */
    void destroyPipeline();
    void setStatus(const QString &value);
    /**
     * То же, но вызывается из потока GStreamer: подключение дорожки идёт
     * из него, а менять свойства QObject оттуда нельзя — QML получил бы
     * сигнал из чужого потока.
     */
    void queueStatus(const QString &value);
    /** Применяет громкость к элементу конвейера. */
    void applyVolume();
    /**
     * Разбор сообщения шины: причина «звука нет» и снятие надписи
     * «Подключение…», когда звук пошёл.
     *
     * Сообщения забирает BusPump (таймер Qt), а не gst_bus_add_watch:
     * на Windows без этого ошибки звука не доходили до оператора вовсе.
     */
    void handleBusMessage(GstMessage *message);
    /**
     * Подключает звуковую дорожку потока к заранее собранной ветке её кодека.
     *
     * Возвращает false, если кодек незнакомый или не хватает плагина —
     * тогда звук этого кодека не поддержан (см. onSourcePadAdded).
     */
    bool attachAudioChain(GstPad *pad, const QString &encoding);
    /**
     * Ветка одного кодека: распаковщик и декодер.
     *
     * Собираются при сборке конвейера и ждут в нём без дела: кодек
     * становится известен только при появлении дорожки, а добавлять
     * элементы в работающий конвейер из чужого потока — верный способ
     * получить заклинившую смену состояния.
     */
    struct AudioChain {
        QString encoding;
        GstElement *depay = nullptr;
        GstElement *decoder = nullptr;
        bool attached = false;
    };
    QList<AudioChain> m_chains;

    /**
     * Подключает появившуюся дорожку потока к разборщику.
     *
     * rtspsrc отдаёт по паду на каждую дорожку (видео и звук). В разборщик
     * берём только звук: у decodebin один вход, и декодировать видео здесь
     * незачем. Прямая связка элементов вместо этого соединяла лишь первую
     * дорожку — если первой шла видеодорожка, звук не открывался вовсе.
     */
    static void onSourcePadAdded(GstElement *source, GstPad *pad, gpointer data);

    GstElement *m_pipeline = nullptr;
    /** Чтение шины конвейера (см. BusPump). */
    BusPump m_bus;
    /** Приёмник звуковой ветки: к нему подключаются дорожки из decodebin. */
    GstElement *m_convert = nullptr;
    /**
     * Устройство вывода (autoaudiosink или подменённое NVR_AUDIO_SINK).
     *
     * Держим указатель отдельно, чтобы через пару секунд после запуска
     * записать в журнал, какой именно элемент выбрал автоопределитель
     * (`wasapisink`, `pulsesink`, `fakesink`): по жалобе «звука нет» это
     * первое, что нужно знать. Указатель принадлежит конвейеру — не
     * освобождается отдельно, только обнуляется при остановке.
     */
    GstElement *m_sink = nullptr;
    /** Элемент volume: им применяется громкость и приглушение. */
    GstElement *m_volumeElement = nullptr;
    /**
     * Заглушка для ВИДЕОдорожки самого rtspsrc.
     *
     * rtspsrc отдаёт по паду на каждую дорожку потока, и в SETUP попадают
     * обе: поток видео приходит даже тогда, когда он не нужен. Пад без
     * получателя даёт `not-linked`, и rtspsrc останавливает весь конвейер
     * вместе со звуком — на стенде это выглядело как «звука нет» при
     * полностью исправной звуковой ветке. Отдельная заглушка (sync=false,
     * async=false) забирает пакеты и выбрасывает их, не декодируя.
     */
    GstElement *m_sourceDrop = nullptr;
    QString m_url;
    QString m_status;
    bool m_muted = false;
    double m_volume = 1.0;
    /** Нашлась ли звуковая дорожка в потоке камеры. */
    bool m_audioLinked = false;
    /**
     * Сколько звуковых буферов дошло до обработки.
     *
     * Счётчик нужен для разбора «звука нет»: дорожка может найтись
     * (подключена), а данные до вывода не дойти. По числу видно, на чьей
     * стороне беда — в потоке камеры или в нашем конвейере.
     */
    QAtomicInteger<qint64> m_buffers{0};
};
