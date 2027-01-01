import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Справка клиента: документ из поставки, без выхода в интернет.
//
// Текст лежит рядом с интерфейсом (help.txt) и разбирается здесь: так
// справку правят обычным редактором, а окно остаётся простым — заголовок,
// абзац и пункт списка. Для документа на экран этого достаточно.
Window {
    id: helpWindow

    /** Разобранный документ: заголовки, абзацы и пункты. */
    property var blocks: []
    /** Причина, по которой документа нет. */
    property string missing: ""

    title: qsTr("Справка")
    visibility: Window.Hidden

    /** Открывает справку, перечитывая документ: его могли поправить. */
    function open() {
        var raw = Help.text()
        if (raw.length === 0) {
            blocks = []
            missing = qsTr("Документ справки не найден рядом с программой. "
                           + "Переустановите клиент: справка входит в поставку.")
        } else {
            blocks = parseDocument(raw)
            missing = ""
        }
        visibility = Window.FullScreen
        content.y = 0
    }

    function dismiss() {
        visibility = Window.Hidden
    }

    /**
     * Разбирает документ на блоки.
     *
     * Простая разметка: «# » и «## » — заголовки, «- » — пункт списка,
     * пустая строка разделяет абзацы. Строки одного абзаца склеиваются
     * в один блок: в файле они перенесены по ширине, а не по смыслу.
     */
    function parseDocument(raw) {
        var lines = raw.split("\n")
        var result = []
        var paragraph = []

        function flush() {
            if (paragraph.length > 0) {
                result.push({ kind: "p", text: paragraph.join(" ") })
                paragraph = []
            }
        }

        for (var i = 0; i < lines.length; ++i) {
            var line = lines[i].replace(/\s+$/, "")
            var trimmed = line.replace(/^\s+/, "")

            if (trimmed.length === 0) {
                flush()
                continue
            }
            if (trimmed.indexOf("## ") === 0) {
                flush()
                result.push({ kind: "h2", text: trimmed.substring(3) })
                continue
            }
            if (trimmed.indexOf("# ") === 0) {
                flush()
                result.push({ kind: "h1", text: trimmed.substring(2) })
                continue
            }
            if (trimmed.indexOf("- ") === 0) {
                flush()
                result.push({ kind: "li", text: trimmed.substring(2) })
                continue
            }
            paragraph.push(trimmed)
        }
        flush()
        return result
    }

    /** Выделение в тексте: «**жирный**» — единственное, что есть в справке. */
    function rich(text) {
        return String(text).replace(/\*\*(.+?)\*\*/g, "<b>$1</b>")
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Rectangle {
            Layout.fillWidth: true
            Layout.preferredHeight: 48
            color: "#18181b"

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 12
                anchors.rightMargin: 12
                spacing: 8

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Справка")
                    color: "#ffffff"
                    font.pixelSize: 15
                }

                Button {
                    text: qsTr("Наверх")
                    enabled: content.contentY > 0
                    onClicked: content.contentY = 0
                }

                ToolButton {
                    text: "✕"
                    onClicked: helpWindow.dismiss()
                }
            }
        }

        Flickable {
            id: content
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentHeight: sheet.implicitHeight + 32
            boundsBehavior: Flickable.StopAtBounds

            ColumnLayout {
                id: sheet
                x: Math.max(24, (content.width - Math.min(880, content.width - 48)) / 2)
                y: 16
                width: Math.min(880, content.width - 48)
                spacing: 8

                Label {
                    Layout.fillWidth: true
                    visible: helpWindow.missing.length > 0
                    text: helpWindow.missing
                    color: "#ff8a80"
                    wrapMode: Text.WordWrap
                }

                Repeater {
                    model: helpWindow.blocks

                    delegate: Label {
                        required property var modelData
                        Layout.fillWidth: true
                        Layout.leftMargin: modelData.kind === "li" ? 16 : 0
                        text: {
                            if (modelData.kind === "li") {
                                return "• " + helpWindow.rich(modelData.text)
                            }
                            return helpWindow.rich(modelData.text)
                        }
                        textFormat: Text.RichText
                        wrapMode: Text.WordWrap
                        color: modelData.kind === "h1" ? "#ffffff"
                             : (modelData.kind === "h2" ? "#ffffff" : "#c7ccd3")
                        font.pixelSize: modelData.kind === "h1" ? 22
                                      : (modelData.kind === "h2" ? 16 : 13)
                        font.bold: modelData.kind === "h1" || modelData.kind === "h2"
                        topPadding: modelData.kind === "h1" ? 0
                                  : (modelData.kind === "h2" ? 10 : 0)
                    }
                }
            }
        }
    }
}
