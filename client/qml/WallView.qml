import QtQuick
import QtQuick.Controls.Basic
import QtQuick.Layouts
import Nvr 1.0

// Стена камер: слева список, справа сетка.
//
// Назначение камеры делается в два касания: сначала ячейка, потом камера
// в списке. Так не нужны перетаскивания, которые на дежурном компьютере
// с мышью и без точного прицела раздражают.
Item {
    id: wall

    Component.onCompleted: console.log("стена создана, ячеек:", columns * rows)

    /**
     * Экран, который показывает это окно.
     *
     * Окно создаётся по одному на экран (см. WallWindow), и все настройки
     * берутся у него: два окна не должны делить одну раскладку.
     */
    property var screen: null

    /**
     * Главный экран рабочего места.
     *
     * Тревоги по камерам, которых нет ни в одной раскладке, показывает
     * только он: иначе событие осталось бы незамеченным.
     */
    property bool primary: false

    // Раскладка и назначения живут в профиле (WallProfile), а он передаёт
    // их сюда экраном: стена должна восстанавливаться при следующем
    // запуске — дежурный собирает её под свою смену, и терять эту работу
    // нельзя.
    readonly property int columns: screen ? screen.columns : 4
    readonly property int rows: screen ? screen.rows : 4

    /** Вид содержимого стены: «grid» — сетка камер, «plan» — план этажа. */
    readonly property string content: screen ? screen.content : "grid"

    property int selectedCell: -1

    /** Текущая тревога: событие из потока и камера, в которой она видна. */
    property var alarmEvent: null
    property string alarmCameraId: ""

    /**
     * Последние тревоги, от новых к старым.
     *
     * Карточка живёт четверть минуты: событие, случившееся в момент,
     * когда оператор смотрел в другую сторону, иначе пропало бы
     * бесследно. Лента хранит несколько последних — их видно и после
     * того, как карточка скрылась (см. AlarmList).
     */
    property var recentAlarms: []

    /** Сколько тревог помнит лента: больше — уже не «последние». */
    readonly property int recentAlarmsLimit: 5

    /** Ячейка, для которой открыто меню действий. */
    property int menuCellIndex: -1

    /** Камера этой ячейки; пустая строка — ячейка свободна. */
    function cellCamera(index) {
        return (wall.screen && wall.screen.assignments[index]) || ""
    }

    /**
     * Камера на весь экран.
     *
     * Именно основной поток, а не субпоток из сетки: раз картинка одна,
     * качество важнее числа одновременных потоков. Выбором потока
     * занимается окно просмотра.
     */
    function openCamera(cameraId) {
        if (!cameraId || cameraId.length === 0) {
            return
        }
        viewer.open(cameraId, Api.cameraName(cameraId))
    }

    // Тревогу снимаем по времени, а не только по нажатию: дежурный может
    // быть занят, а подсветка, висящая полчаса, перестаёт что-либо значить.
    Timer {
        id: alarmTimer
        interval: 25000
        onTriggered: wall.clearAlarm()
    }

    function clearAlarm() {
        wall.alarmEvent = null
        wall.alarmCameraId = ""
        alarmTimer.stop()
    }

    /** Показывает тревогу и подсвечивает ячейку, если камера есть на стене. */
    function showAlarm(event) {
        // Отметка в журнале: по ней на стенде видно, дошло ли событие
        // до клиента, и с какими полями.
        console.log("тревога:", event.type, event.camera_name || "", event.object_class || "")

        // Карточка показывается на том экране, где эта камера выведена:
        // при нескольких мониторах одно и то же событие на всех сразу
        // выглядело бы как несколько тревог.
        if (!wall.screenShowsCamera(event.camera_id) && !wall.primary) {
            // В журнал — чтобы на стенде было видно, что событие дошло,
            // но показывать его на этом экране не стали.
            console.log("тревога не показана: камера", event.camera_id,
                        "не на экране (монитор",
                        wall.screen ? wall.screen.monitorIndex : -1, ")")
            return
        }

        wall.alarmEvent = event
        wall.alarmCameraId = event.camera_id ? event.camera_id : ""
        alarmTimer.restart()
        wall.rememberAlarm(event)

        // Окно стены не в фокусе (оператор ушёл в другое окно) — карточку
        // на стене он не увидит. Показываем отдельное окно поверх
        // остальных; только с основного экрана, чтобы на несколько
        // мониторов не приходило по копии.
        var hostWindow = Window.window
        if (wall.primary && hostWindow && !hostWindow.active) {
            alarmPopup.open(event.camera_id || "",
                            event.camera_name || Api.cameraName(event.camera_id || ""),
                            wall.alarmText(event))
        }

        // Звук — последним: тревога уже показана, и даже если звуковой
        // карты нет, карточка на стене никуда не денется.
        Alarm.play()
    }

    /**
     * Текст уведомления по событию: время, камера и что заметили.
     *
     * Тот же смысл, что в карточке тревоги, но своими словами: короткое
     * окно не должно требовать разбирательства, что в нём написано.
     */
    function alarmText(event) {
        var parts = []
        var time = event.time ? Qt.formatTime(new Date(event.time), "hh:mm:ss")
                              : Qt.formatTime(new Date(), "hh:mm:ss")
        parts.push(time)
        if (event.object_class) {
            parts.push(event.object_class)
        }
        if (event.caption) {
            parts.push(event.caption)
        } else if (event.detail) {
            parts.push(event.detail)
        }
        return parts.join(" · ")
    }

    /**
     * Дописывает тревогу в ленту последних.
     *
     * Текст берём у карточки (см. AlarmCard.headline): строка одна и та же
     * в обоих местах, и поправить её нужно будет только там.
     */
    function rememberAlarm(event) {
        const timeText = event.time
              ? Qt.formatTime(new Date(event.time), "hh:mm:ss")
              : Qt.formatTime(new Date(), "hh:mm:ss")
        const record = {
            timeText: timeText,
            cameraId: event.camera_id ? event.camera_id : "",
            cameraName: event.camera_name ? event.camera_name : "",
            text: alarmCard.headline(event)
        }
        // Полная замена массива, а не push: при изменении содержимого
        // внутри var у QML не обновляются привязки и лента не перерисовалась бы.
        wall.recentAlarms = [record].concat(wall.recentAlarms).slice(0, wall.recentAlarmsLimit)
    }

    /** Есть ли камера в раскладке этого экрана. */
    function screenShowsCamera(cameraId) {
        if (!wall.screen || !cameraId || cameraId.length === 0) {
            return false
        }
        const keys = Object.keys(wall.screen.assignments)
        for (let i = 0; i < keys.length; ++i) {
            if (wall.screen.assignments[keys[i]] === cameraId) {
                return true
            }
        }
        return false
    }

    /**
     * Дописывает описание в уже показанную карточку тревоги.
     *
     * Модель считает описание несколько секунд после события, поэтому
     * оно приходит отдельным сообщением потока. Привязка по event_id:
     * описание чужого (уже снятого) события на экране не появится.
     */
    function applyCaption(event) {
        if (!wall.alarmEvent || !wall.alarmEvent.event_id
                || wall.alarmEvent.event_id !== event.event_id) {
            return
        }
        // Копия объекта, а не правка на месте: у QML не меняются привязки
        // при изменении поля внутри var, и карточка не перерисовалась бы.
        const updated = Object.assign({}, wall.alarmEvent)
        updated.caption = event.caption
        wall.alarmEvent = updated
    }

    // События приходят из потока (см. LiveEvents). Разбор полей — в QML,
    // потому что показ зависит от того, что сейчас на экране.
    Connections {
        target: Live
        function onEventReceived(event) {
            if (event.type === "detection" || event.type === "audio"
                    || event.type === "access" || event.type === "stream") {
                wall.showAlarm(event)
            } else if (event.type === "caption") {
                wall.applyCaption(event)
            }
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        ToolBar {
            Layout.fillWidth: true

            RowLayout {
                anchors.fill: parent
                spacing: 8

                Label {
                    text: qsTr("Оператор: %1").arg(Api.userName)
                    Layout.leftMargin: 8
                }

                // Состояние потока событий. Без него непонятно, почему
                // тревог нет: не происходит событий или потеряна связь.
                Rectangle {
                    id: liveIndicator
                    width: 10
                    height: 10
                    radius: 5
                    color: Live.connected ? "#4caf50" : "#e05252"
                    Layout.leftMargin: 8

                    MouseArea {
                        id: liveHover
                        anchors.fill: parent
                        hoverEnabled: true
                    }

                    ToolTip.visible: liveHover.containsMouse
                    ToolTip.text: Live.connected
                        ? qsTr("Тревоги принимаются")
                        : (Live.lastError.length > 0
                           ? qsTr("Тревоги: %1").arg(Live.lastError)
                           : qsTr("Связь с потоком событий потеряна"))
                }

                Label {
                    text: wall.selectedCell >= 0
                          ? qsTr("Выберите камеру для ячейки %1").arg(wall.selectedCell + 1)
                          : qsTr("Ячейка → камера в списке. Двойное нажатие — на весь экран, правая кнопка — действия")
                    color: "#666"
                    Layout.fillWidth: true
                }

                // Раскладка: 2×2 для слабых машин и для работы с крупными
                // картинками, 4×4 — шестнадцать камер разом.
                Repeater {
                    model: [[2, 2], [3, 3], [4, 4]]
                    delegate: Button {
                        text: modelData[0] + "×" + modelData[1]
                        checkable: true
                        checked: wall.screen !== null && wall.screen.columns === modelData[0]
                                 && wall.screen.rows === modelData[1]
                        onClicked: {
                            if (wall.screen) {
                                wall.screen.columns = modelData[0]
                                wall.screen.rows = modelData[1]
                            }
                        }
                    }
                }

                // Что показывает рабочее место: сетка потоков или схема
                // этажа. Кнопка «План» появляется только при праве на
                // планы — прятать недоступное правило проекта.
                Button {
                    text: qsTr("Сетка")
                    checkable: true
                    checked: wall.content !== "plan"
                    onClicked: {
                        if (wall.screen) {
                            wall.screen.content = "grid"
                        }
                    }
                }

                Button {
                    visible: Api.can("plans.view")
                    text: qsTr("План")
                    checkable: true
                    checked: wall.content === "plan"
                    onClicked: {
                        if (wall.screen) {
                            wall.screen.content = "plan"
                        }
                    }
                }

                ComboBox {
                    id: planCombo
                    visible: wall.content === "plan"
                    enabled: Api.plans.length > 0
                    Layout.preferredWidth: 220
                    model: Api.plans
                    textRole: "name"
                    displayText: Api.plans.length === 0
                                 ? qsTr("Планов нет") : currentText
                    onActivated: function (planIndex) {
                        if (wall.screen) {
                            wall.screen.planId = model[planIndex].id
                        }
                    }
                }

                Button {
                    text: qsTr("Обновить")
                    enabled: !Api.busy
                    onClicked: Api.refreshCameras()
                }

                // Звук тревоги и живые рамки детекций — то, что на дежурстве
                // чаще всего просят выключить или включить первым делом.
                Button {
                    text: qsTr("Звук")
                    checkable: true
                    checked: Alarm.enabled
                    onClicked: Alarm.enabled = checked
                }

                Button {
                    text: qsTr("Фигуры")
                    checkable: true
                    checked: Wall.showTracks
                    onClicked: Wall.showTracks = checked
                    ToolTip.visible: hovered
                    ToolTip.text: qsTr("Показывать рамки детекций в ячейках " +
                                       "(на каждую ячейку отдельный поток)")
                }

                // Справка — тут же, на панели: вопрос «а как?» возникает
                // посреди смены, и искать её в меню «Настройки» никто не
                // станет.
                Button {
                    text: qsTr("Справка")
                    onClicked: helpView.open()
                }

                Button {
                    text: qsTr("Выйти")
                    onClicked: Api.logout()
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 0

            Frame {
                Layout.preferredWidth: 260
                Layout.fillHeight: true
                padding: 0
                // В режиме плана список отнимал бы место у схемы этажа:
                // назначать камеры там не во что.
                visible: wall.content !== "plan"

                ListView {
                    id: cameraList
                    anchors.fill: parent
                    clip: true
                    model: Api.cameras

                    delegate: ItemDelegate {
                        width: ListView.view.width
                        // Подпись с именем сервера приходит готовая (см.
                        // ApiClient::rebuildCameras): при двух серверах две
                        // камеры «Вход» иначе не различить.
                        text: modelData.title && modelData.title.length > 0
                              ? modelData.title
                              : modelData.ip
                        onClicked: {
                            if (wall.screen) {
                                // Ключ камеры, а не голый идентификатор:
                                // у разных серверов номера камер совпадают.
                                wall.screen.assign(wall.selectedCell, modelData.key)
                            }
                        }
                    }

                    Label {
                        anchors.centerIn: parent
                        visible: cameraList.count === 0
                        text: Api.busy ? qsTr("Загрузка…") : qsTr("Камер нет")
                        color: "#888"
                    }
                }
            }

            Loader {
                id: contentLoader
                Layout.fillWidth: true
                Layout.fillHeight: true
                sourceComponent: wall.content === "plan" ? planComponent : gridComponent
            }
        }
    }

    // Сетка потоков. Компонент, а не разметка в дереве: стена должна
    // освобождать декодеры, когда показывается план, иначе двенадцать
    // камер продолжают тянуть поток, хотя их не видно.
    Component {
        id: gridComponent

        GridLayout {
            columns: wall.columns
            columnSpacing: 2
            rowSpacing: 2

            Repeater {
                id: cells
                model: wall.columns * wall.rows

                VideoCell {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    cellIndex: index
                    cameraId: wall.cellCamera(index)
                    selected: wall.selectedCell === index
                    showTracks: Wall.showTracks
                    // Тревога привязана к камере, а не к ячейке: раскладку
                    // могли поменять уже после события.
                    alarmed: wall.alarmCameraId.length > 0
                             && wall.alarmCameraId === cameraId
                    onCellClicked: wall.selectedCell = (wall.selectedCell === index ? -1 : index)
                    // Двойное нажатие разворачивает камеру основным потоком.
                    // Раньше оно очищало ячейку — от этой привычки пришлось
                    // отказаться: очистка рядом с просмотром приводила
                    // к тому, что раскладку теряли по неосторожности.
                    onCellDoubleClicked: wall.openCamera(wall.cellCamera(index))
                    onCellMenuRequested: {
                        wall.menuCellIndex = index
                        cellMenu.popup()
                    }
                }
            }
        }
    }

    Component {
        id: planComponent

        PlanView {
            // План берём у экрана: у каждого монитора может быть свой этаж.
            planId: wall.screen ? wall.screen.planId : ""
            onCameraActivated: function (cameraId, cameraName) {
                viewer.open(cameraId, cameraName)
            }
        }
    }

    // Окно просмотра одной камеры: создаётся один раз на стену и
    // переиспользуется — открывать новое окно на каждую камеру значило бы
    // тянуть несколько потоков сразу.
    FullscreenCamera {
        id: viewer
    }

    // Архив: отдельное окно поверх стены. Одно на стену по той же причине:
    // разбор записи — не то, ради чего стоит держать лишний декодер.
    ArchiveWindow {
        id: archiveView
    }

    // Настройка аналитики: отдельное окно, чтобы не ломать стену.
    AnalyticsWindow {
        id: analyticsView
    }

    // Сводка по камере: отдельное окно по той же причине, что и аналитика.
    ReportsWindow {
        id: reportsView
    }

    // Справка клиента: документ из поставки.
    HelpWindow {
        id: helpView
    }

    // Окно уведомления о тревоге поверх остальных окон (когда стена
    // не в фокусе).
    AlarmPopup {
        id: alarmPopup
        onOpenRequested: wall.openCamera(alarmPopup.cameraId)
    }

    // Действия с ячейкой по правой кнопке.
    //
    // Меню, а не мгновенная очистка: раскладку собирают под смену, и
    // случайно стереть ячейку при просмотре было бы досадно.
    Menu {
        id: cellMenu

        MenuItem {
            text: qsTr("Открыть на весь экран")
            enabled: wall.cellCamera(wall.menuCellIndex).length > 0
            onTriggered: wall.openCamera(wall.cellCamera(wall.menuCellIndex))
        }

        MenuItem {
            text: qsTr("Архив…")
            enabled: wall.cellCamera(wall.menuCellIndex).length > 0
            onTriggered: {
                var cameraId = wall.cellCamera(wall.menuCellIndex)
                archiveView.open(cameraId, Api.cameraName(cameraId))
            }
        }

        // Настройка аналитики — по праву: зоны и пороги меняет не каждый,
        // кто смотрит камеры.
        MenuItem {
            text: qsTr("Аналитика…")
            visible: Api.can("detection.manage")
            enabled: wall.cellCamera(wall.menuCellIndex).length > 0
            onTriggered: {
                var cameraId = wall.cellCamera(wall.menuCellIndex)
                analyticsView.open(cameraId, Api.cameraName(cameraId))
            }
        }

        // Сводка по камере — отдельным окном: её смотрят не во время
        // наблюдения, а когда надо понять, что показала камера за неделю.
        MenuItem {
            text: qsTr("Отчёты…")
            enabled: wall.cellCamera(wall.menuCellIndex).length > 0
            onTriggered: {
                var cameraId = wall.cellCamera(wall.menuCellIndex)
                reportsView.open(cameraId, Api.cameraName(cameraId))
            }
        }

        MenuItem {
            text: qsTr("Очистить ячейку")
            enabled: wall.cellCamera(wall.menuCellIndex).length > 0
            onTriggered: {
                if (wall.screen) {
                    wall.screen.clear(wall.menuCellIndex)
                }
            }
        }
    }

    // Карточка тревоги — последней в дереве: она должна быть поверх
    // содержимого, но не забирать фокус у стены.
    AlarmCard {
        id: alarmCard
        event: wall.alarmEvent
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.topMargin: 64
        anchors.rightMargin: 16
        onOpenCamera: function (cameraId, cameraName) {
            viewer.open(cameraId, cameraName)
        }
        onDismissed: wall.clearAlarm()
    }

    // Лента последних тревог — в противоположном углу от карточки:
    // они не должны перекрывать друг друга.
    AlarmList {
        id: alarmList
        items: wall.recentAlarms
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: 16
        onActivated: function (cameraId, cameraName) {
            if (cameraId && cameraId.length > 0) {
                viewer.open(cameraId, cameraName)
            }
        }
        onCleared: wall.recentAlarms = []
    }

    // При первом показе подставляем сохранённый план в список, а также
    // после обновления списка: сохранённый этаж мог быть удалён.
    Connections {
        target: Api
        function onPlansChanged() {
            for (var i = 0; i < Api.plans.length; ++i) {
                if (wall.screen && Api.plans[i].id === wall.screen.planId) {
                    planCombo.currentIndex = i
                    return
                }
            }
        }
    }
}
