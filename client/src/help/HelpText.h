#pragma once

#include <QObject>
#include <QString>

/**
 * Документ справки клиента.
 *
 * Справка лежит обычным текстовым файлом рядом с интерфейсом
 * (qml/help.txt) и читается один раз при запуске. Файл, а не HTML и не
 * страница в сети: рабочие места операторов часто без выхода в интернет,
 * а правки в справке должны уметь делать те, кто не собирает клиент.
 *
 * Разметка самая простая: «# » и «## » — заголовки, «- » — пункт списка,
 * пустая строка разделяет абзацы, «**жирный**» — выделение. Разбирает её
 * окно справки в QML (HelpWindow.qml).
 */
class HelpText : public QObject
{
    Q_OBJECT

public:
    explicit HelpText(QObject *parent = nullptr);

    /** Текст документа; пустая строка — файла справки нет. */
    Q_INVOKABLE QString text() const;

    /** Откуда был прочитан документ: путь для сообщения об ошибке. */
    Q_INVOKABLE QString source() const;

private:
    /** Ищет документ там же, где интерфейс (см. main.cpp). */
    void locate();

    QString m_path;
    QString m_text;
};
