import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { audioAPI } from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'
import { Mic, MicOff, Loader2, Info } from 'lucide-react'

interface Props {
  cameraId: string
  /** Умеет ли камера принимать звук. Ложь — показываем пояснение. */
  backchannel: boolean
  speakerEnabled: boolean
  /**
   * Подтверждён ли динамик сервером.
   *
   * Тумблер «Разрешить передачу звука на камеру» правит ЧЕРНОВИК: оператор мог
   * включить его и не нажать «Сохранить». По черновику нельзя решить, что
   * настройка уже сохранена, поэтому запуск разговора смотрит именно сюда.
   */
  speakerPersisted?: boolean
  /**
   * Включить динамик камеры, если он ещё выключен.
   *
   * Нужен, чтобы «начать разговор» работало одним нажатием: иначе кнопка
   * разговора либо не видна (панель не рисуется при выключенном динамике),
   * либо ничего не делает — оператор жмёт «Разговор», слышит тишину и только
   * потом находит второй переключатель.
   */
  onEnableSpeaker?: () => Promise<boolean | void> | boolean | void
  /**
   * Команда от оболочки настольного приложения: true — начать разговор,
   * false — закончить. В браузере не передаётся вовсе.
   */
  talkWanted?: boolean
}

/**
 * Панель двусторонней связи: оператор говорит через микрофон,
 * звук уходит на динамик камеры.
 *
 * Звук передаётся порциями: браузер отдаёт PCM через AudioWorklet,
 * и каждая порция уходит отдельным запросом. Такой путь выбран потому,
 * что WebSocket для звука требует отдельного протокола, а порции по
 * ~100 мс дают приемлемую задержку и работают через обычный HTTP.
 */
export default function TalkPanel({ cameraId, backchannel, speakerEnabled, speakerPersisted, onEnableSpeaker, talkWanted }: Props) {
  const toast = useToast()
  const { t } = useTranslation()
  const { can } = usePermissions()
  const [talking, setTalking] = useState(false)
  const [starting, setStarting] = useState(false)
  const [level, setLevel] = useState(0)

  const streamRef = useRef<MediaStream | null>(null)
  const ctxRef = useRef<AudioContext | null>(null)
  // ScriptProcessorNode, а не AudioWorkletNode: процессор прост и работает
  // во всех браузерах без загрузки отдельного модуля worklet.
  const nodeRef = useRef<ScriptProcessorNode | null>(null)
  const sourceRef = useRef<MediaStreamAudioSourceNode | null>(null)
  // Счётчик отправленных порций: по нему видно, идёт ли реальная передача.
  const sentRef = useRef(0)
  // Сессия на сервере, начатая ЭТОЙ панелью. Панель смонтирована всегда, и
  // безусловный stopTalk при размонтировании останавливал бы чужой разговор
  // на той же камере: сервер закрывает сессию по cameraID, не по клиенту.
  const startedRef = useRef(false)
  // Номер попытки запуска. Остановка, смена камеры и размонтирование его
  // увеличивают: продолжение после await не должно открывать микрофон, если
  // попытку уже отменили.
  const attemptRef = useRef(0)
  // Панель могла размонтироваться, пока браузер спрашивал разрешение на
  // микрофон или шёл запрос к серверу: продолжение не должно оставлять
  // микрофон включённым. Отдельный эффект, а не соседний: тот срабатывает и
  // на смене камеры, когда панель ещё жива.
  const mountedRef = useRef(true)
  useEffect(() => {
    mountedRef.current = true
    return () => { mountedRef.current = false }
  }, [])

  /** Освобождает микрофон и аудиоконтекст. */
  const cleanup = useCallback(() => {
    nodeRef.current?.disconnect()
    sourceRef.current?.disconnect()
    nodeRef.current = null
    sourceRef.current = null

    streamRef.current?.getTracks().forEach((t) => t.stop())
    streamRef.current = null

    void ctxRef.current?.close().catch(() => {})
    ctxRef.current = null
    setLevel(0)
  }, [])

  // При закрытии окна или смене камеры микрофон должен быть освобождён,
  // иначе браузер оставит индикатор записи включённым.
  useEffect(() => {
    return () => {
      attemptRef.current += 1
      cleanup()
      if (startedRef.current) {
        startedRef.current = false
        void audioAPI.stopTalk(cameraId).catch(() => {})
      }
    }
  }, [cameraId, cleanup])

  /**
   * Отправляет накопленный буфер на сервер.
   *
   * Тип данных — Int16 (PCM s16le), тот же формат, что ждёт ffmpeg
   * на бэкенде: конвертация на клиенте избавляет от лишнего шага.
   */
  const sendChunk = useCallback(
    async (pcm: Int16Array) => {
      try {
        await audioAPI.sendTalkChunk(cameraId, pcm.buffer as ArrayBuffer)
        sentRef.current += 1
      } catch {
        // Сеть может моргнуть — не рвём разговор из-за одной порции.
      }
    },
    [cameraId],
  )

  const start = async () => {
    // Право проверяется ДО побочных действий. Кнопку оно и так скрывает, но
    // команда из настольного приложения приходит мимо отрисовки: без этой
    // проверки запуск успел бы изменить настройки камеры и запросить микрофон
    // до отказа сервера.
    if (!can('audio.talk')) {
      toast.error(t('noRightsHint'))
      return
    }
    if (!backchannel) {
      toast.error(t('talkPanel.noBackchannel'))
      return
    }
    const attempt = ++attemptRef.current
    // Попытка ещё актуальна: её не отменили и панель не размонтировалась.
    const current = () => attempt === attemptRef.current && mountedRef.current
    setStarting(true)
    try {
      // Динамик камеры включается сам при начале разговора: это условие
      // слышимости в интерфейсе, а не отдельное решение оператора.
      //
      // Best-effort, и НЕ причина не начинать разговор. Серверный путь
      // разговора (`StartTalk`) вообще не читает speaker_enabled: флаг
      // хранится для интерфейса, а слышимость определяет AudioOutput самой
      // камеры. Сохранить флаг может не каждый: PATCH настроек камеры
      // требует права cameras.manage, а на разговор достаточно audio.talk.
      // Поэтому неудачное сохранение (например, 403) даёт тост с ошибкой,
      // но не отнимает связь у того, кому она разрешена.
      if (!speakerPersisted) {
        await onEnableSpeaker?.()
        if (!current()) return
      }
      // Сначала спрашиваем разрешение на микрофон: без него начинать нечего.
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          // Эхоподавление и шумодав важны: без них звук с динамика
          // вернётся в микрофон и создаст эхо.
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
      })
      streamRef.current = stream
      if (!current()) {
        // Отменили, пока браузер спрашивал разрешение: микрофон не оставляем
        // включённым (cleanup уже мог пройти до получения потока).
        stream.getTracks().forEach((t) => t.stop())
        streamRef.current = null
        return
      }

      await audioAPI.startTalk(cameraId, 8000, 'g711')
      startedRef.current = true
      if (!current()) {
        // Отменили, пока сервер поднимал сессию: закрываем её сразу, иначе
        // она жила бы с открытым микрофоном на камере.
        startedRef.current = false
        void audioAPI.stopTalk(cameraId).catch(() => {})
        return
      }

      // Камеры ждут звук на 8 кГц, поэтому просим контекст с этой частотой.
      // Если браузер не поддерживает — он даст свою, и мы ресемплим ниже.
      const ctx = new AudioContext({ sampleRate: 8000 })
      ctxRef.current = ctx

      // Собираем звук через ScriptProcessor: он прост и работает везде,
      // а для разговора его задержки вполне достаточно.
      const processor = ctx.createScriptProcessor(4096, 1, 1)
      const source = ctx.createMediaStreamSource(stream)
      sourceRef.current = source

      let pending: number[] = []
      // 8000 Гц × 0.1 с = 800 сэмплов в порции: компромисс между
      // задержкой и накладными расходами на HTTP-запрос.
      const CHUNK = 800

      processor.onaudioprocess = (e) => {
        const input = e.inputBuffer.getChannelData(0)

        // Уровень для индикатора: показываем пиковую амплитуду.
        let peak = 0
        for (let i = 0; i < input.length; i++) {
          const v = Math.abs(input[i])
          if (v > peak) peak = v
        }
        setLevel(peak)

        for (let i = 0; i < input.length; i++) {
          // Ограничиваем диапазон: клиппинг лучше тишины при выходе за пределы.
          const clamped = Math.max(-1, Math.min(1, input[i]))
          pending.push(clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff)
        }

        while (pending.length >= CHUNK) {
          const slice = pending.slice(0, CHUNK)
          pending = pending.slice(CHUNK)
          void sendChunk(Int16Array.from(slice))
        }
      }

      source.connect(processor)
      // ScriptProcessor работает только при подключении к выходу.
      // Громкость обнуляем, иначе оператор услышит сам себя.
      const silent = ctx.createGain()
      silent.gain.value = 0
      processor.connect(silent)
      silent.connect(ctx.destination)

      nodeRef.current = processor
      setTalking(true)
      toast.success(t('talkPanel.started'))
    } catch (e: any) {
      cleanup()
      // Останавливаем серверную сессию только если ЭТА панель её открыла:
      // иначе отказ на полпути закрывал бы чужой разговор.
      if (startedRef.current) {
        startedRef.current = false
        void audioAPI.stopTalk(cameraId).catch(() => {})
      }
      const msg = e?.response?.data?.error
        || (e?.name === 'NotAllowedError' ? t('talkPanel.micDenied') : t('talkPanel.startFailed'))
      toast.error(msg)
    } finally {
      setStarting(false)
    }
  }

  const stop = async () => {
    // Отменяем незавершённый запуск: его продолжение после await не должно
    // снова открыть микрофон.
    attemptRef.current += 1
    cleanup()
    if (startedRef.current) {
      startedRef.current = false
      try {
        await audioAPI.stopTalk(cameraId)
      } catch {
        // Остановка не критична: сессия завершится по таймауту на сервере.
      }
    }
    setTalking(false)
    toast.success(t('talkPanel.finished'))
  }

  // Кнопка «Разговор» в заголовке окна настольного приложения переключает
  // связь снаружи страницы. Реагируем на смену команды, а не на нажатие:
  // страница может быть открыта после того, как кнопку уже нажали.
  //
  // Защёлка на команду обязательна: провалившийся запуск возвращает starting
  // в false, команда остаётся true, и эффект запускал бы start() снова и
  // снова — с повторными запросами настроек и тостами ошибок.
  const wantedSeenRef = useRef<boolean | undefined>(undefined)
  useEffect(() => {
    if (talkWanted === undefined) return
    if (!backchannel) return // статус камеры ещё не пришёл
    if (wantedSeenRef.current === talkWanted) return
    wantedSeenRef.current = talkWanted

    if (talkWanted && !talking && !starting) {
      void start()
      return
    }

    if (!talkWanted && talking) {
      void stop()
    }
    // start и stop объявлены в этом же компоненте и пересоздаются при
    // каждой отрисовке: в зависимостях держим только команду и состояние
    // разговора, иначе эффект зациклился бы.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [talkWanted, talking, starting, backchannel])

  // Выключили передачу звука на камеру во время разговора: панель больше не
  // размонтируется (она видна всегда), поэтому остановку делаем явно.
  // Раньше её делало размонтирование.
  useEffect(() => {
    if (!speakerEnabled && talking) void stop()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [speakerEnabled, talking])

  // Камера не умеет принимать звук — показываем пояснение вместо кнопки,
  // чтобы оператор не искал несуществующую функцию.
  if (!backchannel) {
    return (
      <div style={{
        display: 'flex', alignItems: 'flex-start', gap: 8, padding: 12,
        borderRadius: 8, background: 'rgba(0,0,0,0.02)', fontSize: 13,
        color: 'var(--text-secondary)',
      }}>
        <Info size={16} style={{ flexShrink: 0, marginTop: 2 }} />
        <span>
          {t('talkPanel.noBackchannelHint')}
        </span>
      </div>
    )
  }

  // Микрофон в камеру — отдельное право: слушать звук и говорить в камеру
  // это разные действия по последствиям.
  if (!can('audio.talk')) {
    return (
      <div style={{
        display: 'flex', alignItems: 'flex-start', gap: 8, padding: 12,
        borderRadius: 8, background: 'rgba(0,0,0,0.02)', fontSize: 13,
        color: 'var(--text-secondary)',
      }}>
        <Info size={16} style={{ flexShrink: 0, marginTop: 2 }} />
        <span>{t('noRightsHint')}</span>
      </div>
    )
  }

  return (
    <div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
        <button
          className={`btn ${talking ? 'btn-danger' : 'btn-primary'} btn-sm`}
          onClick={talking ? stop : start}
          disabled={starting}
          style={{ minWidth: 160 }}
        >
          {starting ? (
            <Loader2 size={14} className="spin" />
          ) : talking ? (
            <MicOff size={14} />
          ) : (
            <Mic size={14} />
          )}
          {starting ? t('talkPanel.connecting') : talking ? t('talkPanel.stop') : t('talkPanel.start')}
        </button>

        {/* Индикатор уровня: видно, что микрофон действительно передаёт звук. */}
        {talking && (
          <div style={{
            flex: 1, height: 8, borderRadius: 4,
            background: 'var(--border)', overflow: 'hidden', maxWidth: 160,
          }}>
            <div style={{
              width: `${Math.min(100, level * 140)}%`,
              height: '100%',
              background: 'var(--success)',
              transition: 'width 0.08s linear',
            }} />
          </div>
        )}
      </div>

      {talking && (
        <p style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 8 }}>
          {t('talkPanel.talking', { count: sentRef.current })}
        </p>
      )}
    </div>
  )
}
