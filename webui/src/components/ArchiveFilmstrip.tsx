import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

/**
 * Лента кадров вокруг текущего места записи.
 *
 * Зачем. Шаг по кадрам работает, когда оператор уже знает, что ищет. Но чаще
 * нужно другое: увидеть, что было ДО и ПОСЛЕ, и ткнуть в нужный кадр. На
 * шкале дня этого не видно (минута — несколько пикселей), а на глаз по
 * картинке видно сразу.
 *
 * Почему кадры снимает сам браузер, а не сервер. Файл записи уже отдаётся
 *Range-запросами, и браузер умеет декодировать его в любом месте; отдельный
 * эндпоинт с ffmpeg означал бы ещё один процесс на каждый показ ленты.
 * Кадры снимаются скрытым <video> последовательно: параллельные перемотки
 * одного и того же файла в браузере работают медленнее, чем очередь.
 */

interface Props {
  /** Ссылка на файл записи. */
  src: string
  /** Текущая позиция, сек от начала записи. */
  centerSec: number
  /** Длительность записи, сек — чтобы не просить кадры за концом. */
  duration: number
  /** Щелчок по кадру: перейти на эту секунду. */
  onPick: (sec: number) => void
}

/** Сколько кадров в ленте и с каким шагом (всегда нечётное — центр один). */
const COUNT = 9
const STEP_SEC = 1

/** Размер одного кадра ленты, px. */
const THUMB_W = 96
const THUMB_H = 54

/** Сколько кадров держим в кэше: около минуты записи вокруг текущего места. */
const CACHE_LIMIT = 60

export default function ArchiveFilmstrip({ src, centerSec, duration, onPick }: Props) {
  const { t } = useTranslation()
  // Кадры копим в кэше: при каждом сдвиге на секунду соседние кадры те же,
  // и снимать их заново незачем.
  const cache = useRef<Map<number, string>>(new Map())
  const [thumbs, setThumbs] = useState<Record<number, string>>({})
  const [busy, setBusy] = useState(false)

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

  const key = times.join(',')

  useEffect(() => {
    if (!src || times.length === 0) return
    const missing = times.filter((sec) => !cache.current.has(sec))
    // Всё, что нужно, уже снято — показываем из кэша.
    if (missing.length === 0) {
      const ready: Record<number, string> = {}
      for (const sec of times) {
        const url = cache.current.get(sec)
        if (url) ready[sec] = url
      }
      setThumbs(ready)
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
      setBusy(true)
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
          if (cache.current.size > CACHE_LIMIT) cache.current.clear()
          cache.current.set(sec, canvas.toDataURL('image/jpeg', 0.7))
          const ready: Record<number, string> = {}
          for (const s of times) {
            const url = cache.current.get(s)
            if (url) ready[s] = url
          }
          setThumbs({ ...ready })
        }
      } catch {
        // Лента — подсказка, а не условие работы: не вышло — просто не будет
        // кадров, шаг по кадрам и шкала остаются.
      } finally {
        if (!cancelled) setBusy(false)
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
  }, [src, key, duration])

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
            {!url && busy && (
              <span style={{ fontSize: 9, color: 'rgba(255,255,255,0.4)' }}>…</span>
            )}
          </button>
        )
      })}
    </div>
  )
}

/** Подпись кадра: время от начала записи. */
function fmtOffset(sec: number, duration: number): string {
  const s = Math.max(0, Math.min(Math.round(sec), Math.round(duration)))
  const mm = String(Math.floor(s / 60)).padStart(2, '0')
  const ss = String(s % 60).padStart(2, '0')
  return `${mm}:${ss}`
}
