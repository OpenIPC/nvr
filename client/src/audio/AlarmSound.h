#pragma once

#include <QObject>
#include <QString>

#include <gst/gst.h>

#include "gst/BusPump.h"

/**
 * Звук тревоги.
 *
 * Отдельный конвейер, а не ветка проигрывателя: сигнал нужен в момент
 * события и не зависит от того, открыт ли звук какой-нибудь камеры.
 * Тон синтезируется GStreamer-ом (`audiotestsrc`), поэтому в поставку
 * не нужно класть звуковой файл, а громкость и наличие сигнала
 * настраиваются оператором.
 *
 * Сигнал короткий и двойной: одиночный писк сливается с шумом дежурки,
 * а длинный раздражает и его выключают.
 */
class AlarmSound : public QObject
{
    Q_OBJECT

    /** Включён ли звук тревоги (настройка рабочего места). */
    Q_PROPERTY(bool enabled READ enabled WRITE setEnabled NOTIFY enabledChanged)
    /** Громкость сигнала 0..1. */
    Q_PROPERTY(double volume READ volume WRITE setVolume NOTIFY volumeChanged)

public:
    explicit AlarmSound(QObject *parent = nullptr);
    ~AlarmSound() override;

    bool enabled() const { return m_enabled; }
    double volume() const { return m_volume; }

    void setEnabled(bool value);
    void setVolume(double value);

    /** Проигрывает двойной сигнал. При выключенном звуке ничего не делает. */
    Q_INVOKABLE void play();
    /** Прерывает сигнал (например, когда оператор нажал «Понятно»). */
    Q_INVOKABLE void stop();

signals:
    void enabledChanged();
    void volumeChanged();

private:
    void playBeep();
    void destroyPipeline();
    /** Конец очередного тона: гасит конвейер и решает, будет ли второй. */
    void handleBusMessage(GstMessage *message);

    GstElement *m_pipeline = nullptr;
    /** Чтение шины: без него на Windows конец тона не приходил и второй
     *  сигнал не звучал (см. BusPump). */
    BusPump m_bus;
    /** Сколько сигналов ещё прозвучит (включая текущий). */
    int m_beepsLeft = 0;
    bool m_enabled = true;
    double m_volume = 0.6;
};
