import { useEffect, useRef, useState } from 'react'
import { authToken } from '../host/hostBridge'

/**
 * Живой поток событий сервера.
 *
 * Зачем. Лента событий и подписи к кадрам приходят не одновременно: подпись
 * считает зрячая модель, и она готова через секунды-десятки секунд после
 * самого события. Если экран загрузил список один раз, он так и останется
 * без описаний — оператор видит их только после перезагрузки приложения.
 *
 * Поток открыт всем клиентам сервера (`GET /api/v1/events/stream`). Здесь он
 * используется как сигнал: «на сервере что-то изменилось» — и экран сам
 * решает, перечитать список или дописать одну подпись.
 *
 * Токен идёт в query: EventSource не умеет передавать заголовок Authorization.
 */
export type LiveEventKind = 'detection' | 'caption' | 'audio' | 'access' | 'stream'

export interface LiveEvent {
  type?: LiveEventKind | string
  event_id?: string
  camera_id?: string
  caption?: string
  [key: string]: unknown
}

export function useLiveEvents(
  onEvent: (event: LiveEvent) => void,
  options: {
    /** Включить/выключить подписку, не размонтируя компонент. */
    enabled?: boolean
    /** Базовый адрес API. По умолчанию — текущий origin. */
    baseUrl?: string
  } = {},
) {
  const { enabled = true, baseUrl = '' } = options
  // Состояние потока: по нему экран показывает, обновляется ли он сам.
  const [connected, setConnected] = useState(false)

  // Обработчик держим в ref: переподключаться при каждом рендере нельзя,
  // иначе поток будет открываться заново на каждое изменение состояния.
  const handlerRef = useRef(onEvent)
  handlerRef.current = onEvent

  useEffect(() => {
    if (!enabled) return
    if (typeof EventSource === 'undefined') return

    const token = authToken()
    if (!token) return

    const url = `${baseUrl}/api/v1/events/stream?jwt=${encodeURIComponent(token)}`
    const source = new EventSource(url)
    source.onopen = () => setConnected(true)
    source.onerror = () => setConnected(false)

    const handle = (message: MessageEvent) => {
      if (!message.data) return
      try {
        const parsed = JSON.parse(message.data) as LiveEvent
        handlerRef.current(parsed)
      } catch {
        // Служебные сообщения (ready) и мусор в потоке пропускаем молча:
        // ломать экран из-за одной строки нельзя.
      }
    }

    // Сервер называет события (`event: detection`), а не пишет безымянные
    // сообщения. Такой поток onmessage не получает вовсе — нужны слушатели
    // по именам. Список тот же, что перечислен в LiveEventKind.
    for (const name of ['detection', 'caption', 'audio', 'access', 'stream']) {
      source.addEventListener(name, handle as EventListener)
    }
    // Безымянные сообщения тоже принимаем: сервер не обязан всегда
    // называть тип, а в теле есть поле type.
    source.onmessage = handle

    // Ошибку не показываем: EventSource переподключается сам, а состояние
    // потока видно в журнале сервера.
    return () => {
      source.close()
      setConnected(false)
    }
  }, [enabled, baseUrl])

  return { connected }
}
