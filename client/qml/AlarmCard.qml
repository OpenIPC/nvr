import QtQuick
import QtQuick.Controls.Basic
import Nvr 1.0

// Карточка тревоги поверх стены.
//
// Показывается внутри окна, а не системным уведомлением: системное
// сообщение на дежурной машине легко пропустить (другое окно, другой
// монитор), а карточка поверх стены видна всегда. Системные уведомления
// остаются как дополнение — на этапе поставки.
//
// Карточка не перекрывает всю стену: оператору нужно видеть остальные
// камеры в момент тревоги, поэтому она занимает угол и не забирает фокус.
Item {
    id: card

    /** Событие из потока (см. LiveEvents). Пусто — карточка скрыта. */
    property var event: null

    signal openCamera(string cameraId, string cameraName)
    signal dismissed()

    visible: event !== null
    implicitWidth: 320
    // Высота считается по содержимому (см. cardColumn): у обычного Item
    // в QML дети размер не задают, поэтому связываем с высотой колонки.
    implicitHeight: cardColumn.implicitHeight + 24

    /** Понятное человеку название класса объекта. */
    function objectTitle(objectClass) {
        switch (objectClass) {
        case "person": return qsTr("человек")
        case "car": return qsTr("автомобиль")
        case "truck": return qsTr("грузовик")
        case "bus": return qsTr("автобус")
        case "motorcycle": return qsTr("мотоцикл")
        case "bicycle": return qsTr("велосипед")
        case "dog": return qsTr("собака")
        case "cat": return qsTr("кошка")
        case "": return qsTr("объект")
        }
        return objectClass
    }

    /**
     * Заголовок события: что произошло.
     *
     * Событие можно передать аргументом: такую же строку пишет
     * в ленту последних тревог стена (см. AlarmList), и дублировать
     * разбор полей в двух местах не нужно.
     */
    function headline(source) {
        const ev = source === undefined ? card.event : source
        if (ev === null || ev === undefined) {
            return ""
        }
        switch (ev.type) {
        case "detection":
            return qsTr("Обнаружено: %1").arg(card.objectTitle(ev.object_class))
        case "audio":
            return qsTr("Звук: %1").arg(card.objectTitle(ev.object_class))
        case "access": {
            const granted = ev.access_granted === true
            var text = granted ? qsTr("Проход разрешён") : qsTr("Проход запрещён")
            if (ev.person_name && ev.person_name.length > 0) {
                text += " — " + ev.person_name
            } else if (ev.card_number && ev.card_number.length > 0) {
                text += " — карта " + ev.card_number
            }
            return text
        }
        case "stream":
            return ev.online === true ? qsTr("Камера вернулась") : qsTr("Камера пропала")
        }
        return ev.text ? ev.text : qsTr("Событие")
    }

    /**
     * Поле события строкой.
     *
     * Поля без значения в событие не попадают вовсе, поэтому обращаться
     * к ним напрямую нельзя: `undefined && …` даёт предупреждение
     * «Unable to assign [undefined] to bool» и булево свойство остаётся
     * неопределённым.
     */
    function textField(name) {
        if (card.event === null) {
            return ""
        }
        const value = card.event[name]
        return value === undefined || value === null ? "" : String(value)
    }

    function captionText() { return card.textField("caption") }
    function snapshotUrl() { return card.textField("snapshot_url") }
    function cameraId() { return card.textField("camera_id") }
    /** Подключение, от которого пришло событие: у него свой адрес и токен. */
    function serverId() { return card.textField("server") }

    /** Тревожные события подчёркиваем красным, остальные нейтрально. */
    function isAlarm() {
        if (card.event === null) {
            return false
        }
        if (card.event.type === "access") {
            return card.event.access_granted !== true
        }
        if (card.event.type === "stream") {
            return card.event.online !== true
        }
        return true
    }

    Rectangle {
        anchors.fill: parent
        radius: 8
        // Фон полупрозрачный: под карточкой должно угадываться видео,
        // иначе оператор теряет контекст происходящего вокруг.
        color: card.isAlarm() ? "#cc3a1f1f" : "#cc1f2733"
        border.width: 1
        border.color: card.isAlarm() ? "#e05252" : "#3b7dd8"

        Column {
            id: cardColumn

            // Высота по содержимому, а не фиксированная: карточка стоит
            // поверх видео, и пустое место в ней закрывает камеры без дела.
            x: 12
            y: 12
            width: card.width - 24
            spacing: 8

            Row {
                spacing: 8
                width: parent.width

                Label {
                    text: card.isAlarm() ? qsTr("ТРЕВОГА") : qsTr("СОБЫТИЕ")
                    color: card.isAlarm() ? "#ff8a80" : "#8ab4f8"
                    font.bold: true
                    font.pixelSize: 12
                }

                Label {
                    text: card.event !== null && card.event.time
                          ? Qt.formatTime(new Date(card.event.time), "hh:mm:ss") : ""
                    color: "#9aa4b2"
                    font.pixelSize: 12
                }
            }

            Label {
                width: parent.width
                text: card.headline()
                color: "white"
                font.pixelSize: 14
                wrapMode: Text.WordWrap
            }

            Label {
                width: parent.width
                // Имя камеры: по нему оператор понимает, куда смотреть.
                text: card.event !== null && card.event.camera_name
                      ? card.event.camera_name : ""
                color: "#c5cdd8"
                font.pixelSize: 12
                elide: Text.ElideRight
            }

            // Описание кадра зрячей моделью: приходит отдельным сообщением
            // потока через несколько секунд после тревоги, поэтому строка
            // есть не всегда.
            //
            // Сравнение через явное приведение: у события без описания
            // поле не приходит вовсе, и `undefined && …` даёт предупреждение
            // «Unable to assign [undefined] to bool».
            Label {
                width: parent.width
                visible: card.captionText().length > 0
                text: card.captionText()
                color: "#9aa4b2"
                font.pixelSize: 12
                font.italic: true
                wrapMode: Text.WordWrap
                maximumLineCount: 3
                elide: Text.ElideRight
            }

            // Снимок события: кадр помогает понять, стоит ли открывать
            // камеру целиком, не переключая стену.
            Image {
                width: parent.width
                height: width * 9 / 16
                visible: card.snapshotUrl().length > 0
                source: visible ? Api.authorizedUrl(card.snapshotUrl(), card.serverId())
                                : ""
                fillMode: Image.PreserveAspectCrop
                cache: false
            }

            Row {
                spacing: 8

                Button {
                    visible: card.event !== null && card.cameraId().length > 0
                    text: qsTr("Открыть")
                    onClicked: card.openCamera(card.cameraId(),
                                               card.event.camera_name || "")
                }

                Button {
                    text: qsTr("Скрыть")
                    onClicked: card.dismissed()
                }
            }
        }
    }
}
