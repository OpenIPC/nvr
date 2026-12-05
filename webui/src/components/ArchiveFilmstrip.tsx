import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Maximize2, X } from 'lucide-react'

/**
 * Лента кадров записи и её полноэкранный вид.
 *
 * Зачем. Шаг по кадрам работает, когда оператор уже знает, что ищет. Но чаще
 * нужно другое: увидеть, что было ДО и ПОСЛЕ, и ткнуть в нужный кадр. На
 * шкале дня этого не видно (минута — несколько пикселей), а по картинке
 * видно сразу.
 *
 * Почему кадры снимает сам браузер, а не сервер. Файл записи уже отдаётся
 * Range-запросами, и браузер умеет декодировать его в любом месте; отдельный
 * эндпоинт с ffmpeg означал бы ещё один процесс на каждый показ ленты.
 * Кадры снимаются скрытым <video> последовательно: параллельные перемотки
 * одного и того же файла в браузере работают медленнее, чем очередь.
 */

/** Размер кадра, px. */
const THUMB_W = 96
const THUMB_H = 54

/** Сколько кадров держим в кэше: около минуты записи вокруг текущего места. */
const CACHE_LIMIT = 60

/** Сколько кадров в полоске и с каким шагом (нечётное — центр один). */
const COUNT = 9
const STEP_SEC = 1

/** Кадры для набора секунд: снимает скрытое <video>, кэширует по секундам. */
function useFilmstrip(src: string, times: number[], duration: number, limit: number) {
  const cache = useRef<Map<number, string>>(new Map())
  const [thumbs, setThumbs] = useState<Record<number, string>>({})

  const key = times.join(',')

  useEffect(() => {
    if (!src || times.length === 0) return

    const collect = () => {
      const ready: Record<number, string> = {}
      for (const sec of times) {
        const url = cache.current.get(sec)
        if (url) ready[sec] = url
      }
      setThumbs(ready)
    }

    const missing = times.filter((sec) => !cache.current.has(sec))
    if (missing.length === 0) {
      collect()
      return
    }

    let cancelled = false
    const video = document.createElement('video')
    video.preload = 'auto'
    video.muted = true
    video.src = src
    const canvas = document.createElement('canvas')
    canvas.width = THUMB_W
    canvas.height = THUMB_H
    const ctx = canvas.getContext('2d')

    const seekTo = (sec: number) =>
      new Promise<void>((resolve) => {
        const done = () => {
          video.removeEventListener('seeked', done)
          resolve()
        }
        video.addEventListener('seeked', done)
        // Середина секунды: так кадр гарантированно относится к этой секунде,
        // а не к соседней на границе.
        video.currentTime = Math.min(sec + 0.5, Math.max(0, duration - 0.05))
      })

    const run = async () => {
      try {
        await new Promise<void>((resolve) => {
          if (video.readyState >= 1) {
            resolve()
            return
          }
          video.addEventListener('loadedmetadata', () => resolve(), { once: true })
          // Битый файл не должен держать очередь вечно.
          setTimeout(resolve, 3000)
        })

        for (const sec of missing) {
          if (cancelled || !ctx) return
          await seekTo(sec)
          if (cancelled) return
          ctx.drawImage(video, 0, 0, THUMB_W, THUMB_H)
          // Кэш не растёт бесконечно: оператор может прочёсывать запись
          // часами, а каждая картинка — это строка base64 в памяти вкладки.
          if (cache.current.size > limit) cache.current.clear()
          cache.current.set(sec, canvas.toDataURL('image/jpeg', 0.7))
          collect()
        }
      } catch {
        // Лента — подсказка, а не условие работы: не вышло — просто не будет
        // кадров, шаг по кадрам и шкала остаются.
      }
    }

    void run()
    return () => {
      cancelled = true
      video.removeAttribute('src')
      video.load()
    }
    // key — это и есть набор моментов; сравнение по строке не даёт
    // перезапускать съёмку на каждый лишний рендер.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [src, key, duration, limit])

  return thumbs
}

/** Подпись кадра: время от начала записи. */
function fmtOffset(sec: number, duration: number): string {
  const s = Math.max(0, Math.min(Math.round(sec), Math.round(duration)))
  const mm = String(Math.floor(s / 60)).padStart(2, '0')
  const ss = String(s % 60).padStart(2, '0')
  return `${mm}:${ss}`
}

interface StripProps {
  /** Ссылка на файл записи. */
  src: string
  /** Текущая позиция, сек от начала записи. */
  centerSec: number
  /** Длительность записи, сек — чтобы не просить кадры за концом. */
  duration: number
  /** Щелчок по кадру: перейти на эту секунду. */
  onPick: (sec: number) => void
  /** Развернуть ленту на весь экран. */
  onExpand?: () => void
}

/** Лента кадров вокруг текущего места записи (полоска под видео). */
export default function ArchiveFilmstrip({
  src, centerSec, duration, onPick, onExpand,
}: StripProps) {
  const { t } = useTranslation()

  // Моменты вокруг центра. Края прижимаем к записи: за её пределами кадров нет,
  // а пустые клетки в ленте только мешают.
  const times = useMemo(() => {
    const half = Math.floor(COUNT / 2)
    const center = Math.round(centerSec)
    const out: number[] = []
    for (let i = -half; i <= half; i++) {
      const sec = center + i * STEP_SEC
      if (sec < 0) continue
      if (duration > 0 && sec > duration) continue
      out.push(sec)
    }
    return out
  }, [centerSec, duration])

  const thumbs = useFilmstrip(src, times, duration, CACHE_LIMIT)

  if (times.length === 0) return null

  return (
    <div
      title={t('recordingsPage.filmstripHint')}
      style={{ display: 'flex', gap: 4, marginBottom: 6, alignItems: 'flex-end' }}
    >
      {times.map((sec) => {
        const url = thumbs[sec]
        const active = Math.abs(sec - centerSec) < 0.5
        return (
          <button
            key={sec}
            onClick={() => onPick(sec)}
            title={fmtOffset(sec, duration)}
            style={{
              position: 'relative',
              width: 74,
              height: 42,
              padding: 0,
              border: active ? '2px solid #fff' : '1px solid rgba(255,255,255,0.15)',
              borderRadius: 3,
              overflow: 'hidden',
              cursor: 'pointer',
              background: url ? 'transparent' : 'rgba(255,255,255,0.07)',
              flexShrink: 0,
            }}
          >
            {url && (
              <img
                src={url}
                alt=""
                style={{ width: '100%', height: '100%', objectFit: 'cover', display: 'block' }}
              />
            )}
            {!url && (
              <span style={{ fontSize: 9, color: 'rgba(255,255,255,0.4)' }}>…</span>
            )}
          </button>
        )
      })}
      {onExpand && (
        <button
          className="btn btn-outline btn-sm"
          onClick={onExpand}
          title={t('recordingsPage.filmstripExpand')}
          style={{ marginLeft: 4 }}
        >
          <Maximize2 size={13} />
        </button>
      )}
    </div>
  )
}

interface ModalProps {
  /** Ссылка на файл записи. */
  src: string
  /** Текущая позиция, сек от начала записи. */
  centerSec: number
  /** Длительность записи, сек. */
  duration: number
  /** Сколько кадров показать в полноэкранном виде. */
  count?: number
  /** Перейти на эту секунду. */
  onPick: (sec: number) => void
  /** Отметить начало фрагмента этим кадром. */
  onMarkStart: (sec: number) => void
  /** Отметить конец фрагмента этим кадром. */
  onMarkEnd: (sec: number) => void
  /** Уже отмеченные границы — чтобы подсветить их в сетке. */
  markA?: number | null
  markB?: number | null
  onClose: () => void
}

/**
 * Полноэкранная лента: вся запись одной сеткой кадров.
 *
 * Нужна для длинных участков: в полоске видно девять секунд, а «найти, где
 * въехала машина» — это просмотр минут. Кадры снимаются по одному и
 * появляются по мере готовности; порядок — от текущего места к краям, чтобы
 * нужное оказалось на экране первым.
 */
export function FilmstripModal({
  src, centerSec, duration, count = 96, onPick, onMarkStart, onMarkEnd,
  markA, markB, onClose,
}: ModalProps) {
  const { t } = useTranslation()

  const times = useMemo(() => {
    if (duration <= 0) return []
    // Шаг подбираем так, чтобы вся запись уложилась в сетку. Мельче секунды
    // смысла нет: кадр на такой сетке всё равно не различить.
    const step = Math.max(1, duration / count)
    const out: number[] = []
    for (let sec = 0; sec < duration; sec += step) out.push(Math.round(sec * 10) / 10)
    // Снимаем от текущего места к краям: оператор ищет рядом с тем, что
    // смотрит, и первые кадры должны быть именно оттуда.
    const center = Math.round(centerSec)
    out.sort((a, b) => Math.abs(a - center) - Math.abs(b - center))
    return out
  }, [duration, count, centerSec])

  const thumbs = useFilmstrip(src, times, duration, 400)
  const ready = times.filter((sec) => thumbs[sec]).length

  // Esc закрывает полноэкранную ленту, а не плеер под ней.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation()
        onClose()
      }
    }
    document.addEventListener('keydown', onKey, true)
    return () => document.removeEventListener('keydown', onKey, true)
  }, [onClose])

  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 60,
        background: 'rgba(8,10,12,0.94)',
        display: 'flex',
        flexDirection: 'column',
        padding: 14,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 10, color: '#fff' }}>
        <strong style={{ fontSize: 14 }}>{t('recordingsPage.filmstripTitle')}</strong>
        <span style={{ fontSize: 12, color: 'rgba(255,255,255,0.6)' }}>
          {t('recordingsPage.filmstripBigHint')}
        </span>
        <span style={{ fontSize: 12, color: 'rgba(255,255,255,0.45)', marginLeft: 'auto' }}>
          {ready}/{times.length}
        </span>
        <button className="btn btn-outline btn-sm" onClick={onClose} title={t('recordingsPage.playerClose')}>
          <X size={14} />
        </button>
      </div>

      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fill, minmax(150px, 1fr))',
          gap: 6,
          overflowY: 'auto',
          alignContent: 'start',
        }}
      >
        {times.map((sec) => {
          const url = thumbs[sec]
          const isA = markA != null && Math.abs(sec - markA) < 0.6
          const isB = markB != null && Math.abs(sec - markB) < 0.6
          const active = Math.abs(sec - centerSec) < 0.6
          const border = isA ? '2px solid #34c759' : isB ? '2px solid #ff9f0a'
            : active ? '2px solid #fff' : '1px solid rgba(255,255,255,0.12)'
          return (
            <button
              key={sec}
              title={`${fmtOffset(sec, duration)} — ${t('recordingsPage.filmstripBigClick')}`}
              onClick={(e) => {
                // Shift — начало фрагмента, Alt — конец: разметка идёт одним
                // движением, без возврата к кнопкам под плеером.
                if (e.shiftKey) onMarkStart(sec)
                else if (e.altKey) onMarkEnd(sec)
                else onPick(sec)
              }}
              style={{
                position: 'relative',
                padding: 0,
                border,
                borderRadius: 4,
                overflow: 'hidden',
                cursor: 'pointer',
                background: url ? 'transparent' : 'rgba(255,255,255,0.06)',
                aspectRatio: '16 / 9',
              }}
            >
              {url && (
                <img src={url} alt="" style={{ width: '100%', height: '100%', objectFit: 'cover', display: 'block' }} />
              )}
              <span
                style={{
                  position: 'absolute', left: 4, bottom: 3, fontSize: 10,
                  color: '#fff', textShadow: '0 0 3px #000', fontVariantNumeric: 'tabular-nums',
                }}
              >
                {fmtOffset(sec, duration)}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
