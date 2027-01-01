#include "audio/AudioPlayer.h"

#include <gst/gstplugin.h>

#include <QDebug>
#include <QMetaObject>
#include <QTimer>

AudioPlayer::AudioPlayer(QObject *parent)
    : QObject(parent)
{
}

AudioPlayer::~AudioPlayer()
{
    stop();
}

void AudioPlayer::setStatus(const QString &value)
{
    if (m_status == value) {
        return;
    }
    m_status = value;
    emit statusChanged();
}

void AudioPlayer::queueStatus(const QString &value)
{
    QMetaObject::invokeMethod(this, [this, value]() { setStatus(value); }, Qt::QueuedConnection);
}

void AudioPlayer::setMuted(bool value)
{
    if (m_muted == value) {
        return;
    }
    m_muted = value;
    applyVolume();
    emit mutedChanged();
}

void AudioPlayer::setVolume(double value)
{
    const double clamped = qBound(0.0, value, 1.0);
    if (qFuzzyCompare(m_volume, clamped)) {
        return;
    }
    m_volume = clamped;
    applyVolume();
    emit volumeChanged();
}

void AudioPlayer::applyVolume()
{
    if (!m_volumeElement) {
        return;
    }
    // Приглушение делаем громкостью, а не остановкой конвейера: так при
    // включении звук появляется сразу, без повторного подключения к камере
    // и без паузы в несколько секунд.
    g_object_set(m_volumeElement, "volume", m_muted ? 0.0 : m_volume, nullptr);
}

void AudioPlayer::onSourcePadAdded(GstElement *source, GstPad *pad, gpointer data)
{
    Q_UNUSED(source);

    // Приёмник RTSP отдаёт по паду на каждую дорожку потока — видео и звук.
    // Берём только звук: видеодорожка здесь не нужна, а её декодирование
    // на 4К отняло бы процессор у стены.
    //
    // Раньше здесь стояла обычная связка элементов (gst_element_link) —
    // она соединяет только ПЕРВУЮ появившуюся дорожку. Если первой в
    // описании сессии шло видео (обычный порядок у камер), звуковая
    // дорожка оставалась без получателя и звука не было вовсе.
    GstCaps *caps = gst_pad_query_caps(pad, nullptr);
    const GstStructure *structure = caps ? gst_caps_get_structure(caps, 0) : nullptr;
    const gchar *media = structure ? gst_structure_get_string(structure, "media") : nullptr;
    const bool isAudio = media && g_str_equal(media, "audio");
    const gchar *encodingName = structure ? gst_structure_get_string(structure, "encoding-name") : nullptr;
    // Название кодека копируем до освобождения caps: структура принадлежит
    // им, и после gst_caps_unref указатель был бы висячим.
    const QString encoding = encodingName ? QString::fromLatin1(encodingName) : QString();
    if (caps) {
        gst_caps_unref(caps);
    }

    auto *self = static_cast<AudioPlayer *>(data);

    if (!isAudio) {
        // Видеодорожка: забираем и выбрасываем. Оставить её без получателя
        // нельзя — rtspsrc остановит конвейер с not-linked, и звук пропадёт
        // вместе с ним (именно это и было: звук не работал ни на одной
        // камере, хотя дорожка находилась).
        GstPad *dropPad = self->m_sourceDrop
            ? gst_element_get_static_pad(self->m_sourceDrop, "sink")
            : nullptr;
        if (dropPad && !gst_pad_is_linked(dropPad)) {
            gst_pad_link(pad, dropPad);
        }
        if (dropPad) {
            gst_object_unref(dropPad);
        }
        return;
    }

    // Звуковая дорожка: собираем ветку сами, по кодеку из описания сессии.
    //
    // Через decodebin (разборщик) звук не идёт: на RTP он ставит
    // rtpssrcdemux и rtpjitterbuffer, а буфер ждёт меток времени от RTCP.
    // go2rtc отдаёт звук без RTCP-синхронизации, метки получаются «в
    // будущем» на десятки часов, и буфер держит пакеты у себя: за 8 секунд
    // в нём накопилось 360 пакетов, а до вывода не дошёл ни один — при
    // полностью исправном потоке от камеры. Поэтому распаковщик и декодер
    // выбираем сами.
    if (self->attachAudioChain(pad, encoding)) {
        return;
    }

    // Кодек незнакомый или не хватает плагина. Разборщик (decodebin)
    // здесь не помогает, а мешает: без входа он навсегда оставляет
    // конвейер в состоянии «PAUSED → PLAYING», и звук не идёт вовсе.
    // Поэтому говорим прямо, что этот кодек не поддержан.
    qWarning("Звук камеры: кодек %s не поддержан", qPrintable(encoding));
    self->setStatus(tr("Звук камеры этого кодека не поддерживается (%1)").arg(encoding));
}

bool AudioPlayer::attachAudioChain(GstPad *pad, const QString &encoding)
{
    for (AudioChain &chain : m_chains) {
        if (chain.encoding != encoding || chain.attached) {
            continue;
        }

        // Декодер соединяем с общим выводом только сейчас: вход у audioconvert
        // один, и до него должна дойти именно эта ветка.
        GstPad *convertSink = gst_element_get_static_pad(m_convert, "sink");
        GstPad *decoderSrc = gst_element_get_static_pad(chain.decoder, "src");
        const bool toConvert = convertSink && decoderSrc && !gst_pad_is_linked(convertSink)
            && gst_pad_link(decoderSrc, convertSink) == GST_PAD_LINK_OK;
        if (decoderSrc) {
            gst_object_unref(decoderSrc);
        }
        if (convertSink) {
            gst_object_unref(convertSink);
        }
        if (!toConvert) {
            qWarning("Звук камеры: ветка %s не соединилась с выводом",
                     qPrintable(encoding));
            return false;
        }

        GstPad *depaySink = gst_element_get_static_pad(chain.depay, "sink");
        const bool linked = depaySink && gst_pad_link(pad, depaySink) == GST_PAD_LINK_OK;
        if (depaySink) {
            gst_object_unref(depaySink);
        }
        if (!linked) {
            qWarning("Звук камеры: дорожка %s не подключилась", qPrintable(encoding));
            return false;
        }

        chain.attached = true;
        qInfo("Звук камеры: подключена дорожка %s", qPrintable(encoding));
        m_audioLinked = true;

        // Заставляем конвейер заново пересчитать задержку: вывод подключился
        // только сейчас, а его событие задержки раньше ушло в пустоту (до
        // связи с приёмником). Без пересчёта буфер rtpbin в приёмнике ждёт
        // задержку, которую никто не назвал (её максимум — бесконечность),
        // и держит звук у себя: до вывода не доходит ни один буфер после
        // первого.
        gst_bin_recalculate_latency(GST_BIN(m_pipeline));
        return true;
    }
    return false;
}

bool AudioPlayer::buildPipeline(const QString &url)
{
    m_pipeline = gst_pipeline_new("audio");

    GstElement *source = gst_element_factory_make("rtspsrc", "source");
    m_convert = gst_element_factory_make("audioconvert", "convert");
    GstElement *resample = gst_element_factory_make("audioresample", "resample");
    m_volumeElement = gst_element_factory_make("volume", "vol");

    // Устройство вывода можно подменить переменной окружения: это нужно
    // проверкам на машине без звуковой карты (fakesink) и разбору жалоб
    // «звука нет» на стенде — так видно, доходит ли звук до клиента вообще.
    // Значение разбирается как описание элемента, поэтому можно задать и
    // свойства: `filesink location=/tmp/audio.raw` пишет всё, что дошло
    // до вывода, а `fakesink silent=false` печатает каждый буфер.
    QByteArray sinkName = qgetenv("NVR_AUDIO_SINK");
    if (sinkName.isEmpty()) {
        sinkName = QByteArrayLiteral("autoaudiosink");
    }
    GstElement *sink = nullptr;
    GError *sinkError = nullptr;
    sink = gst_parse_bin_from_description(sinkName.constData(), TRUE, &sinkError);
    if (sinkError) {
        qWarning("Звук камеры: вывод «%s» не создан: %s",
                 sinkName.constData(), sinkError->message);
        g_error_free(sinkError);
    }

    // Заглушка для видеодорожки, которую отдаёт сам rtspsrc: без неё
    // пакеты видео приходят на пад без получателя, rtspsrc возвращает
    // not-linked и останавливает конвейер целиком — вместе со звуком.
    // sync и async выключены: пакеты выбрасываются, не дожидаясь часов.
    m_sourceDrop = gst_element_factory_make("fakesink", "source-drop");
    if (m_sourceDrop) {
        g_object_set(m_sourceDrop, "sync", FALSE, "async", FALSE, nullptr);
    }

    m_sink = sink;

    GstElement *elements[] = {source, m_convert, resample,
                              m_volumeElement, sink, m_sourceDrop};
    for (GstElement *element : elements) {
        if (!element) {
            // Не хватает плагина. Чаще всего это устройство вывода звука:
            // в тонкой поставке элементы берутся из системы, и без
            // установленного GStreamer звука не будет, хотя видео работает.
            //
            // Освобождаем всё созданное: до добавления в конвейер элементы
            // ещё никому не принадлежат, и без этого они остались бы висеть.
            for (GstElement *created : elements) {
                if (created) {
                    gst_object_unref(created);
                }
            }
            gst_object_unref(m_pipeline);
            m_pipeline = nullptr;
            m_convert = nullptr;
            m_volumeElement = nullptr;
            m_sourceDrop = nullptr;
            m_sink = nullptr;
            setStatus(tr("Звук недоступен: не хватает элементов GStreamer"));
            return false;
        }
    }

    // Протокол TCP: по UDP в сети с камерами часть пакетов теряется,
    // и звук рассыпается треском.
    g_object_set(source,
                 "location", url.toUtf8().constData(),
                 "latency", 200,
                 "protocols", 4 /* GST_RTSP_LOWER_TRANS_TCP */,
                 nullptr);

    gst_bin_add_many(GST_BIN(m_pipeline), source, m_convert, resample,
                     m_volumeElement, sink, m_sourceDrop, nullptr);

    // Звуковая ветка собирается заранее, а к дорожке потока её подключает
    // обработчик падов: кодек заранее неизвестен — в парке встречаются
    // и Opus, и G.711.
    if (!gst_element_link_many(m_convert, resample, m_volumeElement, sink, nullptr)) {
        setStatus(tr("Не удалось собрать звуковую ветку конвейера"));
        return false;
    }

    // Звуковые ветки под кодеки, которые встречаются в парке: Opus
    // (go2rtc перекодирует в него звук камер) и G.711 (его камеры отдают
    // сами). Собираем заранее и держим в конвейере без дела: кодек
    // известен только при появлении дорожки, а добавлять элементы
    // в работающий конвейер из чужого потока — верный способ заклинить
    // смену состояния.
    const struct {
        const char *encoding;
        const char *depay;
        const char *decode;
    } codecs[] = {
        {"OPUS", "rtpopusdepay", "opusdec"},
        {"PCMU", "rtppcmudepay", "mulawdec"},
        {"PCMA", "rtppcmadepay", "alawdec"},
    };
    for (const auto &codec : codecs) {
        GstElement *depay = gst_element_factory_make(codec.depay, nullptr);
        GstElement *decoderEl = gst_element_factory_make(codec.decode, nullptr);
        if (!depay || !decoderEl) {
            // Нет плагина для этого кодека — ветку просто не предлагаем,
            // дорожка такого кодека уйдёт разборщику.
            if (depay) {
                gst_object_unref(depay);
            }
            if (decoderEl) {
                gst_object_unref(decoderEl);
            }
            continue;
        }
        gst_bin_add_many(GST_BIN(m_pipeline), depay, decoderEl, nullptr);
        if (!gst_element_link(depay, decoderEl)) {
            qWarning("Звук камеры: ветка %s не собирается", codec.depay);
            continue;
        }
        AudioChain chain;
        chain.encoding = QString::fromLatin1(codec.encoding);
        chain.depay = depay;
        chain.decoder = decoderEl;
        m_chains.append(chain);
    }

    // Считаем буферы, дошедшие до звуковой ветки: по этому числу видно,
    // пришёл звук от камеры или нет (см. отчёт через пять секунд в start).
    GstPad *convertSink = gst_element_get_static_pad(m_convert, "sink");
    if (convertSink) {
        gst_pad_add_probe(convertSink, GST_PAD_PROBE_TYPE_BUFFER,
                          [](GstPad *, GstPadProbeInfo *, gpointer data) {
                              static_cast<AudioPlayer *>(data)->m_buffers.fetchAndAddOrdered(1);
                              return GST_PAD_PROBE_OK;
                          },
                          this, nullptr);
        gst_object_unref(convertSink);
    }

    g_signal_connect(source, "pad-added", G_CALLBACK(&AudioPlayer::onSourcePadAdded),
                     this);

    applyVolume();

    // Шину читает BusPump таймером Qt: без него на Windows причина
    // «звука нет» (нет устройства вывода, микрофон закрыт политикой)
    // оставалась бы в шине навсегда, а надпись «Подключение…» не снялась.
    m_bus.watch(m_pipeline, [this](GstMessage *message) { handleBusMessage(message); });

    return true;
}

void AudioPlayer::handleBusMessage(GstMessage *message)
{
    switch (GST_MESSAGE_TYPE(message)) {
    case GST_MESSAGE_ERROR: {
        GError *err = nullptr;
        gchar *debug = nullptr;
        gst_message_parse_error(message, &err, &debug);
        const QString text = err ? QString::fromUtf8(err->message) : QString();
        if (err) {
            g_error_free(err);
        }
        // Подробность GStreamer пишем в журнал рядом с текстом: по одному
        // «Internal data stream error» не видно, какая дорожка отвалилась
        // и по какой причине, а именно это и нужно при разборе.
        qWarning("Звук не прозвучал: %s (подробности: %s)", qPrintable(text),
                 debug ? debug : "");
        if (debug) {
            g_free(debug);
        }
        // «Нет звука у камеры» — самый частый случай, и это не поломка
        // клиента: часть камер отдаёт только видео.
        setStatus(tr("Звук не получен: %1").arg(text));
        break;
    }
    // Состояние PLAYING надпись не снимает: раньше она это делала, и ошибка,
    // пришедшая на той же смене состояния, затиралась — оператор видел
    // пустое место вместо причины.
    default:
        break;
    }
}

void AudioPlayer::start(const QString &url)
{
    if (url.isEmpty()) {
        return;
    }
    if (m_pipeline && m_url == url) {
        return;
    }

    destroyPipeline();

    m_url = url;
    m_audioLinked = false;
    // Неудачную сборку НЕ затираем через stop(): там текст состояния
    // сбрасывается, и причина «нет звука» исчезла бы до того, как её
    // кто-нибудь прочитает.
    if (!buildPipeline(url)) {
        destroyPipeline();
        return;
    }

    gst_element_set_state(m_pipeline, GST_STATE_PLAYING);

    // Проверяем, нашлась ли звуковая дорожка вообще. Без этой проверки
    // тишина объяснялась бы одинаково и при выключенном микрофоне камеры,
    // и при ошибке на нашей стороне — на стенде это важное различие.
    m_buffers.storeRelease(0);
    QTimer::singleShot(5000, this, [this]() {
        if (!m_pipeline) {
            return;
        }
        const qint64 arrived = m_buffers.loadAcquire();
        qInfo("Звук камеры: буферов за 5 с: %lld", static_cast<long long>(arrived));

        if (m_audioLinked && arrived == 0) {
            // Дорожка есть, а данных нет: причина на стороне потока или
            // конвейера — пишем словами, чтобы не гадать по тишине.
            setStatus(tr("Звук идёт, но данные не доходят: причина в потоке камеры"));
            return;
        }
        if (!m_audioLinked) {
            setStatus(tr("У камеры нет звуковой дорожки"));
        }
    });

    // Устройство вывода пишем в журнал: без этой строки на стенде не видно,
    // куда именно пошёл звук и есть ли вообще устройство вывода.
    QTimer::singleShot(3000, this, [this]() {
        if (!m_sink) {
            return;
        }
        // Спускаемся по цепочке «child» до настоящего элемента вывода:
        // устройство из переменной окружения может быть обёрнуто в bin,
        // а autoaudiosink сам подставляет выбранный им элемент (wasapisink,
        // pulsesink, а без устройства — fakesink).
        GstElement *element = GST_ELEMENT(gst_object_ref(m_sink));
        for (int depth = 0; depth < 4 && GST_IS_CHILD_PROXY(element); ++depth) {
            GstElement *child = GST_ELEMENT(
                gst_child_proxy_get_child_by_index(GST_CHILD_PROXY(element), 0));
            if (!child || child == element) {
                if (child) {
                    gst_object_unref(child);
                }
                break;
            }
            gst_object_unref(element);
            element = child;
        }
        GstElementFactory *factory = gst_element_get_factory(element);
        const QString name = factory
            ? QString::fromLatin1(gst_plugin_feature_get_name(GST_PLUGIN_FEATURE(factory)))
            : QString();
        qInfo("Звук камеры: устройство вывода %s", qPrintable(name));
        gst_object_unref(element);

        // Автоопределитель не нашёл устройства вывода и взял заглушку:
        // звук «играет» в пустоту, и оператор слышит тишину, считая, что
        // сломана программа. Говорим об этом словами (на Windows это
        // бывает, когда звуковая карта отключена или вывод занят).
        if (qEnvironmentVariableIsEmpty("NVR_AUDIO_SINK")
            && name == QLatin1String("fakesink")) {
            setStatus(tr("Нет устройства вывода звука"));
        }
    });

    emit activeChanged();
}

void AudioPlayer::destroyPipeline()
{
    if (!m_pipeline) {
        return;
    }

    // Сначала перестаём читать шину: после удаления конвейера её уже нет.
    m_bus.reset();

    // Обязательно до NULL: без этого GStreamer оставляет за собой сокет
    // к камере, и следующее включение звука подключается как второй
    // зритель (на стенде это выглядело как «звук идёт с задержкой»).
    gst_element_set_state(m_pipeline, GST_STATE_NULL);
    gst_object_unref(m_pipeline);
    m_pipeline = nullptr;

    // Элементы внутри конвейера освобождать не нужно — они принадлежат ему;
    // обнуляем только указатели, чтобы ими не пользовались после остановки.
    m_convert = nullptr;
    m_volumeElement = nullptr;
    m_sourceDrop = nullptr;
    m_sink = nullptr;
    // Ветки кодеков принадлежат конвейеру и освобождены вместе с ним.
    m_chains.clear();

    m_url.clear();
    m_audioLinked = false;
    emit activeChanged();
}

void AudioPlayer::stop()
{
    destroyPipeline();
    setStatus(QString());
}
