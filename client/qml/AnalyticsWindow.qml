import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Настройка аналитики камеры: кадр, зоны, детекторы и пороги.
//
// Окно нужное дежурному, а не только администратору: зоны и пороги чаще
// всего правят по месту — когда камера смотрит на новую площадку или
// детектор ловит не то. Раньше это можно было сделать только в
// веб-интерфейсе.
//
// Настройки отправляются на сервер целиком (см. Api.saveDetection): полей
// много, и половины из них в окне нет — частичное сохранение стёрло бы
// их. Поэтому всё, что окно не трогает, уезжает обратно как пришло.
Window {
    id: analytics

    property string cameraId: ""
    property string cameraName: ""

    /**
     * Рабочая копия настроек.
     *
     * Правки идут в копию, а не в ответ сервера: «Отмена» тогда — это
     * просто уход из окна, а не откат по одному полю.
     */
    property var settings: ({})
    /** Что рисуем: zone — зона детекции, ignore — чёрная зона, line, plate. */
    property string zoneTarget: "zone"
    /** Какую чёрную зону правим. */
    property int ignoreIndex: 0
    /** Счётчик правок: по нему перерисовывается наложение. */
    property int revision: 0
    /** Короткое сообщение оператору (сохранено, ошибка). */
    property string notice: ""
    /** Показывать живые рамки детекций — проверка настройки на месте. */
    property bool showTracks: true
    /** Метка времени для перезапроса кадра (обход кэша картинки). */
    property int frameNonce: 0

    readonly property var objectClasses: ["person", "car", "truck", "bus", "motorcycle", "bicycle"]
    readonly property var detectTypes: [
        { key: "object", title: qsTr("объекты") },
        { key: "line", title: qsTr("пересечение линии") },
        { key: "face", title: qsTr("лица") },
        { key: "plate", title: qsTr("номера") }
    ]
    readonly property var classNames: ({
        person: qsTr("человек"), car: qsTr("легковая"), truck: qsTr("грузовик"),
        bus: qsTr("автобус"), motorcycle: qsTr("мотоцикл"), bicycle: qsTr("велосипед")
    })

    title: cameraName.length > 0 ? qsTr("Аналитика — %1").arg(cameraName) : qsTr("Аналитика")
    visibility: Window.Hidden

    function clone(value) {
        return JSON.parse(JSON.stringify(value))
    }

    /** Сообщает интерфейсу, что настройки изменились. */
    function touch() {
        settings = clone(settings)
        revision++
        canvas.requestPaint()
    }

    function open(key, name) {
        cameraId = key
        cameraName = name && name.length > 0 ? name : Api.cameraName(key)
        settings = ({})
        zoneTarget = "zone"
        ignoreIndex = 0
        notice = ""
        frameNonce++
        Api.loadDetection(cameraId)
        Api.loadPtzAuto(cameraId)
        Api.loadPtzTrack(cameraId)
        visibility = Window.FullScreen
    }

    function dismiss() {
        tracks.stop()
        visibility = Window.Hidden
        cameraId = ""
        cameraName = ""
    }

    onClosing: tracks.stop()

    function setFlag(name, value) {
        settings[name] = value
        touch()
    }

    function setNumber(name, value) {
        settings[name] = value
        touch()
    }

    function setText(name, value) {
        settings[name] = value
        touch()
    }

    function hasInList(name, value) {
        var list = settings[name]
        if (!list) {
            // Настройки ещё не пришли или поля нет: считаем, что галочка
            // не стоит. Возвращать undefined нельзя — CheckBox ругается.
            return false
        }
        return list.indexOf(value) >= 0
    }

    function toggleInList(name, value) {
        var list = settings[name] ? settings[name].slice() : []
        var index = list.indexOf(value)
        if (index >= 0) {
            list.splice(index, 1)
        } else {
            list.push(value)
        }
        settings[name] = list
        touch()
    }

    /** Точки того, что сейчас рисуем. */
    function targetPoints() {
        if (zoneTarget === "line") {
            return settings.line ? settings.line : []
        }
        if (zoneTarget === "ignore") {
            var zones = settings.ignore_zones ? settings.ignore_zones : []
            return ignoreIndex < zones.length ? zones[ignoreIndex] : []
        }
        var field = zoneTarget === "plate" ? "plate_zone" : "zone"
        return settings[field] ? settings[field] : []
    }

    /** Ставит точку в редактируемый контур (координаты — доли кадра). */
    function addPoint(nx, ny) {
        var point = { x: nx, y: ny }

        if (zoneTarget === "line") {
            // Линия — ровно две точки: третьим щелчком начинаем заново,
            // иначе оператор не понял бы, куда делась первая.
            var line = settings.line ? settings.line.slice() : []
            if (line.length >= 2) {
                line = []
            }
            line.push(point)
            settings.line = line
        } else if (zoneTarget === "ignore") {
            var zones = settings.ignore_zones ? clone(settings.ignore_zones) : []
            while (zones.length <= ignoreIndex) {
                zones.push([])
            }
            zones[ignoreIndex].push(point)
            settings.ignore_zones = zones
        } else {
            var field = zoneTarget === "plate" ? "plate_zone" : "zone"
            var pts = settings[field] ? settings[field].slice() : []
            pts.push(point)
            settings[field] = pts
        }
        touch()
    }

    function removeLastPoint() {
        if (zoneTarget === "line") {
            var line = settings.line ? settings.line.slice() : []
            line.pop()
            settings.line = line
        } else if (zoneTarget === "ignore") {
            var zones = settings.ignore_zones ? clone(settings.ignore_zones) : []
            if (ignoreIndex < zones.length) {
                zones[ignoreIndex].pop()
            }
            settings.ignore_zones = zones
        } else {
            var field = zoneTarget === "plate" ? "plate_zone" : "zone"
            var pts = settings[field] ? settings[field].slice() : []
            pts.pop()
            settings[field] = pts
        }
        touch()
    }

    function clearTarget() {
        if (zoneTarget === "line") {
            settings.line = []
        } else if (zoneTarget === "ignore") {
            var zones = settings.ignore_zones ? clone(settings.ignore_zones) : []
            if (ignoreIndex < zones.length) {
                zones[ignoreIndex] = []
            }
            settings.ignore_zones = zones
        } else {
            var field = zoneTarget === "plate" ? "plate_zone" : "zone"
            settings[field] = []
        }
        touch()
    }

    /** Добавляет ещё одну чёрную зону и начинает её править. */
    function addIgnoreZone() {
        var zones = settings.ignore_zones ? clone(settings.ignore_zones) : []
        zones.push([])
        settings.ignore_zones = zones
        zoneTarget = "ignore"
        ignoreIndex = zones.length - 1
        touch()
    }

    /** Прямоугольник кадра внутри области показа (вписан по пропорциям). */
    function frameRect() {
        var w = frame.paintedWidth
        var h = frame.paintedHeight
        if (!(w > 0) || !(h > 0)) {
            return Qt.rect(0, 0, 0, 0)
        }
        return Qt.rect((frameArea.width - w) / 2, (frameArea.height - h) / 2, w, h)
    }

    function pointToPx(point, rect) {
        return Qt.point(rect.x + point.x * rect.width, rect.y + point.y * rect.height)
    }

    /** Рисует зоны и рамки детекций поверх кадра. */
    function paint(ctx) {
        var rect = analytics.frameRect()
        var w = canvas.width
        var h = canvas.height
        ctx.clearRect(0, 0, w, h)
        if (rect.width <= 0 || rect.height <= 0) {
            return
        }

        var s = analytics.settings

        // Зона детекции: «искать только здесь».
        drawPolygon(ctx, s.zone, rect, "rgba(52, 199, 89, 0.14)", "#34c759")

        // Чёрные зоны: «здесь не искать». Красным и плотнее — их и надо
        // видеть сразу, они отменяют срабатывания.
        var ignores = s.ignore_zones ? s.ignore_zones : []
        for (var i = 0; i < ignores.length; ++i) {
            var active = analytics.zoneTarget === "ignore" && i === analytics.ignoreIndex
            drawPolygon(ctx, ignores[i], rect,
                        active ? "rgba(255, 69, 58, 0.28)" : "rgba(255, 69, 58, 0.12)",
                        active ? "#ff453a" : "rgba(255, 69, 58, 0.7)")
        }

        // Зона номеров.
        drawPolygon(ctx, s.plate_zone, rect, "rgba(255, 159, 10, 0.10)", "rgba(255, 159, 10, 0.8)")

        // Линия пересечения: две точки и направление.
        if (s.line && s.line.length > 0) {
            var p0 = analytics.pointToPx(s.line[0], rect)
            ctx.strokeStyle = "#0a84ff"
            ctx.lineWidth = 2
            ctx.beginPath()
            ctx.moveTo(p0.x, p0.y)
            if (s.line.length > 1) {
                var p1 = analytics.pointToPx(s.line[1], rect)
                ctx.lineTo(p1.x, p1.y)
            }
            ctx.stroke()
            drawHandles(ctx, s.line, rect, "#0a84ff")
        }

        // Точки того контура, который правим сейчас: по ним видно, куда
        // попал щелчок.
        var editing = analytics.targetPoints()
        drawHandles(ctx, editing, rect, "#ffffff")

        // Живые рамки детекций — проверка настройки на месте.
        if (analytics.showTracks) {
            var boxes = tracks.boxes
            for (var b = 0; b < boxes.length; ++b) {
                var box = boxes[b]
                var bx = rect.x + box.x * rect.width
                var by = rect.y + box.y * rect.height
                ctx.strokeStyle = box.cls === "person" ? "#34c759" : "#0a84ff"
                ctx.lineWidth = 2
                ctx.strokeRect(bx, by, box.w * rect.width, box.h * rect.height)
                if (box.text.length > 0) {
                    ctx.fillStyle = "#ffffff"
                    ctx.font = "12px sans-serif"
                    ctx.fillText(box.text, bx + 2, Math.max(by - 4, 12))
                }
            }
        }
    }

    function drawPolygon(ctx, points, rect, fill, stroke) {
        if (!points || points.length === 0) {
            return
        }
        ctx.beginPath()
        var first = analytics.pointToPx(points[0], rect)
        ctx.moveTo(first.x, first.y)
        for (var i = 1; i < points.length; ++i) {
            var p = analytics.pointToPx(points[i], rect)
            ctx.lineTo(p.x, p.y)
        }
        if (points.length >= 3) {
            ctx.closePath()
            ctx.fillStyle = fill
            ctx.fill()
        }
        ctx.strokeStyle = stroke
        ctx.lineWidth = 2
        ctx.stroke()
        drawHandles(ctx, points, rect, stroke)
    }

    function drawHandles(ctx, points, rect, color) {
        if (!points || points.length === 0) {
            return
        }
        ctx.fillStyle = color
        for (var i = 0; i < points.length; ++i) {
            var p = analytics.pointToPx(points[i], rect)
            ctx.beginPath()
            ctx.arc(p.x, p.y, 4, 0, Math.PI * 2)
            ctx.fill()
        }
    }

    // Поток живых рамок этой камеры: проверка, что детектор видит объекты
    // в нарисованных зонах.
    TrackStream {
        id: tracks
    }

    readonly property string tracksUrl: {
        var logged = Api.authenticated
        return (analytics.showTracks && logged && analytics.cameraId.length > 0)
                ? Api.tracksStreamUrl(analytics.cameraId) : ""
    }

    onTracksUrlChanged: {
        if (analytics.tracksUrl.length > 0) {
            tracks.start(analytics.tracksUrl)
        } else {
            tracks.stop()
        }
    }

    Connections {
        target: tracks
        function onBoxesChanged() {
            canvas.requestPaint()
        }
    }

    Timer {
        id: noticeTimer
        interval: 4000
        onTriggered: analytics.notice = ""
    }

    Connections {
        target: Api
        function onDetectionChanged() {
            if (Api.detectionError.length > 0) {
                analytics.notice = Api.detectionError
                noticeTimer.restart()
                return
            }
            if (analytics.cameraId.length === 0) {
                return
            }
            analytics.settings = analytics.clone(Api.detectionSettings)
            analytics.revision++
            canvas.requestPaint()
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Верхняя строка: камера, кадр, сохранение.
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
                    text: analytics.cameraName
                    color: "#ffffff"
                    font.pixelSize: 15
                    Layout.fillWidth: true
                }

                CheckBox {
                    text: qsTr("Фигуры")
                    checked: analytics.showTracks
                    onCheckedChanged: analytics.showTracks = checked
                }

                Button {
                    text: qsTr("Обновить кадр")
                    onClicked: analytics.frameNonce++
                }

                Button {
                    text: qsTr("Обновить настройки")
                    onClicked: Api.loadDetection(analytics.cameraId)
                }

                Button {
                    text: Api.detectionBusy ? qsTr("Сохранение…") : qsTr("Сохранить")
                    enabled: !Api.detectionBusy && analytics.cameraId.length > 0
                    onClicked: {
                        Api.saveDetection(analytics.cameraId, analytics.settings)
                        analytics.notice = qsTr("Настройки отправлены на сервер")
                        noticeTimer.restart()
                    }
                }

                ToolButton {
                    text: "✕"
                    onClicked: analytics.dismiss()
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 0

            // Кадр с наложением.
            Item {
                id: frameArea
                Layout.fillWidth: true
                Layout.fillHeight: true

                Image {
                    id: frame
                    anchors.fill: parent
                    fillMode: Image.PreserveAspectFit
                    cache: false
                    asynchronous: true
                    source: analytics.cameraId.length > 0
                            ? Api.snapshotUrl(analytics.cameraId) + "&t=" + analytics.frameNonce
                            : ""
                }

                Canvas {
                    id: canvas
                    anchors.fill: parent
                    onPaint: analytics.paint(getContext("2d"))
                }

                MouseArea {
                    anchors.fill: parent
                    onClicked: function (mouse) {
                        var rect = analytics.frameRect()
                        if (rect.width <= 0 || rect.height <= 0) {
                            return
                        }
                        var nx = (mouse.x - rect.x) / rect.width
                        var ny = (mouse.y - rect.y) / rect.height
                        // Щелчок по полю вокруг кадра — мимо: точка за
                        // пределами изображения ни на что не влияет.
                        if (nx < 0 || nx > 1 || ny < 0 || ny > 1) {
                            return
                        }
                        analytics.addPoint(Math.round(nx * 1000) / 1000,
                                           Math.round(ny * 1000) / 1000)
                    }
                }

                Label {
                    anchors.centerIn: parent
                    visible: Api.detectionBusy && analytics.settings.enabled === undefined
                    text: qsTr("Загрузка настроек…")
                    color: "#8e8e93"
                }

                Label {
                    anchors.left: parent.left
                    anchors.bottom: parent.bottom
                    anchors.margins: 12
                    visible: analytics.notice.length > 0 || Api.detectionError.length > 0
                    text: Api.detectionError.length > 0 ? Api.detectionError : analytics.notice
                    color: Api.detectionError.length > 0 ? "#ff8a80" : "#ffffff"
                    padding: 8
                    background: Rectangle {
                        color: "#1c1c1e"
                        radius: 4
                    }
                }

                Label {
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.margins: 12
                    visible: analytics.cameraId.length > 0
                    text: qsTr("Щёлкните по кадру, чтобы поставить точку")
                    color: "#8e8e93"
                    padding: 6
                    background: Rectangle {
                        color: "#99000000"
                        radius: 4
                    }
                }
            }

            // Панель настроек.
            Rectangle {
                Layout.preferredWidth: 400
                Layout.fillHeight: true
                color: "#141416"

                Flickable {
                    anchors.fill: parent
                    anchors.margins: 10
                    contentWidth: parent.width - 20
                    contentHeight: panel.implicitHeight
                    clip: true

                    ColumnLayout {
                        id: panel
                        width: parent.width
                        spacing: 10

                        // Подсказка — первой строкой панели: окно открывают,
                        // чтобы что-то поправить, и с чего начать, видно
                        // сразу.
                        TipBlock {
                            Layout.fillWidth: true
                            text: qsTr("Щёлкните по кадру, чтобы поставить точку "
                                       + "выбранного контура: зона детекции — где искать "
                                       + "объекты, чёрные зоны — где не искать, линия "
                                       + "пересечения — ровно две точки, зона номеров — "
                                       + "где искать номера. Кнопка «Сохранить» "
                                       + "отправляет настройки целиком, поэтому их надо "
                                       + "сохранять после правки.")
                        }

                        Label {
                            text: qsTr("Детекция")
                            font.bold: true
                            color: "#ffffff"
                        }

                        CheckBox {
                            text: qsTr("Аналитика включена")
                            checked: analytics.settings.enabled === true
                            onClicked: analytics.setFlag("enabled", checked)
                        }

                        Label {
                            text: qsTr("Что искать")
                            color: "#8e8e93"
                            font.pixelSize: 12
                        }
                        Flow {
                            Layout.fillWidth: true
                            spacing: 8

                            Repeater {
                                model: analytics.detectTypes
                                delegate: CheckBox {
                                    text: modelData.title
                                    checked: analytics.hasInList("detect_types", modelData.key)
                                    onClicked: analytics.toggleInList("detect_types", modelData.key)
                                }
                            }
                        }

                        Label {
                            text: qsTr("Классы объектов")
                            color: "#8e8e93"
                            font.pixelSize: 12
                        }
                        Flow {
                            Layout.fillWidth: true
                            spacing: 8

                            Repeater {
                                model: analytics.objectClasses
                                delegate: CheckBox {
                                    text: analytics.classNames[modelData] || modelData
                                    checked: analytics.hasInList("object_classes", modelData)
                                    onClicked: analytics.toggleInList("object_classes", modelData)
                                }
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 8

                            Label {
                                text: qsTr("Порог уверенности")
                                color: "#8e8e93"
                                font.pixelSize: 12
                            }
                            Label {
                                text: analytics.settings.min_confidence !== undefined
                                      ? analytics.settings.min_confidence.toFixed(2) : "—"
                                color: "#ffffff"
                                font.pixelSize: 12
                            }
                            Item { Layout.fillWidth: true }
                        }
                        Slider {
                            Layout.fillWidth: true
                            from: 0.1
                            to: 0.9
                            stepSize: 0.05
                            value: analytics.settings.min_confidence !== undefined
                                   ? analytics.settings.min_confidence : 0.35
                            onMoved: analytics.setNumber("min_confidence", value)
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 8

                            Label {
                                text: qsTr("Кадр для анализа")
                                color: "#8e8e93"
                                font.pixelSize: 12
                                Layout.fillWidth: true
                            }
                            ComboBox {
                                Layout.preferredWidth: 150
                                model: ["auto", "sub", "main"]
                                currentIndex: {
                                    var value = analytics.settings.detect_source
                                    var index = model.indexOf(value)
                                    return index >= 0 ? index : 0
                                }
                                onActivated: function (index) {
                                    analytics.setText("detect_source", model[index])
                                }
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 8

                            Label {
                                text: qsTr("Запись")
                                color: "#8e8e93"
                                font.pixelSize: 12
                                Layout.fillWidth: true
                            }
                            ComboBox {
                                Layout.preferredWidth: 150
                                model: ["off", "event", "always"]
                                currentIndex: {
                                    var index = model.indexOf(analytics.settings.record_mode)
                                    return index >= 0 ? index : 2
                                }
                                onActivated: function (index) {
                                    analytics.setText("record_mode", model[index])
                                }
                            }
                        }

                        CheckBox {
                            text: qsTr("Сохранять снимки событий")
                            checked: analytics.settings.save_snapshots === true
                            onClicked: analytics.setFlag("save_snapshots", checked)
                        }

                        // --- Зоны ---
                        Label {
                            text: qsTr("Зоны на кадре")
                            font.bold: true
                            color: "#ffffff"
                            Layout.topMargin: 6
                        }

                        ComboBox {
                            Layout.fillWidth: true
                            model: [
                                { key: "zone", title: qsTr("Зона детекции (где искать)") },
                                { key: "ignore", title: qsTr("Чёрные зоны (где не искать)") },
                                { key: "line", title: qsTr("Линия пересечения") },
                                { key: "plate", title: qsTr("Зона номеров") }
                            ]
                            textRole: "title"
                            currentIndex: {
                                for (var i = 0; i < model.length; ++i) {
                                    if (model[i].key === analytics.zoneTarget) {
                                        return i
                                    }
                                }
                                return 0
                            }
                            onActivated: function (index) {
                                analytics.zoneTarget = model[index].key
                                canvas.requestPaint()
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 8
                            visible: analytics.zoneTarget === "ignore"

                            ComboBox {
                                Layout.fillWidth: true
                                model: Math.max(1, (analytics.settings.ignore_zones
                                                    ? analytics.settings.ignore_zones.length : 0))
                                currentIndex: analytics.ignoreIndex
                                displayText: qsTr("Чёрная зона %1").arg(currentIndex + 1)
                                onActivated: function (index) {
                                    analytics.ignoreIndex = index
                                    canvas.requestPaint()
                                }
                            }
                            Button {
                                text: qsTr("Ещё одна")
                                onClicked: analytics.addIgnoreZone()
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 8

                            Label {
                                Layout.fillWidth: true
                                color: "#8e8e93"
                                font.pixelSize: 11
                                text: qsTr("Точек: %1").arg(analytics.targetPoints().length)
                            }
                            Button {
                                text: qsTr("Убрать точку")
                                enabled: analytics.targetPoints().length > 0
                                onClicked: analytics.removeLastPoint()
                            }
                            Button {
                                text: qsTr("Очистить")
                                enabled: analytics.targetPoints().length > 0
                                onClicked: analytics.clearTarget()
                            }
                        }

                        Label {
                            Layout.fillWidth: true
                            wrapMode: Text.WordWrap
                            color: "#6e6e73"
                            font.pixelSize: 11
                            text: qsTr("Зона детекции — искать только внутри неё. Чёрные зоны — не искать "
                                       + "внутри них. Линия — две точки, по пересечению считается поток. "
                                       + "Зона номеров ограничивает поиск номеров.")
                        }

                        // --- PTZ: слежение и возврат домой ---
                        Rectangle {
                            Layout.fillWidth: true
                            Layout.topMargin: 10
                            implicitHeight: ptzPanel.implicitHeight + 20
                            color: "#18181b"
                            radius: 6
                            visible: Api.cameraPtz(analytics.cameraId)

                            ColumnLayout {
                                id: ptzPanel
                                anchors.fill: parent
                                anchors.margins: 10
                                spacing: 8

                                Label {
                                    text: qsTr("Поворотная камера")
                                    font.bold: true
                                    color: "#ffffff"
                                }

                                CheckBox {
                                    text: qsTr("Следить за целью (%1)").arg(
                                              Api.ptzTrackSettings.mode
                                              ? Api.ptzTrackSettings.mode : "—")
                                    checked: Api.ptzTrackSettings.enabled === true
                                    onClicked: {
                                        var updated = analytics.clone(Api.ptzTrackSettings)
                                        updated.enabled = checked
                                        Api.savePtzTrack(analytics.cameraId, updated)
                                    }
                                }

                                CheckBox {
                                    text: qsTr("Возвращать камеру домой после простоя")
                                    checked: Api.ptzAutoSettings.enabled === true
                                    onClicked: {
                                        var updated = analytics.clone(Api.ptzAutoSettings)
                                        updated.enabled = checked
                                        Api.savePtzAuto(analytics.cameraId, updated)
                                    }
                                }

                                Label {
                                    Layout.fillWidth: true
                                    wrapMode: Text.WordWrap
                                    color: "#8e8e93"
                                    font.pixelSize: 11
                                    text: qsTr("Домашнее положение и задержка возврата настраиваются "
                                               + "в веб-интерфейсе: там же видно, куда смотрит камера.")
                                }

                                Label {
                                    Layout.fillWidth: true
                                    wrapMode: Text.WordWrap
                                    visible: Api.ptzSettingsError.length > 0
                                    color: "#ff8a80"
                                    font.pixelSize: 11
                                    text: Api.ptzSettingsError
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
