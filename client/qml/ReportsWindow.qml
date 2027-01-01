import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Сводка по камере за период: пересечения линии, посетители и тепловая
// карта.
//
// Числа, а не графики: в сводку смотрят, чтобы ответить на вопрос «сколько
// прошло и где стоят», и по двум-трём цифрам это видно сразу. Графики
// остаются в веб-интерфейсе, где для них есть место и курсор мыши.
//
// Отдельное окно, а не вкладка архива: сводка про период (сутки, неделя,
// месяц), а архив — про конкретный момент.
Window {
    id: reports

    /** Камера в ключе клиента: по нему видно, на каком она сервере. */
    property string cameraId: ""
    property string cameraName: ""
    /** Период сводки в часах: 24 — сутки, 168 — неделя, 720 — месяц. */
    property int hours: 24
    /** Короткое сообщение оператору. */
    property string notice: ""

    readonly property var periods: [
        { hours: 24, title: qsTr("Сутки") },
        { hours: 168, title: qsTr("7 суток") },
        { hours: 720, title: qsTr("30 суток") }
    ]

    /** Период подписью: в заголовке окна и в тексте подсказки. */
    readonly property string periodTitle: hours === 24 ? qsTr("сутки")
                                     : (hours === 168 ? qsTr("7 суток") : qsTr("30 суток"))

    title: cameraName.length > 0 ? qsTr("Отчёты — %1").arg(cameraName) : qsTr("Отчёты")
    visibility: Window.Hidden

    /** Открывает сводку по камере; имя — подпись в заголовке. */
    function open(key, name) {
        cameraId = key
        cameraName = name && name.length > 0 ? name : Api.cameraName(key)
        hours = 24
        notice = ""
        visibility = Window.FullScreen
        Api.loadCameraReport(cameraId, hours)
    }

    function dismiss() {
        visibility = Window.Hidden
        cameraId = ""
        cameraName = ""
    }

    /** Переключает период и сразу перечитывает сводку. */
    function setHours(value) {
        if (hours === value) {
            return
        }
        hours = value
        Api.loadCameraReport(cameraId, hours)
    }

    /** Момент точки разбивки: «06.12» или «06.12 14:00». */
    function pointLabel(at) {
        // Сервер отдаёт локальное время без пояса: «2026-12-06T00:00:00».
        if (!at || at.length < 10) {
            return at ? at : "—"
        }
        var day = at.substring(8, 10) + "." + at.substring(5, 7)
        if (at.length >= 16 && at.substring(11, 16) !== "00:00") {
            return day + " " + at.substring(11, 16)
        }
        return day
    }

    /** Точки разбивки посетителей: по часам или по дням, как их отдал сервер. */
    function visitorPoints() {
        var points = Api.reportVisitors.points
        return points ? points : []
    }

    /** Занятых клеток тепловой карты — по ним видно, покрыт ли кадр целиком. */
    function heatmapCells() {
        var cells = Api.reportHeatmap.cells
        return cells ? cells.length : 0
    }

    Connections {
        target: Api
        function onReportChanged() {
            if (Api.reportError.length > 0) {
                reports.notice = Api.reportError
            }
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Верхняя строка: камера, период, обновление, закрытие.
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
                    text: reports.cameraName
                    color: "#ffffff"
                    font.pixelSize: 15
                }

                Repeater {
                    model: reports.periods
                    delegate: Button {
                        required property var modelData
                        text: modelData.title
                        checkable: true
                        checked: reports.hours === modelData.hours
                        onClicked: reports.setHours(modelData.hours)
                    }
                }

                Button {
                    text: Api.reportBusy ? qsTr("Считаю…") : qsTr("Обновить")
                    enabled: !Api.reportBusy && reports.cameraId.length > 0
                    onClicked: Api.loadCameraReport(reports.cameraId, reports.hours)
                }

                ToolButton {
                    text: "✕"
                    onClicked: reports.dismiss()
                }
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.margins: 12
            spacing: 10

            RowLayout {
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: 10

                // Пересечения линии: сколько объектов прошло через неё.
                Frame {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    padding: 12

                    ColumnLayout {
                        anchors.fill: parent
                        spacing: 6

                        Label {
                            text: qsTr("Пересечение линии")
                            color: "#ffffff"
                            font.bold: true
                        }

                        Label {
                            text: qsTr("За: %1").arg(reports.periodTitle)
                            color: "#8e8e93"
                            font.pixelSize: 11
                        }

                        GridLayout {
                            Layout.fillWidth: true
                            columns: 2
                            columnSpacing: 16
                            rowSpacing: 8

                            Label { text: qsTr("Вперёд"); color: "#8e8e93" }
                            Label {
                                text: Api.reportCrossings.forward !== undefined
                                      ? Api.reportCrossings.forward : "—"
                                color: "#34c759"
                                font.pixelSize: 15
                            }

                            Label { text: qsTr("Назад"); color: "#8e8e93" }
                            Label {
                                text: Api.reportCrossings.backward !== undefined
                                      ? Api.reportCrossings.backward : "—"
                                color: "#ff9f0a"
                                font.pixelSize: 15
                            }

                            Label { text: qsTr("Всего"); color: "#8e8e93" }
                            Label {
                                text: Api.reportCrossings.total !== undefined
                                      ? Api.reportCrossings.total : "—"
                                color: "#ffffff"
                                font.pixelSize: 15
                            }
                        }

                        Item { Layout.fillHeight: true }

                        Label {
                            Layout.fillWidth: true
                            wrapMode: Text.WordWrap
                            color: "#6e6e73"
                            font.pixelSize: 11
                            text: qsTr("Линия задаётся в окне «Аналитика…». Если числа нулевые, "
                                       + "проверьте, что линия проведена через проход.")
                        }
                    }
                }

                // Посетители: вход и выход по линии, разбивка по дням.
                Frame {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    padding: 12

                    ColumnLayout {
                        anchors.fill: parent
                        spacing: 6

                        Label {
                            text: qsTr("Посетители")
                            color: "#ffffff"
                            font.bold: true
                        }

                        Label {
                            text: qsTr("Люди на линии, за: %1").arg(reports.periodTitle)
                            color: "#8e8e93"
                            font.pixelSize: 11
                        }

                        RowLayout {
                            spacing: 16

                            Label {
                                text: qsTr("Вошло: %1").arg(Api.reportVisitors.entered !== undefined
                                                            ? Api.reportVisitors.entered : "—")
                                color: "#34c759"
                            }

                            Label {
                                text: qsTr("Вышло: %1").arg(Api.reportVisitors.exited !== undefined
                                                            ? Api.reportVisitors.exited : "—")
                                color: "#ff9f0a"
                            }

                            Label {
                                text: qsTr("Всего: %1").arg(Api.reportVisitors.total !== undefined
                                                            ? Api.reportVisitors.total : "—")
                                color: "#ffffff"
                            }
                        }

                        // Разбивка списком, а не столбиками: в сводке нужен
                        // ответ «в какие сутки сколько», а не форма кривой.
                        ListView {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            clip: true
                            model: reports.visitorPoints()
                            spacing: 4

                            delegate: RowLayout {
                                required property var modelData
                                width: ListView.view.width
                                spacing: 8

                                Label {
                                    text: reports.pointLabel(modelData.at)
                                    color: "#c7ccd3"
                                    font.pixelSize: 12
                                    Layout.preferredWidth: 60
                                }
                                Label {
                                    text: qsTr("вошло %1").arg(modelData.entered)
                                    color: "#34c759"
                                    font.pixelSize: 12
                                }
                                Label {
                                    text: qsTr("вышло %1").arg(modelData.exited)
                                    color: "#ff9f0a"
                                    font.pixelSize: 12
                                }
                            }
                        }

                        Label {
                            visible: reports.visitorPoints().length === 0
                            Layout.fillWidth: true
                            wrapMode: Text.WordWrap
                            color: "#6e6e73"
                            font.pixelSize: 11
                            text: qsTr("Пересечений линии за этот срок нет.")
                        }
                    }
                }

                // Тепловая карта: где подолгу стоят люди.
                Frame {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    padding: 12

                    ColumnLayout {
                        anchors.fill: parent
                        spacing: 6

                        Label {
                            text: qsTr("Тепловая карта")
                            color: "#ffffff"
                            font.bold: true
                        }

                        Label {
                            text: qsTr("Где бывают люди, за: %1").arg(reports.periodTitle)
                            color: "#8e8e93"
                            font.pixelSize: 11
                        }

                        GridLayout {
                            Layout.fillWidth: true
                            columns: 2
                            columnSpacing: 16
                            rowSpacing: 8

                            Label { text: qsTr("Попаданий"); color: "#8e8e93" }
                            Label {
                                text: Api.reportHeatmap.total !== undefined
                                      ? Api.reportHeatmap.total : "—"
                                color: "#ffffff"
                                font.pixelSize: 15
                            }

                            Label { text: qsTr("В самой занятой клетке"); color: "#8e8e93" }
                            Label {
                                text: Api.reportHeatmap.max !== undefined
                                      ? Api.reportHeatmap.max : "—"
                                color: "#ffffff"
                                font.pixelSize: 15
                            }

                            Label { text: qsTr("Занято клеток"); color: "#8e8e93" }
                            Label {
                                text: Api.reportHeatmap.grid_w !== undefined
                                      ? qsTr("%1 из %2").arg(reports.heatmapCells())
                                                          .arg(Api.reportHeatmap.grid_w
                                                               * Api.reportHeatmap.grid_h)
                                      : "—"
                                color: "#ffffff"
                                font.pixelSize: 15
                            }
                        }

                        Item { Layout.fillHeight: true }

                        Label {
                            Layout.fillWidth: true
                            wrapMode: Text.WordWrap
                            color: "#6e6e73"
                            font.pixelSize: 11
                            text: qsTr("Сетка клеток считается по кадру камеры; зоны детекции "
                                       + "и чёрные зоны из неё вычтены.")
                        }
                    }
                }
            }

            // Подсказка: что это за числа и что с ними делать.
            TipBlock {
                Layout.fillWidth: true
                text: qsTr("Сводка за %1: пересечения линии — сколько объектов прошло через "
                           + "нарисованную линию в обе стороны; посетители — люди, вошедшие "
                           + "и вышедшие по линии; тепловая карта — куда чаще всего попадают "
                           + "люди в кадре. Числа полезны, когда камеру только поставили или "
                           + "перенастроили: видно, та ли зона и та ли линия выбраны.")
                      .arg(reports.periodTitle)
            }

            Label {
                Layout.fillWidth: true
                visible: reports.notice.length > 0
                text: reports.notice
                color: "#ff8a80"
                wrapMode: Text.WordWrap
            }
        }
    }
}
