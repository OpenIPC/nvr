#include "audio/TalkSession.h"

#include "api/ApiClient.h"

#include <QDebug>
#include <QMetaObject>
#include <QTimer>

#include <gst/app/gstappsink.h>
#include <gst/gstplugin.h>

TalkSession::TalkSession(ApiClient *api, QObject *parent)
    : QObject(parent)
    , m_api(api)
{
    if (m_api) {
        // Сервер может закрыть разговор сам (истёк таймаут, пропала связь).
        // Тогда микрофон держать открытым незачем: оператор узнает об этом
        // по состоянию кнопки, а не по тишине в камере.
        connect(m_api, &ApiClient::talkChanged, this, [this]() {
            if (!m_api->talkActive()) {
                stopCapture();
            }
        });
    }
}

TalkSession::~TalkSession()
{
    // Микрофон закрываем жёстко: уход приложения не должен оставлять
    // открытым устройство записи.
    stopCapture();
}

void TalkSession::setStatus(const QString &value)
{
    if (m_status == value) {
        return;
    }
    m_status = value;
    emit statusChanged();
}

bool TalkSession::buildPipeline()
{
    // Источник микрофона можно подменить переменной окружения: на стенде
    // без звуковой карты (и в контейнере) микрофона нет вовсе, а проверить
    // путь «захват → сервер → обратный канал камеры» надо целиком.
    // Например, NVR_TALK_SRC=audiotestsrc даёт ровный тон.
    QByteArray sourceName = qgetenv("NVR_TALK_SRC");
    if (sourceName.isEmpty()) {
        sourceName = QByteArrayLiteral("autoaudiosrc");
    }

    // Формат под камеры: 8 кГц, моно, знаковый 16-битный PCM. Ресемплинг
    // и конвертацию делает GStreamer — микрофоны на стенде разные.
    const QString description = QStringLiteral(
        "%1 name=src "
        "! audioconvert "
        "! audioresample "
        "! audio/x-raw,format=S16LE,rate=8000,channels=1 "
        "! queue max-size-buffers=8 "
        "! appsink name=sink emit-signals=true sync=false max-buffers=4 drop=true")
        .arg(QString::fromLatin1(sourceName));

    GError *error = nullptr;
    m_pipeline = gst_parse_launch(description.toUtf8().constData(), &error);
    if (!m_pipeline) {
        const QString message = error ? QString::fromUtf8(error->message) : QStringLiteral("?");
        if (error) {
            g_error_free(error);
        }
        setStatus(tr("Микрофон недоступен: %1").arg(message));
        return false;
    }
    if (error) {
        g_error_free(error);
    }

    m_source = gst_bin_get_by_name(GST_BIN(m_pipeline), "src");

    GstElement *sink = gst_bin_get_by_name(GST_BIN(m_pipeline), "sink");
    if (!sink) {
        setStatus(tr("В конвейере разговора нет приёмника звука"));
        return false;
    }
    g_signal_connect(sink, "new-sample", G_CALLBACK(&TalkSession::onNewSample), this);
    gst_object_unref(sink);

    // Шину читает BusPump: без него ошибка микрофона («нет устройства
    // записи», «доступ закрыт политикой») оставалась в шине навсегда,
    // и кнопка разговора просто молчала.
    m_bus.watch(m_pipeline, [this](GstMessage *message) { handleBusMessage(message); });

    return true;
}

void TalkSession::handleBusMessage(GstMessage *message)
{
    if (GST_MESSAGE_TYPE(message) != GST_MESSAGE_ERROR) {
        return;
    }

    GError *err = nullptr;
    gchar *debug = nullptr;
    gst_message_parse_error(message, &err, &debug);
    QString text = err ? QString::fromUtf8(err->message) : QString();
    if (err) {
        g_error_free(err);
    }
    if (debug) {
        g_free(debug);
    }

    qWarning("Микрофон: %s", qPrintable(text));
    // У отказа микрофона на Windows две частые причины, и обе неочевидны:
    // нет устройства записи и запрет доступа для обычных программ
    // (Параметры → Конфиденциальность → Микрофон).
    if (text.contains(QLatin1String("access"), Qt::CaseInsensitive)
        || text.contains(QLatin1String("denied"), Qt::CaseInsensitive)
        || text.contains(QLatin1String("permission"), Qt::CaseInsensitive)) {
        text = tr("Хватает запрет доступа к микрофону: разрешите его "
                  "в параметрах Windows → Конфиденциальность → Микрофон");
    }
    setStatus(tr("Микрофон: %1").arg(text));
}

GstFlowReturn TalkSession::onNewSample(GstAppSink *sink, gpointer userData)
{
    auto *self = static_cast<TalkSession *>(userData);
    GstSample *sample = gst_app_sink_pull_sample(sink);
    if (!sample) {
        return GST_FLOW_ERROR;
    }
    self->deliverSample(sample);
    gst_sample_unref(sample);
    return GST_FLOW_OK;
}

void TalkSession::deliverSample(GstSample *sample)
{
    GstBuffer *buffer = gst_sample_get_buffer(sample);
    if (!buffer) {
        return;
    }

    GstMapInfo map;
    if (!gst_buffer_map(buffer, &map, GST_MAP_READ)) {
        return;
    }

    // Копия обязательна: буфер освободится сразу после возврата, а запрос
    // уйдёт позже, из главного потока.
    const QByteArray pcm(reinterpret_cast<const char *>(map.data),
                         static_cast<int>(map.size));
    gst_buffer_unmap(buffer, &map);

    if (pcm.isEmpty()) {
        return;
    }

    // Отправка — в главном потоке: сетевой менеджер принадлежит ему, а
    // этот обработчик вызван из потока GStreamer.
    QMetaObject::invokeMethod(this, [this, pcm]() {
        if (m_api && !m_cameraId.isEmpty()) {
            m_api->talkSendChunk(m_cameraId, pcm);
            // Первую порцию пишем в журнал: по ней видно, что микрофон
            // действительно отдаёт звук, а не просто открылся.
            if (m_chunksSent == 0) {
                qInfo("Разговор: пошёл звук с микрофона (%d байт в первой порции)",
                      pcm.size());
            }
            ++m_chunksSent;
        }
    }, Qt::QueuedConnection);
}

void TalkSession::start(const QString &cameraId)
{
    if (cameraId.isEmpty() || !m_api) {
        return;
    }
    if (m_pipeline) {
        return;
    }

    if (!m_api->can(QStringLiteral("audio.talk"))) {
        setStatus(tr("Нет права на разговор"));
        return;
    }

    m_cameraId = cameraId;
    if (!buildPipeline()) {
        stopCapture();
        m_cameraId.clear();
        return;
    }

    if (gst_element_set_state(m_pipeline, GST_STATE_PLAYING) == GST_STATE_CHANGE_FAILURE) {
        setStatus(tr("Не удалось включить микрофон"));
        stopCapture();
        m_cameraId.clear();
        return;
    }

    // Сервер поднимает приём звука на камере. Отправлять чанки можно
    // сразу: до подтверждения сервера они просто не уходят (см. talkSendChunk).
    m_api->talkStart(cameraId);

    // Устройство записи пишем в журнал: по жалобе «меня не слышно» это
    // первое, что нужно знать — открылся микрофон вообще или нет.
    QTimer::singleShot(3000, this, [this]() {
        if (!m_source) {
            return;
        }
        GstElement *child = GST_ELEMENT(
            gst_child_proxy_get_child_by_index(GST_CHILD_PROXY(m_source), 0));
        if (!child) {
            return;
        }
        GstElementFactory *factory = gst_element_get_factory(child);
        qInfo("Разговор: устройство записи %s",
              factory ? gst_plugin_feature_get_name(GST_PLUGIN_FEATURE(factory)) : "?");
        gst_object_unref(child);
    });

    emit activeChanged();
}

void TalkSession::stop()
{
    if (m_api && !m_cameraId.isEmpty()) {
        m_api->talkStop(m_cameraId);
    }
    m_cameraId.clear();
    stopCapture();
}

void TalkSession::stopCapture()
{
    if (!m_pipeline) {
        return;
    }

    // Сначала перестаём читать шину: после удаления конвейера её уже нет.
    m_bus.reset();

    gst_element_set_state(m_pipeline, GST_STATE_NULL);
    gst_object_unref(m_pipeline);
    m_pipeline = nullptr;
    m_source = nullptr;
    if (m_chunksSent > 0) {
        qInfo("Разговор: отправлено порций звука: %lld", static_cast<long long>(m_chunksSent));
    }
    m_chunksSent = 0;
    setStatus(QString());
    emit activeChanged();
}
