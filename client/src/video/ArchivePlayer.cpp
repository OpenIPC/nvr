#include "video/ArchivePlayer.h"

#include "video/GstDecoders.h"

#include <QDebug>
#include <QImage>

#include <gst/app/gstappsink.h>
#include <gst/video/video.h>

namespace {

/**
 * Описание конвейера записи архива.
 *
 * Источник — http, а не rtsp: сервер отдаёт файл записи по обычному адресу
 * и поддерживает запрос диапазона байт, поэтому переход по шкале работает
 * без перезакачки файла целиком.
 *
 * `sync=true` у приёмника — главное отличие от живого потока: запись надо
 * показывать с реальной скоростью, а не так быстро, как её отдаёт сервер.
 * С живым потоком наоборот: там ждать нечего, важен последний кадр.
 */
QString buildPipelineDescription(const QString &decoder)
{
    return QStringLiteral(
        "souphttpsrc name=src ! qtdemux ! h264parse ! %1 "
        "! videoconvert ! video/x-raw,format=RGB "
        "! appsink name=sink emit-signals=true sync=true max-buffers=2 drop=true")
        .arg(decoder);
}

} // namespace

ArchivePlayer::ArchivePlayer(QObject *parent)
    : QObject(parent)
{
    // Позицию у GStreamer не спросишь сигналом: её только запрашивают.
    // Пять раз в секунду достаточно, чтобы шкала и часы двигались плавно,
    // а процессор не занимался одним опросом.
    m_poll.setInterval(200);
    connect(&m_poll, &QTimer::timeout, this, &ArchivePlayer::poll);
}

ArchivePlayer::~ArchivePlayer()
{
    stop();
}

bool ArchivePlayer::buildPipeline(const QString &url)
{
    // Декодер выбираем при сборке: аппаратный может отсутствовать в сборке
    // GStreamer, и тогда берём программный (см. chooseDecoder).
    const QString decoder = (m_softwareForUrl == url) ? softwareDecoder() : chooseDecoder();
    m_decoder = decoder;

    GError *error = nullptr;
    m_pipeline = gst_parse_launch(buildPipelineDescription(decoder).toUtf8().constData(), &error);
    if (error) {
        const QString text = QString::fromUtf8(error->message);
        g_error_free(error);
        if (m_pipeline) {
            gst_object_unref(m_pipeline);
            m_pipeline = nullptr;
        }
        qWarning("Архив: конвейер не собран: %s", qPrintable(text));
        setStatus(tr("Запись не открывается"));
        return false;
    }

    // Адрес ставим свойством, а не строкой описания конвейера: в адресе
    // есть «?», «&» и «%», и разбирать их как синтаксис конвейера незачем.
    GstElement *source = gst_bin_get_by_name(GST_BIN(m_pipeline), "src");
    GstElement *sink = gst_bin_get_by_name(GST_BIN(m_pipeline), "sink");
    if (!source || !sink) {
        qWarning("Архив: в конвейере нет источника или приёмника кадров");
        if (source) {
            gst_object_unref(source);
        }
        if (sink) {
            gst_object_unref(sink);
        }
        gst_object_unref(m_pipeline);
        m_pipeline = nullptr;
        setStatus(tr("Запись не открывается"));
        return false;
    }

    g_object_set(G_OBJECT(source), "location", url.toUtf8().constData(), nullptr);
    gst_object_unref(source);

    g_signal_connect(sink, "new-sample", G_CALLBACK(onNewSample), this);
    gst_object_unref(sink);

    GstBus *bus = gst_element_get_bus(m_pipeline);
    gst_bus_add_watch(bus, [](GstBus *, GstMessage *message, gpointer data) -> gboolean {
        auto *self = static_cast<ArchivePlayer *>(data);
        switch (GST_MESSAGE_TYPE(message)) {
        case GST_MESSAGE_ERROR: {
            GError *err = nullptr;
            gchar *debug = nullptr;
            gst_message_parse_error(message, &err, &debug);
            const QString text = err ? QString::fromUtf8(err->message)
                                     : QStringLiteral("запись не читается");
            if (err) {
                g_error_free(err);
            }
            g_free(debug);
            // Причину показываем оператору: «запись не открывается» без
            // подробностей одинаково выглядит и при обрыве связи, и при
            // удалённом файле, а лечится это по-разному.
            qWarning("Архив: ошибка записи: %s", qPrintable(text));
            self->queueStatus(text);
            self->scheduleSoftwareFallback();
            QMetaObject::invokeMethod(self, [self]() { self->setPlaying(false); },
                                      Qt::QueuedConnection);
            break;
        }
        case GST_MESSAGE_EOS: {
            // Конец записи: окно архива переключает на следующую.
            QMetaObject::invokeMethod(self, [self]() {
                self->setPlaying(false);
                emit self->finished();
            }, Qt::QueuedConnection);
            break;
        }
        case GST_MESSAGE_STATE_CHANGED: {
            if (GST_MESSAGE_SRC(message) != GST_OBJECT(self->m_pipeline)) {
                break;
            }
            GstState state = GST_STATE_VOID_PENDING;
            gst_message_parse_state_changed(message, nullptr, &state, nullptr);
            if (state == GST_STATE_PLAYING) {
                self->queueStatus(QString());
            }
            break;
        }
        default:
            break;
        }
        return TRUE;
    }, this);
    gst_object_unref(bus);

    return true;
}

void ArchivePlayer::open(const QString &url)
{
    if (url.isEmpty()) {
        stop();
        return;
    }

    stop();

    if (!buildPipeline(url)) {
        return;
    }

    m_url = url;
    m_rate = 1.0;
    gst_element_set_state(m_pipeline, GST_STATE_PLAYING);
    m_poll.start();
    setPlaying(true);
    setStatus(tr("Открываю запись…"));
    qInfo("Архив: запись открыта, декодер %s", qPrintable(m_decoder));
    emit activeChanged();
}

void ArchivePlayer::play()
{
    if (!m_pipeline) {
        return;
    }

    // После конца записи конвейер стоит на последнем кадре: чтобы играть
    // снова, его надо вернуть в начало, иначе показ закончится мгновенно.
    if (m_duration > 0 && m_position >= m_duration - 100) {
        seek(0);
    }

    gst_element_set_state(m_pipeline, GST_STATE_PLAYING);
    setPlaying(true);
}

void ArchivePlayer::pause()
{
    if (!m_pipeline) {
        return;
    }

    gst_element_set_state(m_pipeline, GST_STATE_PAUSED);
    setPlaying(false);
}

void ArchivePlayer::seek(qint64 ms)
{
    if (!m_pipeline) {
        return;
    }

    if (ms < 0) {
        ms = 0;
    }
    if (m_duration > 0 && ms > m_duration) {
        ms = m_duration;
    }

    // Точный переход: с ключевого кадра GStreamer всё равно досчитывает
    // кадры до нужного, и оператор попадает туда, куда показал, а не на
    // несколько секунд раньше.
    gst_element_seek(m_pipeline, m_rate, GST_FORMAT_TIME,
                     GstSeekFlags(GST_SEEK_FLAG_FLUSH | GST_SEEK_FLAG_ACCURATE),
                     GST_SEEK_TYPE_SET, ms * GST_MSECOND,
                     GST_SEEK_TYPE_NONE, 0);

    // Позицию объявляем сразу: опрос по таймеру догонит не раньше чем через
    // двести миллисекунд, а шкала должна встать на место без задержки.
    setPosition(ms);
}

void ArchivePlayer::setRate(double rate)
{
    if (rate <= 0.0) {
        rate = 1.0;
    }
    if (qFuzzyCompare(rate, m_rate)) {
        return;
    }

    m_rate = rate;
    if (!m_pipeline) {
        return;
    }

    // Скорость в GStreamer меняется только запросом перехода, поэтому
    // остаёмся на текущем месте и повторяем переход с новой скоростью.
    seek(m_position);
}

void ArchivePlayer::stop()
{
    m_poll.stop();

    if (!m_pipeline) {
        return;
    }

    // Обязательный переход в NULL: без него декодер и соединение остаются
    // занятыми, и после десятка записей новые перестают открываться.
    gst_element_set_state(m_pipeline, GST_STATE_NULL);
    gst_object_unref(m_pipeline);
    m_pipeline = nullptr;
    m_url.clear();
    setPlaying(false);
    setStatus(QString());
    setPosition(0);
    setDuration(0);
    emit activeChanged();
}

void ArchivePlayer::scheduleSoftwareFallback()
{
    // Сообщение об ошибке пришло из потока GStreamer, а конвейер собирается
    // и разрушается в главном — поэтому переоткрытие откладывается.
    if (m_url.isEmpty() || m_softwareForUrl == m_url) {
        return;
    }

    m_softwareForUrl = m_url;
    const QString url = m_url;
    const qint64 position = m_position;
    const double rate = m_rate;

    QMetaObject::invokeMethod(this, [this, url, position, rate]() {
        // Адрес мог смениться, пока сообщение шло до главного потока:
        // тогда переоткрывать уже нечего.
        if (m_url != url) {
            return;
        }
        qInfo("Архив: переоткрываю запись программным декодером");
        open(url);
        if (rate != 1.0) {
            setRate(rate);
        }
        if (position > 0) {
            // Переход откладываем: сразу после запуска конвейер ещё
            // собирается, и переход пропал бы.
            QTimer::singleShot(400, this, [this, position]() {
                if (m_pipeline) {
                    seek(position);
                }
            });
        }
    }, Qt::QueuedConnection);
}

void ArchivePlayer::poll()
{
    if (!m_pipeline) {
        return;
    }

    gint64 value = 0;
    if (gst_element_query_position(m_pipeline, GST_FORMAT_TIME, &value) && value >= 0) {
        setPosition(value / GST_MSECOND);
    }
    if (gst_element_query_duration(m_pipeline, GST_FORMAT_TIME, &value) && value >= 0) {
        setDuration(value / GST_MSECOND);
    }
}

void ArchivePlayer::setPosition(qint64 ms)
{
    if (m_position == ms) {
        return;
    }
    m_position = ms;
    emit positionChanged();
}

void ArchivePlayer::setDuration(qint64 ms)
{
    if (m_duration == ms) {
        return;
    }
    m_duration = ms;
    emit durationChanged();
}

void ArchivePlayer::setPlaying(bool value)
{
    if (m_playing == value) {
        return;
    }
    m_playing = value;
    emit playingChanged();
}

void ArchivePlayer::setStatus(const QString &value)
{
    if (m_status == value) {
        return;
    }
    m_status = value;
    emit statusChanged();
}

void ArchivePlayer::queueStatus(const QString &value)
{
    QMetaObject::invokeMethod(this, [this, value]() { setStatus(value); }, Qt::QueuedConnection);
}

GstFlowReturn ArchivePlayer::onNewSample(GstAppSink *sink, gpointer userData)
{
    auto *self = static_cast<ArchivePlayer *>(userData);

    GstSample *sample = gst_app_sink_pull_sample(sink);
    if (!sample) {
        return GST_FLOW_ERROR;
    }
    self->deliverSample(sample);
    gst_sample_unref(sample);

    return GST_FLOW_OK;
}

void ArchivePlayer::deliverSample(GstSample *sample)
{
    GstCaps *caps = gst_sample_get_caps(sample);
    GstBuffer *buffer = gst_sample_get_buffer(sample);
    if (!caps || !buffer) {
        return;
    }

    GstVideoInfo info;
    if (!gst_video_info_from_caps(&info, caps)) {
        return;
    }

    GstVideoFrame videoFrame;
    if (!gst_video_frame_map(&videoFrame, &info, buffer, GST_MAP_READ)) {
        return;
    }

    // Кадр копируем: буфер GStreamer живёт до следующего кадра, а рисуется
    // он уже в потоке отрисовки — без копии изображение «перескакивало» бы.
    const QImage view(static_cast<const uchar *>(GST_VIDEO_FRAME_PLANE_DATA(&videoFrame, 0)),
                      info.width,
                      info.height,
                      GST_VIDEO_FRAME_PLANE_STRIDE(&videoFrame, 0),
                      QImage::Format_RGB888);
    const QImage frame = view.copy();

    gst_video_frame_unmap(&videoFrame);

    emit frameReady(frame);
}
