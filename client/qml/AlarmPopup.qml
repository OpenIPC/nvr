import QtQuick
import QtQuick.Controls.Basic

// Окно уведомления о тревоге поверх остальных окон.
//
// Нужно, когда окно стены не в фокусе: оператор ушёл в браузер или в
// почту, и карточка на стене за другим окном осталась бы незамеченной.
// Это подсказка, а не замена стене: окно не забирает фокус ввода
// (WindowDoesNotAcceptFocus), само закрывается через несколько секунд,
// а нажатие открывает камеру события на весь экран.
Window {
    id: popup

    property string cameraId: ""
    property string cameraName: ""
    property string lines: ""

    signal openRequested()
    signal dismissed()

    flags: Qt.Tool | Qt.FramelessWindowHint | Qt.WindowStaysOnTopHint
           | Qt.WindowDoesNotAcceptFocus
    width: 420
    height: 132
    color: "#1c1c1e"
    visible: false

    function open(id, name, text) {
        cameraId = id
        cameraName = name
        lines = text

        // Верхний правый угол основного экрана: там оператор и ищет
        // уведомления, а не в центре, где открыто его окно.
        var screen = Qt.application.screens.length > 0 ? Qt.application.screens[0] : null
        if (screen) {
            x = screen.virtualX + screen.width - width - 24
            y = screen.virtualY + 24
        }

        visible = true
        hideTimer.restart()
    }

    function dismiss() {
        hideTimer.stop()
        visible = false
        popup.dismissed()
    }

    Timer {
        id: hideTimer
        interval: 12000
        onTriggered: popup.dismiss()
    }

    Rectangle {
        anchors.fill: parent
        color: "#1c1c1e"
        border.width: 2
        border.color: "#e05252"
        radius: 6

        Column {
            anchors.fill: parent
            anchors.margins: 12
            spacing: 8

            Label {
                text: qsTr("ТРЕВОГА — %1").arg(popup.cameraName)
                color: "#ff6b6b"
                font.pixelSize: 15
                font.bold: true
            }

            Label {
                width: parent.width
                text: popup.lines
                color: "#ffffff"
                font.pixelSize: 13
                wrapMode: Text.WordWrap
            }

            Row {
                spacing: 8
                anchors.right: parent.right

                Button {
                    text: qsTr("Открыть")
                    onClicked: {
                        hideTimer.stop()
                        popup.visible = false
                        popup.openRequested()
                    }
                }
                Button {
                    text: qsTr("Скрыть")
                    onClicked: popup.dismiss()
                }
            }
        }
    }
}
