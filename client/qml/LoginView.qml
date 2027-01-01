import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Форма входа. Адрес сервера вводится вручную: у каждого рабочего места
// он свой, и подбирать его автоматически — лишняя работа для оператора,
// который этот адрес и так знает.
Item {
    id: loginView

    ColumnLayout {
        anchors.centerIn: parent
        width: Math.min(loginView.width - 80, 420)
        spacing: 12

        Label {
            text: qsTr("Вход на сервер")
            font.pixelSize: 22
            font.bold: true
        }

        // Сохранённые серверы: их может быть несколько, и вход на второй
        // сервер не должен требовать удаления первого. Список показывает,
        // какие уже заведены; новый адрес просто вводится в поле ниже.
        ComboBox {
            id: savedServers
            Layout.fillWidth: true
            visible: Api.connections.length > 0
            model: Api.connections
            textRole: "name"
            onActivated: function (index) {
                if (index >= 0 && index < Api.connections.length) {
                    server.text = Api.connections[index].url
                    user.text = Api.connections[index].user
                    password.text = ""
                    password.forceActiveFocus()
                }
            }
        }

        TextField {
            id: server
            Layout.fillWidth: true
            // Адрес уже сохранён при прошлом входе: подставляем его, чтобы
            // после истечения сессии оператор не вводил всё заново.
            text: Api.serverUrl
            placeholderText: qsTr("Адрес сервера: 192.168.1.111:3001")
        }

        TextField {
            id: user
            Layout.fillWidth: true
            text: Api.savedLogin
            placeholderText: qsTr("Логин")
        }

        TextField {
            id: password
            Layout.fillWidth: true
            placeholderText: qsTr("Пароль")
            echoMode: TextInput.Password
            // Enter на поле пароля отправляет форму: оператор за клавиатурой
            // ждёт именно этого, а не поиска кнопки мышью.
            onAccepted: Api.login(server.text, user.text, password.text)
        }

        Label {
            Layout.fillWidth: true
            wrapMode: Text.WordWrap
            visible: Api.lastError.length > 0
            color: "#c62828"
            text: Api.lastError
        }

        Button {
            Layout.fillWidth: true
            text: Api.busy ? qsTr("Вход…") : qsTr("Войти")
            enabled: !Api.busy
            onClicked: Api.login(server.text, user.text, password.text)
        }

        Label {
            Layout.fillWidth: true
            wrapMode: Text.WordWrap
            font.pixelSize: 12
            color: "#666"
            text: qsTr("Видео идёт через медиасервер: %1:%2. Порт меняется в настройках клиента.")
                .arg(Api.mediaServerHost())
                .arg(Api.mediaServerPort())
        }

        Label {
            Layout.fillWidth: true
            wrapMode: Text.WordWrap
            font.pixelSize: 12
            color: "#666"
            text: qsTr("Серверов может быть несколько: войдите на другой адрес — "
                       + "он добавится в список, а камеры обоих серверов окажутся "
                       + "на одной стене.")
        }
    }
}
