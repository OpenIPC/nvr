#include "audio/AlarmSound.h"

#include <QDebug>
#include <QSettings>
#include <QTimer>

namespace {

/**
 * Один короткий сигнал: 880 Гц, две десятых секунды.
 *
 * Две десятых — это слышно, но не успевает надоесть; тон высокий, чтобы
 * пробивался через гул дежурки и не путался с гулом вентиляторов.
 */
QString beepDescription(double volume)
{
    // Устройство вывода можно подменить переменной окружения — так же, как
    // у звука камер (см. AudioPlayer): проверки на машине без звуковой карты
    // и разбор жалоб «сигнала не слышно» без динамика.
    QByteArray sinkName = qgetenv("NVR_ALARM_SINK");
    if (sinkName.isEmpty()) {
        sinkName = QByteArrayLiteral("autoaudiosink");
    }

    // samplesperbuffer — размер буфера в отсчётах: 4410 при 44100 Гц это
    // ровно 0.1 с, два буфера — 0.2 с. Так длительность задаётся без
    // арифметики времени в конвейере.
    const int v = static_cast<int>(qBound(0.0, volume, 1.0) * 100);
    return QStringLiteral("audiotestsrc wave=sine freq=880 volume=0.%1 "
                          "samplesperbuffer=4410 num-buffers=2 "
                          "! audioconvert ! audioresample ! %2")
        .arg(v, 2, 10, QLatin1Char('0'))
        .arg(QString::fromLatin1(sinkName));
}

} // namespace

AlarmSound::AlarmSound(QObject *parent)
    : QObject(parent)
{
    // Настройка рабочего места: на одном посту звук нужен, на другом
    // оператор сидит в наушниках и просит тишины.
    QSettings settings;
    m_enabled = settings.value(QStringLiteral("alarm/sound"), true).toBool();
    m_volume = settings.value(QStringLiteral("alarm/volume"), 0.6).toDouble();
}

AlarmSound::~AlarmSound()
{
    stop();
}

void AlarmSound::setEnabled(bool value)
{
    if (m_enabled == value) {
        return;
    }
    m_enabled = value;
    QSettings settings;
    settings.setValue(QStringLiteral("alarm/sound"), value);
    if (!value) {
        stop();
    }
    emit enabledChanged();
}

void AlarmSound::setVolume(double value)
{
    value = qBound(0.05, value, 1.0);
    if (qFuzzyCompare(m_volume, value)) {
        return;
    }
    m_volume = value;
    QSettings settings;
    settings.setValue(QStringLiteral("alarm/volume"), value);
    emit volumeChanged();
}

void AlarmSound::play()
{
    if (!m_enabled) {
        return;
    }

    // Сигнал двойной: второй короткий тон через паузу слышно даже сквозь
    // разговор в комнате, а одиночный пик часто принимают за случайный
    // щелчок.
    m_beepsLeft = 2;
    if (m_pipeline) {
        // Предыдущий сигнал ещё звучит: он и будет первым из двух.
        return;
    }
    playBeep();
}

void AlarmSound::stop()
{
    m_beepsLeft = 0;
    destroyPipeline();
}

void AlarmSound::playBeep()
{
    destroyPipeline();

    GError *error = nullptr;
    m_pipeline = gst_parse_launch(beepDescription(m_volume).toUtf8().constData(), &error);
    if (error) {
        // Нет звуковой карты или элемента вывода — не беда: тревога
        // всё равно показана на стене, а причину видно в журнале.
        qWarning("Звук тревоги: %s", error->message);
        g_error_free(error);
        if (m_pipeline) {
            gst_object_unref(m_pipeline);
            m_pipeline = nullptr;
        }
        return;
    }
    if (!m_pipeline) {
        return;
    }

    // Шину читает BusPump таймером Qt: gst_bus_add_watch на Windows не
    // срабатывает (нет главного цикла GLib), конец тона не приходил,
    // и двойной сигнал звучал один раз за запуск.
    m_bus.watch(m_pipeline, [this](GstMessage *message) { handleBusMessage(message); });

    gst_element_set_state(m_pipeline, GST_STATE_PLAYING);
}

void AlarmSound::handleBusMessage(GstMessage *message)
{
    if (GST_MESSAGE_TYPE(message) != GST_MESSAGE_EOS) {
        return;
    }
    destroyPipeline();
    --m_beepsLeft;
    qInfo("Звук тревоги: тон доигран, осталось тонов: %d", m_beepsLeft);
    if (m_beepsLeft > 0) {
        // Пауза между тонами: без неё два сигнала сливаются в один
        // длинный гудок.
        QTimer::singleShot(180, this, [this]() {
            if (m_beepsLeft > 0) {
                playBeep();
            }
        });
    }
}

void AlarmSound::destroyPipeline()
{
    if (!m_pipeline) {
        return;
    }

    // Сначала перестаём читать шину: после удаления конвейера её уже нет.
    m_bus.reset();

    // Обязательный переход в NULL: иначе устройство вывода остаётся
    // занятым, и следующий сигнал уже не прозвучит.
    gst_element_set_state(m_pipeline, GST_STATE_NULL);
    gst_object_unref(m_pipeline);
    m_pipeline = nullptr;
}
