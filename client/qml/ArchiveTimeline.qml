import QtQuick

// Шкала архива за сутки.
//
// Рисуется на Canvas, а не набором прямоугольников: полос записей за сутки
// бывает несколько сотен (файлы по пять минут), и сотни элементов QML
// на каждое движение шкалы — это заметные тормоза. Canvas перерисовывает
// всю шкалу одним проходом и только когда что-то изменилось.
//
// Доли (ratio) — от полуночи суток камеры, 0..1. Их считает сервер, поэтому
// шкала показывает то же время, что и сервер, независимо от пояса рабочего
// места оператора.
Item {
    id: timeline

    /** Записи суток: { startRatio, endRatio, protected, trigger }. */
    property var items: []
    /** Отметки обнаружений: { startRatio, endRatio, class, kind }. */
    property var marks: []
    /**
     * Закладки оператора: { timeMs, comment }.
     *
     * Приходят временем, а не долей: закладка хранится моментом времени,
     * а доля суток зависит от пояса, в котором шкалу показывают.
     */
    property var bookmarks: []
    /** Начало суток в миллисекундах эпохи. */
    property real dayStartMs: 0
    property real dayEndMs: 0
    /** Смещение пояса камеры, секунды: по нему подписываем часы. */
    property int tzOffsetSec: 0
    /** Где сейчас воспроизведение (доля суток). */
    property real cursorRatio: 0
    /** Видимый кусок суток: от и до, доли 0..1. */
    property real fromRatio: 0
    property real toRatio: 1
    /** Какая запись открыта: её полоса рисуется ярче. */
    property int selectedIndex: -1

    /**
     * Куда оператор попросил перейти.
     *
     * Шкала не открывает записи сама: она не знает ни адресов файлов, ни
     * того, что сейчас играет плеер. Решение принимает окно архива.
     */
    signal seekRequested(real ratio)
    /**
     * Курсор наведён на шкалу: доля суток под ним (-1 — курсор ушёл).
     *
     * Нужно для превью кадра: окно архива спрашивает у сервера кадр
     * этого момента и показывает его над шкалой.
     */
    signal hoverRatioChanged(real ratio)

    readonly property real span: Math.max(timeline.toRatio - timeline.fromRatio, 0.000001)
    /** Самый узкий показываемый кусок суток: примерно полминуты. */
    readonly property real minSpan: 0.0004

    implicitHeight: 96

    function pad2(value) {
        return value < 10 ? "0" + value : "" + value
    }

    function xOf(ratio) {
        return (ratio - timeline.fromRatio) / timeline.span * width
    }

    function ratioOf(x) {
        return timeline.fromRatio + x / Math.max(width, 1) * timeline.span
    }

    /** Время суток камеры для доли: «ЧЧ:ММ». */
    function timeAt(ratio) {
        var absMs = timeline.dayStartMs + ratio * (timeline.dayEndMs - timeline.dayStartMs)
        var d = new Date(absMs + timeline.tzOffsetSec * 1000)
        return timeline.pad2(d.getUTCHours()) + ":" + timeline.pad2(d.getUTCMinutes())
    }

    /**
     * Шаг сетки в минутах.
     *
     * Подписи не должны налезать друг на друга, поэтому шаг подбирается по
     * ширине: на сутках это часы, на получасе — пятиминутные отметки.
     */
    function gridStepMinutes() {
        var minutes = timeline.span * 1440
        var steps = [1, 2, 5, 10, 15, 30, 60, 120, 180, 360]
        var width = Math.max(timeline.width, 1)
        for (var i = 0; i < steps.length; ++i) {
            // 64 пикселя на подпись — с запасом, чтобы «23:45» не липло
            // к соседней.
            if (minutes / steps[i] <= width / 64) {
                return steps[i]
            }
        }
        return 360
    }

    /** Масштабирует шкалу вокруг точки, над которой стоит курсор. */
    function zoomAt(ratio, factor) {
        var newSpan = Math.min(Math.max(timeline.span / factor, timeline.minSpan), 1)
        var left = ratio - (ratio - timeline.fromRatio) / factor
        left = Math.max(0, Math.min(1 - newSpan, left))
        timeline.fromRatio = left
        timeline.toRatio = left + newSpan
    }

    /** Сдвигает видимый кусок суток на долю от его ширины. */
    function panBy(fractionOfSpan) {
        var shift = fractionOfSpan * timeline.span
        var left = Math.max(0, Math.min(1 - timeline.span, timeline.fromRatio + shift))
        timeline.fromRatio = left
        timeline.toRatio = left + timeline.span
    }

    function resetZoom() {
        timeline.fromRatio = 0
        timeline.toRatio = 1
    }

    /** Перерисовывает шкалу. Вызывается при любом изменении данных. */
    function repaint() {
        canvas.requestPaint()
    }

    onItemsChanged: repaint()
    onMarksChanged: repaint()
    onBookmarksChanged: repaint()
    onCursorRatioChanged: repaint()
    onFromRatioChanged: repaint()
    onToRatioChanged: repaint()
    onSelectedIndexChanged: repaint()
    onWidthChanged: repaint()
    onHeightChanged: repaint()
    onDayStartMsChanged: repaint()
    onDayEndMsChanged: repaint()

    Canvas {
        id: canvas
        anchors.fill: parent
        antialiasing: false

        onPaint: {
            var ctx = getContext("2d")
            var w = canvas.width
            var h = canvas.height
            if (w <= 0 || h <= 0) {
                return
            }

            ctx.clearRect(0, 0, w, h)
            ctx.fillStyle = "#141416"
            ctx.fillRect(0, 0, w, h)

            // Сетка времени с подписями.
            var step = timeline.gridStepMinutes()
            var firstMinute = Math.ceil(timeline.fromRatio * 1440 / step) * step
            var lastMinute = timeline.toRatio * 1440
            ctx.font = "11px sans-serif"
            ctx.textBaseline = "top"
            for (var m = firstMinute; m <= lastMinute + 0.001; m += step) {
                var ratio = m / 1440
                var x = timeline.xOf(ratio)
                if (x < -1 || x > w + 1) {
                    continue
                }
                ctx.strokeStyle = "#2c2c31"
                ctx.lineWidth = 1
                ctx.beginPath()
                ctx.moveTo(Math.round(x) + 0.5, 0)
                ctx.lineTo(Math.round(x) + 0.5, h - 18)
                ctx.stroke()

                ctx.fillStyle = "#8e8e93"
                ctx.fillText(timeline.timeAt(ratio), Math.round(x) + 4, 3)
            }

            // Полосы записей. Сверху — сама запись, ниже — отметки событий.
            var top = 18
            var bottom = h - 20
            for (var i = 0; i < timeline.items.length; ++i) {
                var item = timeline.items[i]
                var x1 = timeline.xOf(item.startRatio)
                var x2 = timeline.xOf(item.endRatio)
                if (x2 < -2 || x1 > w + 2) {
                    continue
                }
                var barWidth = Math.max(x2 - x1, 1)
                if (i === timeline.selectedIndex) {
                    ctx.fillStyle = "#4aa3ff"
                } else if (item.protected) {
                    ctx.fillStyle = "#9a7024"
                } else {
                    ctx.fillStyle = "#2f7d55"
                }
                ctx.fillRect(x1, top, barWidth, bottom - top)
            }

            // Отметки обнаружений: тонкая полоса внизу шкалы. Даже на сутках
            // она шириной в пару пикселей, поэтому не меньше двух.
            var markY = h - 14
            for (var k = 0; k < timeline.marks.length; ++k) {
                var mark = timeline.marks[k]
                var mx1 = timeline.xOf(mark.startRatio)
                var mx2 = timeline.xOf(mark.endRatio)
                if (mx2 < -2 || mx1 > w + 2) {
                    continue
                }
                ctx.fillStyle = mark.kind === "plate" ? "#ff9f0a" : "#0a84ff"
                ctx.fillRect(mx1, markY, Math.max(mx2 - mx1, 2), 6)
            }

            // Закладки оператора: флажок у верхнего края и тонкая черта
            // вниз. Отдельно от отметок событий (те внизу) — закладка
            // поставлена человеком, а не детектором.
            var daySpan = timeline.dayEndMs - timeline.dayStartMs
            if (daySpan > 0) {
                for (var b = 0; b < timeline.bookmarks.length; ++b) {
                    var mark = timeline.bookmarks[b]
                    var ratio = (mark.timeMs - timeline.dayStartMs) / daySpan
                    if (ratio < timeline.fromRatio || ratio > timeline.toRatio) {
                        continue
                    }
                    var bmx = timeline.xOf(ratio)

                    ctx.strokeStyle = "rgba(255, 214, 10, 0.55)"
                    ctx.lineWidth = 1
                    ctx.beginPath()
                    ctx.moveTo(bmx, 8)
                    ctx.lineTo(bmx, h - 18)
                    ctx.stroke()

                    ctx.fillStyle = "#ffd60a"
                    ctx.beginPath()
                    ctx.moveTo(bmx - 4, 0)
                    ctx.lineTo(bmx + 4, 0)
                    ctx.lineTo(bmx + 4, 6)
                    ctx.lineTo(bmx, 10)
                    ctx.lineTo(bmx - 4, 6)
                    ctx.closePath()
                    ctx.fill()
                }
            }

            // Текущая позиция воспроизведения.
            if (timeline.cursorRatio >= timeline.fromRatio
                    && timeline.cursorRatio <= timeline.toRatio) {
                var cx = timeline.xOf(timeline.cursorRatio)
                ctx.strokeStyle = "#ff453a"
                ctx.lineWidth = 2
                ctx.beginPath()
                ctx.moveTo(cx, 0)
                ctx.lineTo(cx, h)
                ctx.stroke()

                ctx.fillStyle = "#ff453a"
                ctx.beginPath()
                ctx.moveTo(cx - 5, 0)
                ctx.lineTo(cx + 5, 0)
                ctx.lineTo(cx, 8)
                ctx.closePath()
                ctx.fill()
            }

            // Рамка: шкала должна читаться как отдельный элемент, а не как
            // продолжение фона окна.
            ctx.strokeStyle = "#3a3a3f"
            ctx.lineWidth = 1
            ctx.strokeRect(0.5, 0.5, w - 1, h - 1)
        }
    }

    MouseArea {
        id: mouse
        anchors.fill: parent

        property real pressX: 0
        property bool dragged: false

        hoverEnabled: true

        onPressed: function (event) {
            pressX = event.x
            dragged = false
        }
        onPositionChanged: function (event) {
            if (!pressed) {
                // Курсор ведут по шкале — окно показывает превью кадра.
                timeline.hoverRatioChanged(timeline.ratioOf(event.x))
                return
            }
            var dx = event.x - pressX
            if (!dragged && Math.abs(dx) > 4) {
                dragged = true
            }
            if (dragged) {
                // Тянем содержимое за собой: шкала уходит влево, когда
                // оператор ведёт мышь вправо.
                timeline.panBy(-dx / Math.max(timeline.width, 1))
                pressX = event.x
            }
        }
        onReleased: function (event) {
            if (!dragged) {
                timeline.seekRequested(timeline.ratioOf(event.x))
            }
        }
        onExited: timeline.hoverRatioChanged(-1)
        onWheel: function (wheel) {
            // Колесо мыши масштабирует вокруг курсора, а не вокруг центра:
            // оператор смотрит на нужную секунду и её же должен удержать.
            var ratio = timeline.ratioOf(wheel.x)
            timeline.zoomAt(ratio, wheel.angleDelta.y > 0 ? 1.25 : 0.8)
        }
        onDoubleClicked: timeline.resetZoom()
    }
}
