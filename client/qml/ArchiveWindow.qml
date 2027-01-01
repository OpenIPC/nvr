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
    /**
     * Куда перейти после загрузки суток (мс), -1 — не переходить.
     *
     * Нужно поиску и списку событий: там момент задан временем, а шкалу
     * этого дня ещё надо получить с сервера.
     */
    property real pendingJumpMs: -1
    /** Короткое сообщение оператору (сохранённый снимок, ошибка). */
    property string notice: ""
    /** Открыт ввод текста: горячие клавиши окна на это время не работают. */
    readonly property bool typing: searchField.activeFocus || teleportField.activeFocus
                                    || bookmarkField.activeFocus || clipFromField.activeFocus
                                    || clipToField.activeFocus || clipNameField.activeFocus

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

    /**
     * Доля суток под курсором на шкале (-1 — курсор вне шкалы).
     *
     * По ней показывается превью кадра: оператор ведёт мышь и видит, что
     * было в этом месте, не запуская воспроизведение.
     */
    property real hoverRatio: -1
    /** Доля, на которой курсор остановился (после короткой паузы). */
    property real hoverSettled: -1

    function pad2(value) {
        return value < 10 ? "0" + value : "" + value
    }

    /** Сегодняшние сутки в поясе камеры: по ним открывается архив. */
    function todayText() {
        var d = new Date(Date.now() + Live.serverOffsetMs + archive.tzOffsetSec() * 1000)
        return d.getUTCFullYear() + "-" + archive.pad2(d.getUTCMonth() + 1)
                + "-" + archive.pad2(d.getUTCDate())
    }

    /** Время суток камеры для миллисекунд эпохи: «ЧЧ:ММ:СС». */
    function clockText(absMs) {
        var d = new Date(absMs + archive.tzOffsetSec() * 1000)
        return archive.pad2(d.getUTCHours()) + ":" + archive.pad2(d.getUTCMinutes())
                + ":" + archive.pad2(d.getUTCSeconds())
    }

    /** Пояс камеры для перевода времени в сутки шкалы. */
    function tzOffsetSec() {
        // Пояс приходит вместе со шкалой; до первой загрузки — пояс сервера.
        return Api.archiveDayEndMs > Api.archiveDayStartMs
                ? Api.archiveTzOffsetSec : Live.serverTzOffsetSec
    }

    /** Сутки, к которым относится момент времени: «ГГГГ-ММ-ДД». */
    function dateTextOf(absMs) {
        var d = new Date(absMs + archive.tzOffsetSec() * 1000)
        return d.getUTCFullYear() + "-" + archive.pad2(d.getUTCMonth() + 1)
                + "-" + archive.pad2(d.getUTCDate())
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
            if (Api.cameras[i].key === archive.cameraId) {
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
        // Сервер — по ключу камеры: запись лежит на её сервере.
        var url = Api.archiveFileUrl(archive.cameraId, record.path)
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
        archive.seekToAbs(Api.archiveDayStartMs
                          + ratio * (Api.archiveDayEndMs - Api.archiveDayStartMs))
    }

    /** Переход на момент времени внутри выбранных суток. */
    function seekToAbs(absMs) {
        var items = Api.archiveItems
        if (items.length === 0) {
            return
        }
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

    /**
     * Переход в архив на момент времени из поиска или списка событий.
     *
     * Камера и сутки могут не совпадать с открытыми: тогда сначала
     * загружаются нужные, а переход выполняется, когда шкала придёт
     * (см. pendingJumpMs).
     */
    function jumpTo(cameraIdValue, absMs) {
        if (!(absMs > 0)) {
            return
        }

        var cameraChanged = cameraIdValue.length > 0 && cameraIdValue !== archive.cameraId
        if (cameraChanged) {
            archive.cameraId = cameraIdValue
            archive.cameraName = Api.cameraName(cameraIdValue)
            archive.syncCameraCombo()
        }

        var date = archive.dateTextOf(absMs)
        var dateChanged = date !== archive.dateText
        archive.pendingJumpMs = absMs

        // Шкалу перечитываем и при смене камеры на те же сутки: записи
        // у другой камеры свои, и переход считался бы по чужой шкале.
        if (cameraChanged || dateChanged) {
            if (dateChanged) {
                archive.dateText = date
                var parts = date.split("-")
                archive.loadMonth(parseInt(parts[0], 10), parseInt(parts[1], 10))
            }
            archive.currentIndex = -1
            Api.loadArchiveDay(archive.cameraId, archive.dateText)
        } else {
            archive.applyPendingJump()
        }

        if (archive.visibility !== Window.FullScreen) {
            archive.visibility = Window.FullScreen
        }
    }

    /** Выполняет отложенный переход, когда шкала суток уже загружена. */
    function applyPendingJump() {
        if (!(archive.pendingJumpMs > 0)) {
            return
        }
        var absMs = archive.pendingJumpMs
        archive.pendingJumpMs = -1
        archive.seekToAbs(absMs)
    }

    /**
     * Переход ко времени, введённому руками: «ЧЧ:ММ» или «ЧЧ:ММ:СС».
     * Возвращает false, если строку разобрать не удалось.
     */
    function teleportTo(text) {
        var parts = text.replace(",", ":").replace(".", ":").split(":")
        if (parts.length < 2) {
            return false
        }
        var hours = parseInt(parts[0], 10)
        var minutes = parseInt(parts[1], 10)
        var seconds = parts.length > 2 ? parseInt(parts[2], 10) : 0
        if (isNaN(hours) || isNaN(minutes) || isNaN(seconds)
                || hours < 0 || hours > 23 || minutes < 0 || minutes > 59
                || seconds < 0 || seconds > 59) {
            return false
        }
        var offset = (hours * 3600 + minutes * 60 + seconds) * 1000
        if (Api.archiveDayStartMs <= 0) {
            return false
        }
        archive.seekToAbs(Api.archiveDayStartMs + offset)
        return true
    }

    /** Шаг по кадру: у записей частота 25 кадров в секунду. */
    function stepFrames(direction) {
        if (!archive.item) {
            return
        }
        archive.stepSeconds(direction / 25)
    }

    /**
     * Сохраняет текущий кадр в файл.
     *
     * Снимок нужен, чтобы приложить его к отчёту или переслать: кадр уже
     * есть в памяти элемента отрисовки, из записи его второй раз не берём.
     */
    function saveSnapshot() {
        if (!archive.item) {
            return
        }
        var absMs = archive.item.startMs + player.positionMs
        var camera = archive.cameraName.length > 0 ? archive.cameraName : qsTr("камера")
        // Имя файла без пробелов и косых черт: оно же попадает в проводник
        // и в письмо, и путь должен читаться без сюрпризов.
        camera = camera.replace(/[^0-9A-Za-z\u0400-\u04FF-]+/g, "_")
        var name = "nvr_" + camera + "_" + archive.dateText + "_"
                + archive.clockText(absMs).replace(/:/g, "") + ".jpg"
        var path = Wall.snapshotDirectory() + "/" + name
        if (video.saveFrame(path)) {
            archive.showNotice(qsTr("Кадр сохранён: %1").arg(path))
        } else {
            archive.showNotice(qsTr("Не удалось сохранить кадр"))
        }
    }

    /** Короткое сообщение в углу — само исчезает через несколько секунд. */
    function showNotice(text) {
        archive.notice = text
        noticeTimer.restart()
    }

    /** Ставит закладку на текущий момент показа. */
    function addBookmark(text) {
        if (!archive.item) {
            return
        }
        var absMs = archive.item.startMs + player.positionMs
        Api.addArchiveBookmark(archive.cameraId, absMs, text)
    }

    /** Готовит окно выгрузки: границы по умолчанию — полминуты до текущего места. */
    function prepareClipPopup() {
        if (!archive.item) {
            return
        }
        var position = player.positionMs / 1000
        var from = Math.max(0, position - 30)
        clipFromField.text = from.toFixed(1)
        clipToField.text = Math.max(position, from + 1).toFixed(1)
        clipNameField.text = ""
    }

    /** Просит сервер вырезать фрагмент и сохранить его файлом. */
    function downloadClip() {
        if (!archive.item) {
            return
        }
        var from = parseFloat(clipFromField.text.replace(",", "."))
        var to = parseFloat(clipToField.text.replace(",", "."))
        if (isNaN(from) || isNaN(to) || to <= from || from < 0) {
            archive.showNotice(qsTr("Границы фрагмента указаны неверно"))
            return
        }
        // Имя по умолчанию — камера и время начала фрагмента: так файл
        // потом узнаётся среди других выгрузок.
        var name = clipNameField.text.trim()
        if (name.length === 0) {
            name = "nvr_" + archive.dateText + "_"
                    + archive.clockText(archive.item.startMs + from * 1000).replace(/:/g, "")
        }
        Api.downloadClip(archive.cameraId, archive.item.path, from, to,
                         Wall.downloadDirectory(), name)
    }

    /**
     * Адрес кадра записи для момента под курсором.
     *
     * Пустая строка — под курсором пропуск в записи: кадра там нет,
     * и превью не показывается.
     */
    function frameUrlForRatio(ratio) {
        var items = Api.archiveItems
        if (ratio < 0 || items.length === 0 || Api.archiveDayEndMs <= Api.archiveDayStartMs) {
            return ""
        }
        var absMs = Api.archiveDayStartMs
                + ratio * (Api.archiveDayEndMs - Api.archiveDayStartMs)
        for (var i = 0; i < items.length; ++i) {
            if (absMs >= items[i].startMs && absMs < items[i].endMs) {
                return Api.archiveFrameUrl(archive.cameraId, items[i].path,
                                           (absMs - items[i].startMs) / 1000)
            }
        }
        return ""
    }

    /** Подпись к превью: время под курсором. */
    function hoverClockText() {
        if (archive.hoverRatio < 0 || Api.archiveDayEndMs <= Api.archiveDayStartMs) {
            return ""
        }
        return archive.clockText(Api.archiveDayStartMs
                                 + archive.hoverRatio
                                   * (Api.archiveDayEndMs - Api.archiveDayStartMs))
    }

    // Запрос кадра — после короткой паузы: мышь по шкале проходит десятки
    // секунд в секунду, и запрос на каждое движение завалил бы сервер.
    Timer {
        id: hoverTimer
        interval: 120
        onTriggered: archive.hoverSettled = archive.hoverRatio
    }

    onHoverRatioChanged: {
        if (archive.hoverRatio < 0) {
            archive.hoverSettled = -1
        } else {
            hoverTimer.restart()
        }
    }

    /** Подпись строки поиска или события: то, по чему оператор её узнаёт. */
    function eventLabel(record) {
        if (record.plateText && record.plateText.length > 0) {
            return record.plateMatch === "fuzzy"
                    ? record.plateText + " " + qsTr("(похожий номер)")
                    : record.plateText
        }
        if (record.matchedName && record.matchedName.length > 0) {
            return record.matchedName
        }
        if (record.caption && record.caption.length > 0) {
            return record.caption
        }
        return record.objectClass
    }

    /** Запускает поиск по архиву за выбранный период. */
    function runSearch() {
        var query = searchField.text.trim()
        if (query.length === 0) {
            return
        }
        // Период считается от выбранных суток: оператор уже смотрит
        // на нужный день, и искать в другом было бы неожиданностью.
        var toDate = archive.dateText
        var fromDate = archive.shiftDateText(toDate, -archive.periodDays())
        Api.searchArchive(query, fromDate, toDate)
    }

    /** Сколько суток назад смотреть при поиске. */
    function periodDays() {
        return periodCombo.currentIndex === 0 ? 0 : (periodCombo.currentIndex === 1 ? 6 : 29)
    }

    /** Дата со сдвигом в сутках от строки «ГГГГ-ММ-ДД». */
    function shiftDateText(text, days) {
        var parts = text.split("-")
        if (parts.length !== 3) {
            return text
        }
        var d = new Date(Date.UTC(parseInt(parts[0], 10), parseInt(parts[1], 10) - 1,
                                  parseInt(parts[2], 10)))
        d.setUTCDate(d.getUTCDate() + days)
        return d.getUTCFullYear() + "-" + archive.pad2(d.getUTCMonth() + 1)
                + "-" + archive.pad2(d.getUTCDate())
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
        function onClipChanged() {
            if (Api.clipPath.length > 0) {
                clipPopup.close()
                archive.showNotice(qsTr("Фрагмент сохранён: %1").arg(Api.clipPath))
            } else if (Api.clipError.length > 0) {
                archive.showNotice(qsTr("Фрагмент не выгружен: %1").arg(Api.clipError))
            }
        }
        function onArchiveDaysChanged() {
            archive.rebuildMonth()
        }
        function onArchiveDayChanged() {
            archive.currentIndex = -1
            if (Api.archiveItems.length === 0) {
                player.stop()
                video.clearFrame()
                archive.pendingJumpMs = -1
                return
            }
            // События суток нужны вкладке «События»: шкала знает только
            // время и класс, а оператору нужно слово.
            Api.loadArchiveEvents(archive.cameraId, Api.archiveDayStartMs,
                                  Api.archiveDayEndMs)
            // Закладки оператора — отдельной дорожкой на шкале.
            Api.loadArchiveBookmarks(archive.cameraId, Api.archiveDayStartMs,
                                     Api.archiveDayEndMs)
            if (archive.pendingJumpMs > 0) {
                // Переход из поиска или списка событий: открываем именно
                // тот момент, а не начало суток.
                archive.applyPendingJump()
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
    //
    // Пока открыт ввод текста (поиск, телепорт), клавиши не перехватываем:
    // иначе пробел и буквы не попадали бы в поле.
    Shortcut { enabled: !archive.typing; sequence: "Space"; onActivated: archive.togglePlay() }
    Shortcut { enabled: !archive.typing; sequence: "Left"; onActivated: archive.stepSeconds(-1) }
    Shortcut { enabled: !archive.typing; sequence: "Right"; onActivated: archive.stepSeconds(1) }
    Shortcut { enabled: !archive.typing; sequence: "Shift+Left"; onActivated: archive.stepSeconds(-10) }
    Shortcut { enabled: !archive.typing; sequence: "Shift+Right"; onActivated: archive.stepSeconds(10) }
    Shortcut { enabled: !archive.typing; sequence: "PgUp"; onActivated: archive.stepSeconds(-300) }
    Shortcut { enabled: !archive.typing; sequence: "PgDown"; onActivated: archive.stepSeconds(300) }
    Shortcut { enabled: !archive.typing; sequence: "Shift+PgUp"; onActivated: archive.stepSeconds(-1800) }
    Shortcut { enabled: !archive.typing; sequence: "Shift+PgDown"; onActivated: archive.stepSeconds(1800) }
    Shortcut { enabled: !archive.typing; sequence: ","; onActivated: archive.stepFrames(-1) }
    Shortcut { enabled: !archive.typing; sequence: "."; onActivated: archive.stepFrames(1) }
    Shortcut { enabled: !archive.typing; sequence: "Up"; onActivated: archive.prevItem() }
    Shortcut { enabled: !archive.typing; sequence: "Down"; onActivated: archive.nextItem() }
    Shortcut { enabled: !archive.typing; sequence: "S"; onActivated: archive.saveSnapshot() }
    Shortcut { enabled: !archive.typing; sequence: "Escape"; onActivated: archive.dismiss() }

    // Сообщение оператору гаснет само: его не надо закрывать.
    Timer {
        id: noticeTimer
        interval: 4000
        onTriggered: archive.notice = ""
    }

    // Переход ко времени, введённому руками.
    //
    // Нужен, когда время известно точно (из заявки, из звонка), а искать
    // его мышью по шкале — лишняя работа.
    Popup {
        id: teleportPopup
        x: Math.round((archive.width - width) / 2)
        y: Math.round(archive.height * 0.3)
        modal: true
        padding: 16

        contentItem: ColumnLayout {
            spacing: 10

            Label {
                text: qsTr("Перейти ко времени этих суток")
                color: "#ffffff"
            }
            Label {
                text: archive.dateText
                color: "#8e8e93"
                font.pixelSize: 12
            }
            TextField {
                id: teleportField
                Layout.preferredWidth: 180
                placeholderText: qsTr("ЧЧ:ММ:СС")
                selectByMouse: true
                onAccepted: {
                    if (archive.teleportTo(teleportField.text)) {
                        teleportPopup.close()
                    } else {
                        archive.showNotice(qsTr("Время не разобрано: нужно ЧЧ:ММ или ЧЧ:ММ:СС"))
                    }
                }
            }
            RowLayout {
                spacing: 8
                Item { Layout.fillWidth: true }
                Button {
                    text: qsTr("Отмена")
                    onClicked: teleportPopup.close()
                }
                Button {
                    text: qsTr("Перейти")
                    onClicked: {
                        if (archive.teleportTo(teleportField.text)) {
                            teleportPopup.close()
                        } else {
                            archive.showNotice(qsTr("Время не разобрано: нужно ЧЧ:ММ или ЧЧ:ММ:СС"))
                        }
                    }
                }
            }
        }
    }

    // Закладка: пояснение к моменту. Текст необязателен — метка времени
    // полезна и без слов.
    Popup {
        id: bookmarkPopup
        x: Math.round((archive.width - width) / 2)
        y: Math.round(archive.height * 0.3)
        modal: true
        padding: 16

        contentItem: ColumnLayout {
            spacing: 10

            Label {
                text: qsTr("Закладка на %1").arg(archive.item
                      ? archive.clockText(archive.item.startMs + player.positionMs)
                      : "--:--:--")
                color: "#ffffff"
            }
            TextField {
                id: bookmarkField
                Layout.preferredWidth: 320
                placeholderText: qsTr("Что здесь: «машина выехала»")
                selectByMouse: true
                onAccepted: {
                    archive.addBookmark(bookmarkField.text)
                    bookmarkPopup.close()
                }
            }
            TipBlock {
                Layout.preferredWidth: 360
                text: qsTr("Закладка — заметка на этот момент: она видна жёлтым "
                           + "флажком на шкале суток и списком во вкладке «Закладки». "
                           + "Пояснение необязательно: метка времени полезна и без слов, "
                           + "а щелчок по закладке ведёт к её моменту.")
            }
            RowLayout {
                spacing: 8
                Item { Layout.fillWidth: true }
                Button {
                    text: qsTr("Отмена")
                    onClicked: bookmarkPopup.close()
                }
                Button {
                    text: qsTr("Поставить")
                    onClicked: {
                        archive.addBookmark(bookmarkField.text)
                        bookmarkPopup.close()
                    }
                }
            }
        }
    }

    // Выгрузка фрагмента: границы в секундах от начала файла и имя файла.
    // По умолчанию — полминуты до текущего места: чаще всего нужно именно
    // «то, что было перед этим».
    Popup {
        id: clipPopup
        x: Math.round((archive.width - width) / 2)
        y: Math.round(archive.height * 0.3)
        modal: true
        padding: 16

        contentItem: ColumnLayout {
            spacing: 10

            Label {
                text: qsTr("Выгрузить фрагмент записи")
                color: "#ffffff"
            }
            Label {
                Layout.preferredWidth: 360
                wrapMode: Text.WordWrap
                color: "#8e8e93"
                font.pixelSize: 11
                text: archive.item ? qsTr("Файл: %1").arg(archive.item.path) : ""
            }
            RowLayout {
                spacing: 8
                Label { text: qsTr("С, с"); color: "#8e8e93" }
                TextField {
                    id: clipFromField
                    Layout.preferredWidth: 90
                    selectByMouse: true
                }
                Label { text: qsTr("по, с"); color: "#8e8e93" }
                TextField {
                    id: clipToField
                    Layout.preferredWidth: 90
                    selectByMouse: true
                }
            }
            TextField {
                id: clipNameField
                Layout.preferredWidth: 360
                placeholderText: qsTr("Имя файла (без него — по камере и времени)")
                selectByMouse: true
            }
            Label {
                Layout.preferredWidth: 360
                wrapMode: Text.WordWrap
                color: Api.clipError.length > 0 ? "#ff8a80" : "#8e8e93"
                font.pixelSize: 11
                text: Api.clipError.length > 0
                      ? Api.clipError
                      : qsTr("Фрагмент вырезает сервер; файл сохраняется в папку «Загрузки/NVR».")
            }
            TipBlock {
                Layout.preferredWidth: 360
                text: qsTr("Границы — в секундах от начала текущего файла записи: "
                           + "по умолчанию полминуты до текущего места, потому что чаще "
                           + "всего нужно именно то, что было перед ним. Режет сервер, "
                           + "границы получаются точными до кадра; файл кладётся "
                           + "в «Загрузки/NVR».")
            }
            RowLayout {
                spacing: 8
                Item { Layout.fillWidth: true }
                Button {
                    text: qsTr("Отмена")
                    onClicked: clipPopup.close()
                }
                Button {
                    text: Api.clipBusy ? qsTr("Выгрузка…") : qsTr("Выгрузить")
                    enabled: !Api.clipBusy
                    onClicked: archive.downloadClip()
                }
            }
        }
    }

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
                    // Подпись с именем сервера: камеры двух серверов могут
                    // называться одинаково.
                    textRole: "title"
                    onActivated: function (index) {
                        if (index >= 0 && index < Api.cameras.length) {
                            // Ключ, а не идентификатор: у разных серверов
                            // номера камер совпадают.
                            archive.open(Api.cameras[index].key, Api.cameras[index].title)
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

            // Левая панель: календарь, поиск по архиву и события суток.
            //
            // Вкладки, а не три отдельных окна: всё это способы выбрать
            // время, и держать их в одном месте удобнее, чем в разных.
            Rectangle {
                Layout.preferredWidth: 300
                Layout.fillHeight: true
                color: "#141416"

                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: 8
                    spacing: 6

                    TabBar {
                        id: sideTabs
                        Layout.fillWidth: true
                        TabButton { text: qsTr("Календарь") }
                        TabButton { text: qsTr("Поиск") }
                        TabButton { text: qsTr("События") }
                        TabButton { text: qsTr("Закладки") }
                    }

                    StackLayout {
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        currentIndex: sideTabs.currentIndex

                        // Календарь месяца.
                        ColumnLayout {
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

                                        width: 34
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

                        // Поиск по описанию кадра, номеру или имени.
                        ColumnLayout {
                            spacing: 6

                            TextField {
                                id: searchField
                                Layout.fillWidth: true
                                placeholderText: qsTr("«красная машина», номер, имя…")
                                selectByMouse: true
                                onAccepted: archive.runSearch()
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 6

                                Label {
                                    text: qsTr("Период")
                                    color: "#8e8e93"
                                }
                                ComboBox {
                                    id: periodCombo
                                    Layout.fillWidth: true
                                    model: [qsTr("Эти сутки"), qsTr("7 суток"), qsTr("30 суток")]
                                    currentIndex: 1
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 6

                                Button {
                                    text: qsTr("Найти")
                                    enabled: searchField.text.trim().length > 0
                                             && !Api.archiveSearchBusy
                                    onClicked: archive.runSearch()
                                }
                                Label {
                                    Layout.fillWidth: true
                                    wrapMode: Text.WordWrap
                                    color: Api.archiveSearchError.length > 0 ? "#ff453a"
                                                                              : "#8e8e93"
                                    font.pixelSize: 11
                                    text: {
                                        if (Api.archiveSearchError.length > 0) {
                                            return Api.archiveSearchError
                                        }
                                        if (Api.archiveSearchBusy) {
                                            return qsTr("Ищу…")
                                        }
                                        if (Api.archiveSearchResults.length === 0) {
                                            return ""
                                        }
                                        return qsTr("Найдено: %1").arg(Api.archiveSearchTotal)
                                    }
                                }
                            }

                            ListView {
                                id: searchList
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                clip: true
                                spacing: 2
                                model: Api.archiveSearchResults

                                delegate: Rectangle {
                                    width: searchList.width
                                    height: searchText.implicitHeight + 12
                                    radius: 4
                                    color: searchMouse.containsMouse ? "#26262b" : "transparent"

                                    Label {
                                        id: searchText
                                        anchors.fill: parent
                                        anchors.margins: 6
                                        wrapMode: Text.WordWrap
                                        color: "#d1d1d6"
                                        font.pixelSize: 12
                                        text: archive.clockText(modelData.timeMs) + "  "
                                              + (modelData.cameraName.length > 0
                                                 ? modelData.cameraName : modelData.cameraId)
                                              + "\n" + archive.eventLabel(modelData)
                                    }

                                    MouseArea {
                                        id: searchMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        onClicked: archive.jumpTo(modelData.cameraKey,
                                                                  modelData.timeMs)
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                wrapMode: Text.WordWrap
                                color: "#6e6e73"
                                font.pixelSize: 11
                                visible: !Api.archiveSearchBusy
                                         && Api.archiveSearchResults.length === 0
                                text: qsTr("Ищите по описанию кадра, номеру машины или имени из справочника. "
                                           + "Найденное открывается в архиве на нужном моменте.")
                            }
                        }

                        // События выбранных суток.
                        ColumnLayout {
                            spacing: 6

                            ListView {
                                id: eventsList
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                clip: true
                                spacing: 2
                                model: Api.archiveDayEvents

                                delegate: Rectangle {
                                    width: eventsList.width
                                    height: eventText.implicitHeight + 12
                                    radius: 4
                                    color: eventMouse.containsMouse ? "#26262b" : "transparent"

                                    Label {
                                        id: eventText
                                        anchors.fill: parent
                                        anchors.margins: 6
                                        wrapMode: Text.WordWrap
                                        color: "#d1d1d6"
                                        font.pixelSize: 12
                                        text: archive.clockText(modelData.timeMs) + "  "
                                              + archive.eventLabel(modelData)
                                    }

                                    MouseArea {
                                        id: eventMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        onClicked: archive.seekToAbs(modelData.timeMs)
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                wrapMode: Text.WordWrap
                                color: "#6e6e73"
                                font.pixelSize: 11
                                visible: Api.archiveDayEvents.length === 0
                                text: Api.archiveBusy ? qsTr("Загрузка…")
                                                      : qsTr("За эти сутки событий нет")
                            }
                        }

                        // Закладки суток: метка времени, пояснение и автор.
                        ColumnLayout {
                            spacing: 6

                            ListView {
                                id: bookmarkList
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                clip: true
                                spacing: 2
                                model: Api.archiveBookmarks

                                delegate: Rectangle {
                                    width: bookmarkList.width
                                    height: bookmarkRow.implicitHeight + 12
                                    radius: 4
                                    color: bookmarkMouse.containsMouse ? "#26262b" : "transparent"

                                    RowLayout {
                                        id: bookmarkRow
                                        anchors.fill: parent
                                        anchors.margins: 6
                                        spacing: 6

                                        Label {
                                            Layout.fillWidth: true
                                            wrapMode: Text.WordWrap
                                            color: "#d1d1d6"
                                            font.pixelSize: 12
                                            text: archive.clockText(modelData.timeMs)
                                                  + (modelData.comment.length > 0
                                                     ? "  " + modelData.comment : "")
                                        }

                                        ToolButton {
                                            text: "×"
                                            onClicked: Api.removeArchiveBookmark(modelData.id)
                                            ToolTip.visible: hovered
                                            ToolTip.text: qsTr("Убрать закладку")
                                        }
                                    }

                                    MouseArea {
                                        id: bookmarkMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        // Кнопка крестика забирает нажатие
                                        // себе, поэтому переход по метке
                                        // срабатывает только по остальной
                                        // части строки.
                                        onClicked: archive.seekToAbs(modelData.timeMs)
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                wrapMode: Text.WordWrap
                                color: "#6e6e73"
                                font.pixelSize: 11
                                visible: Api.archiveBookmarks.length === 0
                                text: qsTr("Закладка ставится кнопкой «Закладка» внизу: "
                                           + "она отмечает момент, к которому нужно вернуться.")
                            }
                        }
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

                    // Сообщение о сохранённом снимке и об отказе: в углу,
                    // чтобы не закрывать картинку.
                    Label {
                        anchors.left: parent.left
                        anchors.bottom: parent.bottom
                        anchors.margins: 12
                        visible: archive.notice.length > 0
                        text: archive.notice
                        color: "#ffffff"
                        padding: 8
                        background: Rectangle {
                            color: "#1c1c1e"
                            radius: 4
                        }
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
                        bookmarks: Api.archiveBookmarks
                        dayStartMs: Api.archiveDayStartMs
                        dayEndMs: Api.archiveDayEndMs
                        tzOffsetSec: Api.archiveTzOffsetSec
                        cursorRatio: archive.cursorRatio
                        selectedIndex: archive.currentIndex
                        onSeekRequested: function (ratio) {
                            archive.seekToRatio(ratio)
                        }
                        onHoverRatioChanged: function (ratio) {
                            archive.hoverRatio = ratio
                        }
                    }

                    // Превью кадра под курсором: картинка над шкалой, у того
                    // места, куда показывает мышь. Кадр отдаёт сервер; пока
                    // он идёт, на месте картинки видно время.
                    Rectangle {
                        id: hoverPreview
                        visible: archive.hoverRatio >= 0 && archive.hoverSettled >= 0
                                 && hoverFrame.source.toString().length > 0
                        width: 172
                        height: 116
                        x: Math.max(4, Math.min(parent.width - width - 4,
                                               timeline.xOf(archive.hoverRatio) - width / 2))
                        y: -height - 6
                        color: "#111114"
                        border.width: 1
                        border.color: "#3a3a3f"
                        radius: 4

                        Image {
                            id: hoverFrame
                            anchors.fill: parent
                            anchors.margins: 2
                            fillMode: Image.PreserveAspectFit
                            cache: false
                            asynchronous: true
                            source: archive.frameUrlForRatio(archive.hoverSettled)
                        }

                        Label {
                            anchors.centerIn: parent
                            visible: hoverFrame.status !== Image.Ready
                            text: archive.hoverClockText()
                            color: "#8e8e93"
                            font.pixelSize: 12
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
                        spacing: 6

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

                        // Крупные шаги и кадры: при разборе записи сначала
                        // идут минутами, а у самого момента — по кадрам.
                        ToolButton {
                            text: "-5м"
                            enabled: archive.item !== null
                            onClicked: archive.stepSeconds(-300)
                        }
                        ToolButton {
                            text: "+5м"
                            enabled: archive.item !== null
                            onClicked: archive.stepSeconds(300)
                        }
                        ToolButton {
                            text: "-30м"
                            enabled: archive.item !== null
                            onClicked: archive.stepSeconds(-1800)
                        }
                        ToolButton {
                            text: "+30м"
                            enabled: archive.item !== null
                            onClicked: archive.stepSeconds(1800)
                        }
                        ToolButton {
                            text: "◂кадр"
                            enabled: player.active
                            onClicked: archive.stepFrames(-1)
                        }
                        ToolButton {
                            text: "кадр▸"
                            enabled: player.active
                            onClicked: archive.stepFrames(1)
                        }

                        Button {
                            text: archive.speed + "×"
                            enabled: player.active
                            onClicked: archive.cycleSpeed()
                        }

                        Button {
                            text: qsTr("Перейти…")
                            enabled: archive.item !== null
                            onClicked: {
                                teleportField.text = archive.item
                                        ? archive.clockText(archive.item.startMs
                                                          + player.positionMs) : ""
                                teleportPopup.open()
                                teleportField.forceActiveFocus()
                                teleportField.selectAll()
                            }
                        }

                        Button {
                            text: qsTr("Снимок")
                            enabled: player.active
                            onClicked: archive.saveSnapshot()
                        }

                        // Закладка на текущий момент: оператор отметил
                        // место, к которому вернётся.
                        Button {
                            text: qsTr("Закладка")
                            enabled: archive.item !== null
                            onClicked: {
                                bookmarkField.text = ""
                                bookmarkPopup.open()
                                bookmarkField.forceActiveFocus()
                            }
                        }

                        Button {
                            text: qsTr("Фрагмент…")
                            enabled: archive.item !== null
                            onClicked: {
                                archive.prepareClipPopup()
                                clipPopup.open()
                            }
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
