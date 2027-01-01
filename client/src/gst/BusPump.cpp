#include "gst/BusPump.h"

BusPump::BusPump(QObject *parent)
    : QObject(parent)
{
    m_timer.setInterval(100);
    connect(&m_timer, &QTimer::timeout, this, &BusPump::poll);
}

BusPump::~BusPump()
{
    reset();
}

void BusPump::watch(GstElement *pipeline, Handler handler)
{
    reset();
    if (!pipeline) {
        return;
    }
    m_bus = gst_element_get_bus(pipeline);
    if (!m_bus) {
        return;
    }
    m_handler = std::move(handler);
    m_timer.start();
}

void BusPump::reset()
{
    m_timer.stop();
    m_handler = nullptr;
    if (m_bus) {
        gst_object_unref(m_bus);
        m_bus = nullptr;
    }
}

void BusPump::poll()
{
    if (!m_bus || !m_handler) {
        return;
    }

    // Забираем всё накопившееся: смена состояний приходит пачкой, а очередь
    // шины от этого не должна расти. gst_bus_pop не ждёт — пустая очередь
    // возвращает nullptr сразу.
    while (GstMessage *message = gst_bus_pop(m_bus)) {
        m_handler(message);
        gst_message_unref(message);
    }
}
