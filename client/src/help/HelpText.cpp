#include "help/HelpText.h"

#include <QCoreApplication>
#include <QDebug>
#include <QDir>
#include <QFile>
#include <QFileInfo>

HelpText::HelpText(QObject *parent)
    : QObject(parent)
{
    locate();
}

void HelpText::locate()
{
    // Копии те же, что и у интерфейса: переносимая сборка держит справку
    // рядом с программой, пакет .deb — в /usr/share/nvr-wall. Порядок тоже
    // тот же: распакованную сборку нельзя подменять установленным пакетом.
    const QStringList candidates = {
        QCoreApplication::applicationDirPath() + QStringLiteral("/qml/help.txt"),
        QStringLiteral("/usr/share/nvr-wall/qml/help.txt"),
    };

    for (const QString &path : candidates) {
        if (!QFileInfo::exists(path)) {
            continue;
        }
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) {
            qWarning("Справка не открылась (%s): %s", qPrintable(path),
                     qPrintable(file.errorString()));
            continue;
        }
        m_path = path;
        m_text = QString::fromUtf8(file.readAll());
        return;
    }

    // Отсутствие справки не ошибка запуска: клиент работает и без неё,
    // а окно справки скажет, что документа нет.
    qWarning("Документ справки не найден: ни рядом с интерфейсом, "
             "ни в /usr/share/nvr-wall");
}

QString HelpText::text() const
{
    return m_text;
}

QString HelpText::source() const
{
    return m_path;
}
