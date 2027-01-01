import QtQuick
import QtQuick.Controls.Basic
import Nvr 1.0

// Одна камера на весь экран.
//
// Отдельное окно, а не разворот ячейки: дежурному часто нужно оставить
// стену как есть и посмотреть камеру поверх неё — например, когда сработала
// тревога. В полноэкранном режиме берём основной поток, а не субпоток:
// раз картинка одна, качество важнее числа потоков.
Window {
    id: viewer

    property string cameraId: ""
    property string cameraName: ""
    /** Показывать живые рамки детекций (то, что детектор видит сейчас). */
    property bool showTracks: true

    /** Время сервера для OSD; обновляется раз в секунду. */
    property string clockText: ""
    /** Рамки детекций этой камеры: {x,y,w,h} в долях кадра. */
    property var alarmBoxes: []
    /** Настройки наложения этой камеры (карточка камеры на сервере). */
    property var osd: ({
        enabled: true, show_name: true, show_time: true, show_boxes: true,
        position: "tl", x: 0.02, y: 0.02, size: "normal"
    })

    function normalizeOsd(raw) {
        var d = {
            enabled: true, show_name: true, show_time: true, show_boxes: true,
            position: "tl", x: 0.02, y: 0.02, size: "normal"
        }
        if (!raw) {
            return d
        }
        var keys = ["enabled", "show_name", "show_time", "show_boxes",
                    "position", "x", "y", "size"]
        for (var i = 0; i < keys.length; ++i) {
            if (raw[keys[i]] !== undefined && raw[keys[i]] !== null) {
                d[keys[i]] = raw[keys[i]]
            }
        }
        return d
    }

    function pad2(value) {
        return value < 10 ? "0" + value : "" + value
    }

    function refreshClock() {
        var d = new Date(Date.now() + Live.serverOffsetMs
                         + Live.serverTzOffsetSec * 1000)
        viewer.clockText = pad2(d.getUTCDate()) + "." + pad2(d.getUTCMonth() + 1)
            + "." + d.getUTCFullYear() + " "
            + pad2(d.getUTCHours()) + ":" + pad2(d.getUTCMinutes()) + ":"
            + pad2(d.getUTCSeconds())
    }

    function addAlarmBox(event) {
        var b = event.bbox
        var fw = Number(event.frame_w)
        var fh = Number(event.frame_h)
        if (!b || !(fw > 0) || !(fh > 0)) {
            return
        }
        var list = viewer.alarmBoxes.slice()
        list.push({
            x: Number(b.x) / fw,
            y: Number(b.y) / fh,
            w: Number(b.w) / fw,
            h: Number(b.h) / fh,
            cls: event.object_class || "",
            expires: Date.now() + 2500
        })
        if (list.length > 20) {
            list = list.slice(list.length - 20)
        }
        viewer.alarmBoxes = list
    }

    function pruneBoxes() {
        if (viewer.alarmBoxes.length === 0) {
            return
        }
        var now = Date.now()
        var kept = []
        for (var i = 0; i < viewer.alarmBoxes.length; ++i) {
            if (viewer.alarmBoxes[i].expires > now) {
                kept.push(viewer.alarmBoxes[i])
            }
        }
        if (kept.length !== viewer.alarmBoxes.length) {
            viewer.alarmBoxes = kept
        }
    }

    Timer {
        interval: 1000
        running: true
        repeat: true
        onTriggered: viewer.refreshClock()
    }

    Timer {
        interval: 500
        running: true
        repeat: true
        onTriggered: viewer.pruneBoxes()
    }

    Connections {
        target: Live
        function onEventReceived(event) {
            if (event.type === "detection" && event.camera_id === viewer.cameraId) {
                viewer.addAlarmBox(event)
            }
        }
    }

    color: "#000000"
    title: cameraName.length > 0 ? cameraName : qsTr("Камера")
    // Видимостью управляем только через visibility. Обращаться сразу
    // к двум свойствам (visible и visibility) нельзя: Qt выдаёт
    // «Conflicting properties 'visible' and 'visibility'», и окно может
    // не показаться (это предупреждение было в журнале на стенде).
    visibility: Window.Hidden

    function open(id, name) {
        cameraId = id
        // Имя берём у сервера, а не только из переданного: из плана или
        // ячейки оно может прийти пустым (камера без имени — тогда нужен
        // хотя бы адрес устройства).
        cameraName = name.length > 0 ? name : Api.cameraName(id)
        // Настройки наложения приходят вместе с карточкой камеры: то же,
        // что видит стена и телефон.
        var cam = Api.camera(id)
        osd = normalizeOsd(cam ? cam.osd : null)
        // Адрес потока выдаёт сервер: он знает внешний номер канала камеры
        // и проверяет право на просмотр именно этой камеры.
        Api.prepareStream(id)
        if (canControlPtz) {
            // Пресеты вытягиваем при открытии: они нужны сразу, а после
            // движения камеры список не меняется.
            Api.refreshPtzPresets(id)
        }
        // Сведения о звуке — оттуда же: по ним решается, показывать ли
        // кнопки звука и разговора для этой камеры.
        Api.refreshCameraAudio(id)
        visibility = Window.FullScreen
    }

    function dismiss() {
        // Останавливаем конвейеры до скрытия окна: иначе декодер и
        // устройство вывода остаются занятыми, хотя картинки и звука
        // уже никто не слышит.
        player.stop()
        audio.stop()
        Talk.stop()
        tracks.stop()
        visibility = Window.Hidden
        cameraId = ""
        cameraName = ""
    }

    onClosing: {
        player.stop()
        audio.stop()
        Talk.stop()
        tracks.stop()
    }

    /**
     * Можно ли управлять поворотом этой камеры.
     *
     * Три условия: известно, что камера поворотная; у вошедшего есть
     * право на управление; камера открыта. Право проверяет сервер —
     * здесь мы лишь не показываем заведомо недоступное.
     */
    readonly property bool canControlPtz: viewer.cameraId.length > 0
                                          && Api.cameraPtz(viewer.cameraId)
                                          && Api.can("ptz.control", viewer.cameraId)

    StreamPlayer {
        id: player
    }

    // Поток живых рамок этой камеры: пока окно открыто и рамки включены.
    TrackStream {
        id: tracks
    }

    readonly property string tracksUrl: {
        var logged = Api.authenticated
        return (viewer.showTracks && logged && viewer.cameraId.length > 0)
                ? Api.tracksStreamUrl(viewer.cameraId) : ""
    }

    onTracksUrlChanged: {
        if (viewer.tracksUrl.length > 0) {
            tracks.start(viewer.tracksUrl)
        } else {
            tracks.stop()
        }
    }

    // Адрес пересчитываем по счётчику revisions: prepareStream отвечает
    // не сразу, и до ответа адрес строится запасным путём.
    readonly property string streamUrl: {
        var revision = Api.streamsRevision
        return viewer.cameraId.length > 0 ? Api.streamUrl(viewer.cameraId, false) : ""
    }

    onStreamUrlChanged: {
        if (viewer.streamUrl.length > 0) {
            // Запись в журнал: на дежурной машине журнал — единственный
            // след причины, по которой картинки нет.
            console.log("камера", viewer.cameraId, "поток открывается")
            player.start(viewer.streamUrl)
        } else {
            player.stop()
        }
    }

    Item {
        anchors.fill: parent

        VideoItem {
            id: video
            anchors.fill: parent
            visible: player.active
        }

        // Рамки детекций этой камеры. Перевод в координаты окна делает
        // VideoItem.normalizedRect с учётом полей от «вписать».
        Repeater {
            model: viewer.alarmBoxes
            delegate: Rectangle {
                readonly property var mapped: {
                    var cellW = video.width
                    var cellH = video.height
                    var frameW = video.frameWidth
                    var frameH = video.frameHeight
                    if (!cellW || !cellH || !frameW || !frameH) {
                        return Qt.rect(0, 0, 0, 0)
                    }
                    return video.normalizedRect(modelData.x, modelData.y,
                                                modelData.w, modelData.h)
                }
                x: mapped.x
                y: mapped.y
                width: mapped.width
                height: mapped.height
                visible: player.active && viewer.osd.enabled && viewer.osd.show_boxes
                         && width > 0 && height > 0
                color: "transparent"
                border.width: 2
                radius: 2
                border.color: modelData.cls === "person" ? "#34c759" : "#0a84ff"
            }
        }

        // Живые рамки детекций: то, что детектор видит сейчас.
        //
        // В полноэкранном режиме оператор смотрит одну камеру, поэтому
        // рамки видны постоянно, пока включены: по ним проверяют, что
        // детектор вообще замечает объекты в этой зоне.
        Repeater {
            model: viewer.showTracks ? tracks.boxes : []

            delegate: Item {
                readonly property var mapped: {
                    var cellW = video.width
                    var cellH = video.height
                    var frameW = video.frameWidth
                    var frameH = video.frameHeight
                    if (!cellW || !cellH || !frameW || !frameH) {
                        return Qt.rect(0, 0, 0, 0)
                    }
                    return video.normalizedRect(modelData.x, modelData.y,
                                                modelData.w, modelData.h)
                }
                x: mapped.x
                y: mapped.y
                width: mapped.width
                height: mapped.height
                visible: player.active && viewer.osd.enabled && viewer.osd.show_boxes
                         && width > 0 && height > 0

                Rectangle {
                    anchors.fill: parent
                    color: "transparent"
                    border.width: 2
                    radius: 2
                    border.color: modelData.cls === "person" ? "#34c759"
                                  : (modelData.cls === "plate" ? "#ff9f0a" : "#0a84ff")
                    opacity: 0.85
                }

                Label {
                    visible: modelData.text.length > 0
                    text: modelData.text
                    color: "#ffffff"
                    font.pixelSize: 14
                    padding: 3
                    background: Rectangle {
                        color: "#99000000"
                        radius: 3
                    }
                    anchors.left: parent.left
                    anchors.top: parent.bottom
                }
            }
        }

        // Пока поток не пошёл — снимок кадра: чёрный прямоугольник на
        // весь экран не отличить от неработающей камеры.
        Image {
            anchors.fill: parent
            visible: !player.active && viewer.cameraId.length > 0
            source: viewer.cameraId.length > 0 ? Api.snapshotUrl(viewer.cameraId) : ""
            fillMode: Image.PreserveAspectFit
            cache: false
        }

        Connections {
            target: player
            function onFrameReady(image) {
                video.setFrame(image)
            }
            function onStatusChanged() {
                // Ошибки потока пишем в журнал: без этого «чёрный экран»
                // в отчёте не отличить от недоступного медиасервера,
                // неверного адреса или отсутствующей камеры.
                if (player.status.length > 0) {
                    console.warn("камера", viewer.cameraId, "поток:", player.status)
                }
            }
        }

        // Выход: Escape и двойное нажатие. На дежурной машине мышь под
        // рукой, а клавиатуру могут и не найти.
        Shortcut {
            sequence: StandardKey.Cancel
            onActivated: viewer.dismiss()
        }

        Rectangle {
            anchors.fill: parent
            color: "transparent"

            MouseArea {
                anchors.fill: parent
                acceptedButtons: Qt.LeftButton
                onDoubleClicked: viewer.dismiss()
            }
        }

        Rectangle {
            anchors.left: parent.left
            anchors.top: parent.top
            anchors.margins: 16
            radius: 6
            color: "#99000000"
            width: header.width + 24
            height: header.height + 16

            Row {
                id: header
                anchors.centerIn: parent
                spacing: 12

                Label {
                    text: viewer.cameraName.length > 0 ? viewer.cameraName : qsTr("Камера")
                    color: "white"
                    font.pixelSize: 16
                }

                // Время сервера: то же, что на стене и в архиве.
                Label {
                    visible: viewer.osd.enabled && viewer.osd.show_time
                    text: viewer.clockText
                    color: "white"
                    font.pixelSize: 14
                    font.family: "monospace"
                }

                Label {
                    text: player.status
                    color: "#ffb300"
                }
            }
        }

        Button {
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: 16
            text: qsTr("Закрыть (Esc)")
            onClicked: viewer.dismiss()
        }

        // Живые рамки детекций: в полноэкранном окне одна камера, поэтому
        // поток рамок один и включает его переключатель.
        Button {
            id: tracksButton
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.topMargin: 56
            anchors.margins: 16
            width: 200
            checkable: true
            checked: viewer.showTracks
            text: viewer.showTracks ? qsTr("Фигуры видны") : qsTr("Показывать фигуры")
            onClicked: viewer.showTracks = checked
        }

        // Панель звука — под кнопкой закрытия. Кнопки показываются по
        // праву, а НЕ по серверным пометкам «есть микрофон» и «включён»:
        // проверено на камере канала 1 — в её настройках стоит «звук
        // выключен», а поток при этом несёт дорожку pcm_alaw. Пометки
        // описывают обработку звука на сервере и о содержимом потока
        // ничего не говорят, а скрытая кнопка лишала оператора
        // возможности просто попробовать.
        Column {
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.topMargin: 104
            anchors.margins: 16
            spacing: 8
            width: 200

            Button {
                width: parent.width
                visible: Api.can("audio.listen", viewer.cameraId)
                checkable: true
                checked: audio.active
                text: audio.active ? qsTr("Звук включён") : qsTr("Включить звук")
                onClicked: {
                    if (audio.active) {
                        audio.stop()
                    } else {
                        // Основной поток: в нём аудиодорожка есть у большего
                        // числа камер, чем в субпотоке сетки.
                        audio.start(Api.streamUrl(viewer.cameraId, false))
                    }
                }
            }

            Slider {
                width: parent.width
                visible: Api.can("audio.listen", viewer.cameraId)
                from: 0
                to: 1
                value: audio.volume
                onMoved: audio.volume = value
            }

            // Разговор: нажал — говоришь. Кнопка не «залипающая», потому
            // что открытый микрофон без присмотра — это запись всего,
            // что происходит в диспетчерской.
            Button {
                width: parent.width
                visible: Api.can("audio.talk", viewer.cameraId)
                text: Talk.active ? qsTr("Говорить… (отпустить — стоп)") : qsTr("Удерживать для разговора")
                onPressed: Talk.start(viewer.cameraId)
                onReleased: Talk.stop()
            }

            Label {
                width: parent.width
                visible: text.length > 0
                text: audio.status.length > 0 ? audio.status : Talk.status
                color: "#ffb300"
                font.pixelSize: 11
                wrapMode: Text.WordWrap
            }

            // Факт, а не догадка: дорожки в потоке нет — клиент это проверил
            // сам (см. AudioPlayer, проверка через пять секунд). Пометки
            // сервера тут не при чём, поэтому и не показываем их.
            Label {
                width: parent.width
                visible: Api.talkError.length > 0
                text: Api.talkError
                color: "#ff8a80"
                font.pixelSize: 11
                wrapMode: Text.WordWrap
            }

            // Сервер не отдал настройки звука: без этого текста отсутствие
            // кнопок звука выглядело как недоработка клиента.
            Label {
                width: parent.width
                visible: Api.audioError.length > 0
                text: Api.audioError
                color: "#ff8a80"
                font.pixelSize: 11
                wrapMode: Text.WordWrap
            }
        }

        // Звук — отдельным конвейером от видео.
        //
        // Камера может отдавать только картинку, и тогда неудача со звуком
        // не должна уносить видео. И наоборот: для звука хватает канала
        // пониже, а видео в полноэкранном режиме хочется лучшим.
        AudioPlayer {
            id: audio
        }

        // Пульт поворота — в правом нижнем углу: он не закрывает картинку
        // в центре, а под рукой он нужен именно тогда, когда смотришь поток.
        PtzPanel {
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: 16
            visible: viewer.canControlPtz
            cameraId: viewer.cameraId
        }
    }
}
