#pragma once

#include <QString>

#include <gst/gst.h>

/**
 * Выбор декодера H.264 для конвейеров клиента.
 *
 * Вынесено из StreamPlayer в отдельный заголовок, когда появился второй
 * конвейер — архивный (ArchivePlayer). Декодер выбирать нужно одинаково:
 * разница в выборе между живым потоком и архивом означала бы, что на одной
 * и той же машине одно играет, а другое нет.
 *
 * Аппаратный вперёд не для красоты: 16 потоков 704×576 программным
 * декодером кладут процессор, а стена как раз для 16 ячеек и делается.
 */

#if defined(Q_OS_WIN)
/** Windows: d3d11h264dec из gst-plugins-bad, декодирование на видеокарте. */
inline QString preferredHardwareDecoder()
{
    return QStringLiteral("d3d11h264dec");
}
#elif defined(Q_OS_LINUX)
/** Linux: vaapidecodebin (Astra, Debian, Ubuntu). */
inline QString preferredHardwareDecoder()
{
    return QStringLiteral("vaapidecodebin");
}
#else
inline QString preferredHardwareDecoder()
{
    return QString();
}
#endif

/** Программный декодер: работает везде, где есть gst-plugins-libav. */
inline QString softwareDecoder()
{
    return QStringLiteral("avdec_h264");
}

/**
 * Декодер с проверкой наличия.
 *
 * Конвейер с отсутствующим элементом не собирается вообще, и выясняется это
 * только по тексту ошибки в интерфейсе. Так уже было на Linux: элемент
 * vaapidecodebin оказывается собран не во всех сборках, а клиент выбирал
 * его безусловно — ни одна ячейка не открывалась при живом потоке.
 */
inline QString chooseDecoder()
{
    const QString preferred = preferredHardwareDecoder();
    if (!preferred.isEmpty() && gst_element_factory_find(preferred.toUtf8().constData())) {
        return preferred;
    }
    return softwareDecoder();
}
