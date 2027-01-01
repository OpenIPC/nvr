import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts

// Блок «Подсказка»: короткое объяснение, что делать с настройкой и почему
// она устроена именно так.
//
// Отдельный элемент, а не подпись в каждом окне: текст подсказки — это
// то, что чаще всего правят по отзывам операторов, и держать его в одном
// месте проще, чем искать по окнам. Оформление тоже общее — иначе
// в одном окне подсказка бросалась бы в глаза, а в другом терялась.
Rectangle {
    id: tip

    /** Заголовок блока. */
    property string title: qsTr("Подсказка")
    /** Текст подсказки: одна-две фразы, без разметки. */
    property string text: ""

    implicitHeight: column.implicitHeight + 20
    color: "#16202b"
    border.width: 1
    border.color: "#243244"
    radius: 6

    ColumnLayout {
        id: column
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: 10
        spacing: 4

        Label {
            text: tip.title
            color: "#8ec5ff"
            font.pixelSize: 12
            font.bold: true
        }

        Label {
            Layout.fillWidth: true
            text: tip.text
            color: "#c7ccd3"
            font.pixelSize: 12
            wrapMode: Text.WordWrap
        }
    }
}
