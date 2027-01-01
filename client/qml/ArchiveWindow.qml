import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Просмотр архива: календарь, шкала суток и плеер.
//
// Отдельное окно, а не вкладка стены: разбор записи — работа не быстрая,
// и держать её поверх стены удобнее, чем ломать раскладку. Стена при этом
// продолжает показывать живое видео.
//
// Записи на сервере лежат короткими файлами (пять минут), поэтому окно
// само переходит от файла к файлу: оператор видит непрерывное время,
// а не обрывы на каждом стыке.
Window {
    id: archive

    property string cameraId: ""
    property string cameraName: ""
    /** Выбранные сутки, «ГГГГ-ММ-ДД» в поясе камеры. */
    property string dateText: ""
    /** Показанный месяц календаря. */
    property int viewYear: 2026
    property int viewMonth: 1
    /** Ячейки месяца для календаря: { date, day, count, events }. */
    property var monthCells: []
    /** Номер открытой записи в Api.archiveItems; -1 — ещё ничего не открыто. */
    property int currentIndex: -1
    /** Скорость воспроизведения. */
    property real speed: 1.0
    /** Куда перейти внутри открываемой записи (мс), -1 — не переходить. */
    property real pendingSeekMs: -1

    readonly property var monthNames: [
        qsTr("Январь"), qsTr("Февраль"), qsTr("Март"), qsTr("Апрель"),
        qsTr("Май"), qsTr("Июнь"), qsTr("Июль"), qsTr("Август"),
        qsTr("Сентябрь"), qsTr("Октябрь"), qsTr("Ноябрь"), qsTr("Декабрь")
    ]
    readonly property var speedSteps: [0.5, 1.0, 2.0, 4.0]

    /** Открытая запись. Пусто, пока ничего не выбрано. */
    readonly property var item: (archive.currentIndex >= 0
                                 && archive.currentIndex < Api.archiveItems.length)
                                ? Api.archiveItems[archive.currentIndex] : null

    /**
     * Где сейчас воспроизведение, в долях суток.
     *
     * Плеер знает только позицию внутри файла, а шкала — доли суток.
     * Связывает их время начала записи: оно пришло от сервера вместе
     * с полосой этой же записи.
     */
    readonly property real cursorRatio: {
        if (!archive.item || Api.archiveDayEndMs <= Api.archiveDayStartMs) {
            return 0
        }
        var absMs = archive.item.startMs + player.positionMs
        var ratio = (absMs - Api.archiveDayStartMs)
                / (Api.archiveDayEndMs - Api.archiveDayStartMs)
        return Math.max(0, Math.min(1, ratio))
    }

    title: cameraName.length > 0
           ? qsTr("Архив — %1").arg(cameraName)
           : qsTr("Архив")
    // Видимостью управляем только через visibility: одновременное обращение
    // к visible и visibility Qt считает конфликтом свойств.
    visibility: Window.Hidden

    function pad2(value) {
        return value < 10 ? "0" + value : "" + value
    }

    /** Сегодняшние сутки в поясе сервера: по ним открывается архив. */
    function todayText() {
        var d = new Date(Date.now() + Live.serverOffsetMs + Live.serverTzOffsetSec * 1000)
        return d.getUTCFullYear() + "-" + archive.pad2(d.getUTCMonth() + 1)
                + "-" + archive.pad2(d.getUTCDate())
    }

    /** Время суток камеры для миллисекунд эпохи: «ЧЧ:ММ:СС». */
    function clockText(absMs) {
        var d = new Date(absMs + Live.serverTzOffsetSec * 1000)
        return archive.pad2(d.getUTCHours()) + ":" + archive.pad2(d.getUTCMinutes())
                + ":" + archive.pad2(d.getUTCSeconds())
    }

    /** Открывает архив камеры. */
    function open(id, name) {
        cameraId = id
        cameraName = name && name.length > 0 ? name : Api.cameraName(id)
        speed = 1.0
        currentIndex = -1

        dateText = archive.todayText()
        var parts = dateText.split("-")
        archive.loadMonth(parseInt(parts[0], 10), parseInt(parts[1], 10))
        Api.loadArchiveDay(cameraId, dateText)
        archive.syncCameraCombo()
        visibility = Window.FullScreen
    }

    function dismiss() {
        // Конвейер останавливаем до скрытия окна: иначе декодер остаётся
        // занятым, хотя записи уже никто не смотрит.
        player.stop()
        video.clearFrame()
        visibility = Window.Hidden
        cameraId = ""
        cameraName = ""
        currentIndex = -1
    }

    onClosing: {
        player.stop()
        video.clearFrame()
    }

    function syncCameraCombo() {
        for (var i = 0; i < Api.cameras.length; ++i) {
            if (Api.cameras[i].id === archive.cameraId) {
                cameraCombo.currentIndex = i
                return
            }
        }
    }

    /** Пересобирает сетку месяца по данным календаря. */
    function rebuildMonth() {
        var available = {}
        for (var i = 0; i < Api.archiveDays.length; ++i) {
            available[Api.archiveDays[i].date] = Api.archiveDays[i]
        }

        var first = new Date(Date.UTC(archive.viewYear, archive.viewMonth - 1, 1))
        var inMonth = new Date(Date.UTC(archive.viewYear, archive.viewMonth, 0)).getUTCDate()
        // Неделя начинается с понедельника: так её читают в России,
        // а getUTCDay() считает от воскресенья.
        var offset = (first.getUTCDay() + 6) % 7

        var cells = []
        for (var b = 0; b < offset; ++b) {
            cells.push({ date: "", day: 0, count: 0, events: 0 })
        }
        for (var d = 1; d <= inMonth; ++d) {
            var date = archive.viewYear + "-" + archive.pad2(archive.viewMonth)
                    + "-" + archive.pad2(d)
            var rec = available[date]
            cells.push({
                date: date,
                day: d,
                count: rec ? rec.count : 0,
                events: rec ? rec.events : 0
            })
        }
        monthCells = cells
    }

    /** Перечитывает месяц календаря. */
    function loadMonth(year, month) {
        viewYear = year
        viewMonth = month
        // Сетку пересобираем сразу: ответ сервера придёт не мгновенно,
        // а календарь не должен показывать прошлый месяц.
        archive.rebuildMonth()
        Api.loadArchiveMonth(cameraId, viewYear, viewMonth)
    }

    function shiftMonth(delta) {
        var m = archive.viewMonth + delta
        var y = archive.viewYear
        if (m < 1) {
            m = 12
            y -= 1
        } else if (m > 12) {
            m = 1
            y += 1
        }
        archive.loadMonth(y, m)
    }

    /** Переходит на другие сутки. */
    function setDay(text) {
        if (text.length === 0 || text === archive.dateText) {
            return
        }
        archive.dateText = text
        archive.currentIndex = -1
        Api.loadArchiveDay(archive.cameraId, text)
    }

    function shiftDay(delta) {
        var parts = archive.dateText.split("-")
        if (parts.length !== 3) {
            return
        }
        var d = new Date(Date.UTC(parseInt(parts[0], 10), parseInt(parts[1], 10) - 1,
                                  parseInt(parts[2], 10)))
        d.setUTCDate(d.getUTCDate() + delta)
        archive.setDay(d.getUTCFullYear() + "-" + archive.pad2(d.getUTCMonth() + 1)
                       + "-" + archive.pad2(d.getUTCDate()))
    }

    /**
     * Открывает запись по номеру.
     *
     * seekMs — куда встать внутри записи; отрицательное значение значит
     * «с начала». Переход откладывается: конвейер ещё собирается, и
     * переход в этот момент пропал бы.
     */
    function playItem(index, seekMs) {
        if (index < 0 || index >= Api.archiveItems.length) {
            return
        }
        var record = Api.archiveItems[index]
        var url = Api.archiveFileUrl(record.path)
        if (url.length === 0) {
            return
        }
        archive.currentIndex = index
        archive.pendingSeekMs = seekMs > 0 ? seekMs : -1
        player.open(url)
        if (archive.speed !== 1.0) {
            player.setRate(archive.speed)
        }
        if (archive.pendingSeekMs > 0) {
            pendingTimer.restart()
        }
    }

    function nextItem() {
        if (archive.currentIndex + 1 < Api.archiveItems.length) {
            archive.playItem(archive.currentIndex + 1, -1)
        }
    }

    function prevItem() {
        if (archive.currentIndex > 0) {
            archive.playItem(archive.currentIndex - 1, -1)
        }
    }

    /**
     * Переход по шкале.
     *
     * Если оператор попал в промежуток без записи, открывается ближайшая
     * следующая: пустой экран вместо видео ничего не объясняет. Если после
     * последней записи — открывается последняя.
     */
    function seekToRatio(ratio) {
        if (Api.archiveDayEndMs <= Api.archiveDayStartMs) {
            return
        }
        var items = Api.archiveItems
        if (items.length === 0) {
            return
        }
        var absMs = Api.archiveDayStartMs
                + ratio * (Api.archiveDayEndMs - Api.archiveDayStartMs)
        var found = -1
        for (var i = 0; i < items.length; ++i) {
            if (absMs >= items[i].startMs && absMs < items[i].endMs) {
                found = i
                break
            }
            if (items[i].startMs > absMs) {
                found = i
                absMs = items[i].startMs
                break
            }
        }
        if (found < 0) {
            found = items.length - 1
            absMs = items[found].startMs
        }

        var offset = absMs - items[found].startMs
        if (found === archive.currentIndex) {
            player.seek(offset)
        } else {
            archive.playItem(found, offset)
        }
    }

    /** Шаг по времени внутри записи. */
    function stepSeconds(seconds) {
        if (!archive.item) {
            return
        }
        var target = player.positionMs + seconds * 1000
        if (target < 0) {
            if (archive.currentIndex > 0) {
                archive.playItem(archive.currentIndex - 1, -1)
            } else {
                player.seek(0)
            }
            return
        }
        if (player.durationMs > 0 && target > player.durationMs) {
            archive.nextItem()
            return
        }
        player.seek(target)
    }

    function togglePlay() {
        if (player.playing) {
            player.pause()
        } else {
            player.play()
        }
    }

    /** Следующая скорость по кругу: 0.5 → 1 → 2 → 4. */
    function cycleSpeed() {
        var next = archive.speedSteps[0]
        for (var i = 0; i < archive.speedSteps.length; ++i) {
            if (archive.speedSteps[i] > archive.speed + 0.001) {
                next = archive.speedSteps[i]
                break
            }
        }
        archive.speed = next
        player.setRate(next)
    }

    ArchivePlayer {
        id: player
    }

    // Отложенный переход внутри только что открытой записи.
    Timer {
        id: pendingTimer
        interval: 400
        onTriggered: {
            if (archive.pendingSeekMs > 0) {
                player.seek(archive.pendingSeekMs)
                archive.pendingSeekMs = -1
            }
        }
    }

    // Календарь перерисовываем, когда пришли дни месяца.
    Connections {
        target: Api
        function onArchiveDaysChanged() {
            archive.rebuildMonth()
        }
        function onArchiveDayChanged() {
            archive.currentIndex = -1
            if (Api.archiveItems.length === 0) {
                player.stop()
                video.clearFrame()
                return
            }
            // За сегодняшние сутки показываем последнюю запись: оператор
            // чаще всего ищет свежее. За другие дни — с начала суток.
            var index = archive.dateText === archive.todayText()
                    ? Api.archiveItems.length - 1 : 0
            archive.playItem(index, -1)
        }
    }

    Connections {
        target: player
        function onFrameReady(image) {
            video.setFrame(image)
        }
        function onFinished() {
            archive.nextItem()
        }
        function onStatusChanged() {
            if (player.status.length > 0) {
                console.warn("архив:", player.status)
            }
        }
    }

    // Горячие клавиши: разбор записи — работа с временем, и мышь для
    // покадрового просмотра не годится.
    Shortcut { sequence: "Space"; onActivated: archive.togglePlay() }
    Shortcut { sequence: "Left"; onActivated: archive.stepSeconds(-1) }
    Shortcut { sequence: "Right"; onActivated: archive.stepSeconds(1) }
    Shortcut { sequence: "Shift+Left"; onActivated: archive.stepSeconds(-10) }
    Shortcut { sequence: "Shift+Right"; onActivated: archive.stepSeconds(10) }
    Shortcut { sequence: "Up"; onActivated: archive.prevItem() }
    Shortcut { sequence: "Down"; onActivated: archive.nextItem() }
    Shortcut { sequence: "Escape"; onActivated: archive.dismiss() }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Верхняя строка: камера, сутки, закрытие.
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
                    text: qsTr("Камера")
                    color: "#8e8e93"
                }

                ComboBox {
                    id: cameraCombo
                    Layout.preferredWidth: 260
                    model: Api.cameras
                    textRole: "name"
                    onActivated: function (index) {
                        if (index >= 0 && index < Api.cameras.length) {
                            archive.open(Api.cameras[index].id, Api.cameras[index].name)
                        }
                    }
                }

                ToolButton {
                    text: "◀"
                    onClicked: archive.shiftDay(-1)
                }
                Label {
                    text: archive.dateText
                    color: "#ffffff"
                    font.pixelSize: 15
                }
                ToolButton {
                    text: "▶"
                    onClicked: archive.shiftDay(1)
                }
                Button {
                    text: qsTr("Сегодня")
                    onClicked: {
                        var today = archive.todayText()
                        archive.loadMonth(parseInt(today.split("-")[0], 10),
                                          parseInt(today.split("-")[1], 10))
                        if (today === archive.dateText) {
                            // Сутки те же — перечитываем их сами.
                            Api.loadArchiveDay(archive.cameraId, today)
                        } else {
                            archive.setDay(today)
                        }
                    }
                }

                Item { Layout.fillWidth: true }

                ToolButton {
                    text: "✕"
                    onClicked: archive.dismiss()
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 0

            // Календарь месяца.
            Rectangle {
                Layout.preferredWidth: 280
                Layout.fillHeight: true
                color: "#141416"

                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: 10
                    spacing: 8

                    RowLayout {
                        Layout.fillWidth: true
                        ToolButton {
                            text: "‹"
                            onClicked: archive.shiftMonth(-1)
                        }
                        Label {
                            Layout.fillWidth: true
                            horizontalAlignment: Text.AlignHCenter
                            text: archive.monthNames[archive.viewMonth - 1] + " "
                                  + archive.viewYear
                            color: "#ffffff"
                        }
                        ToolButton {
                            text: "›"
                            onClicked: archive.shiftMonth(1)
                        }
                    }

                    // Дни недели.
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Repeater {
                            model: [qsTr("Пн"), qsTr("Вт"), qsTr("Ср"), qsTr("Чт"),
                                qsTr("Пт"), qsTr("Сб"), qsTr("Вс")]
                            delegate: Label {
                                Layout.fillWidth: true
                                horizontalAlignment: Text.AlignHCenter
                                text: modelData
                                color: "#6e6e73"
                                font.pixelSize: 11
                            }
                        }
                    }

                    Grid {
                        Layout.fillWidth: true
                        columns: 7
                        rowSpacing: 4
                        columnSpacing: 4

                        Repeater {
                            model: archive.monthCells
                            delegate: Rectangle {
                                readonly property bool active: modelData.date.length > 0
                                readonly property bool hasRecords: modelData.count > 0
                                readonly property bool selected: modelData.date === archive.dateText

                                width: 32
                                height: 28
                                radius: 4
                                color: selected ? "#0a84ff"
                                                : (hasRecords ? "#22332a" : "transparent")
                                border.width: active && !selected ? 1 : 0
                                border.color: hasRecords ? "#2f7d55" : "#222226"

                                Label {
                                    anchors.centerIn: parent
                                    text: modelData.day > 0 ? modelData.day : ""
                                    color: !active ? "#3a3a3f"
                                            : (selected ? "#ffffff"
                                               : (hasRecords ? "#d1d1d6" : "#6e6e73"))
                                    font.pixelSize: 12
                                }

                                MouseArea {
                                    anchors.fill: parent
                                    enabled: parent.active
                                    onClicked: archive.setDay(modelData.date)
                                }
                            }
                        }
                    }

                    Item { Layout.fillHeight: true }

                    Label {
                        Layout.fillWidth: true
                        wrapMode: Text.WordWrap
                        color: "#8e8e93"
                        font.pixelSize: 11
                        text: Api.archiveBusy
                              ? qsTr("Загрузка…")
                              : qsTr("Записей: %1\nСобытий: %2")
                                    .arg(Api.archiveItems.length)
                                    .arg(Api.archiveMarks.length)
                    }
                }
            }

            // Видео, шкала, управление.
            ColumnLayout {
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: 0

                Item {
                    Layout.fillWidth: true
                    Layout.fillHeight: true

                    VideoItem {
                        id: video
                        anchors.fill: parent
                        visible: player.active
                    }

                    Label {
                        anchors.centerIn: parent
                        width: parent.width * 0.8
                        horizontalAlignment: Text.AlignHCenter
                        wrapMode: Text.WordWrap
                        color: "#8e8e93"
                        font.pixelSize: 15
                        visible: text.length > 0
                        text: {
                            if (Api.archiveError.length > 0) {
                                return Api.archiveError
                            }
                            if (Api.archiveBusy) {
                                return qsTr("Загрузка…")
                            }
                            if (player.status.length > 0) {
                                return player.status
                            }
                            if (Api.archiveItems.length === 0) {
                                return qsTr("За эти сутки записей нет")
                            }
                            if (!player.active) {
                                return qsTr("Выберите время на шкале")
                            }
                            return ""
                        }
                    }
                }

                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 96
                    color: "#141416"

                    ArchiveTimeline {
                        id: timeline
                        anchors.fill: parent
                        items: Api.archiveItems
                        marks: Api.archiveMarks
                        dayStartMs: Api.archiveDayStartMs
                        dayEndMs: Api.archiveDayEndMs
                        tzOffsetSec: Api.archiveTzOffsetSec
                        cursorRatio: archive.cursorRatio
                        selectedIndex: archive.currentIndex
                        onSeekRequested: function (ratio) {
                            archive.seekToRatio(ratio)
                        }
                    }
                }

                // Управление воспроизведением.
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 56
                    color: "#18181b"

                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: 12
                        anchors.rightMargin: 12
                        spacing: 8

                        ToolButton {
                            text: "⏮"
                            enabled: archive.currentIndex > 0
                            onClicked: archive.prevItem()
                        }
                        ToolButton {
                            text: player.playing ? "⏸" : "▶"
                            enabled: player.active
                            onClicked: archive.togglePlay()
                        }
                        ToolButton {
                            text: "⏭"
                            enabled: archive.currentIndex + 1 < Api.archiveItems.length
                            onClicked: archive.nextItem()
                        }
                        ToolButton {
                            text: "-10"
                            enabled: player.active
                            onClicked: archive.stepSeconds(-10)
                        }
                        ToolButton {
                            text: "-1"
                            enabled: player.active
                            onClicked: archive.stepSeconds(-1)
                        }
                        ToolButton {
                            text: "+1"
                            enabled: player.active
                            onClicked: archive.stepSeconds(1)
                        }
                        ToolButton {
                            text: "+10"
                            enabled: player.active
                            onClicked: archive.stepSeconds(10)
                        }

                        Button {
                            text: archive.speed + "×"
                            enabled: player.active
                            onClicked: archive.cycleSpeed()
                        }

                        Label {
                            color: "#ffffff"
                            font.pixelSize: 15
                            text: archive.item
                                  ? archive.clockText(archive.item.startMs + player.positionMs)
                                  : "--:--:--"
                        }
                        Label {
                            color: "#8e8e93"
                            text: archive.item
                                  ? qsTr("запись %1 с").arg(
                                        Math.round(player.positionMs / 1000))
                                  : ""
                        }

                        Item { Layout.fillWidth: true }

                        ToolButton {
                            text: "−"
                            onClicked: timeline.zoomAt(archive.cursorRatio, 0.8)
                        }
                        ToolButton {
                            text: "+"
                            onClicked: timeline.zoomAt(archive.cursorRatio, 1.25)
                        }
                        Button {
                            text: qsTr("Сутки")
                            onClicked: timeline.resetZoom()
                        }
                    }
                }
            }
        }
    }
}
