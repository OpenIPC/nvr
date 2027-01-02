import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2, Play, RefreshCw, Square, Tv } from 'lucide-react'
import { broadcastAPI, type BroadcastState } from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'

interface Props {
  cameraId: string
}

/** Маска ключа, которую присылает сервер вместо самого ключа. */
const KEY_MASK = '*****'

/**
 * Значение поля ключа: маску в поле не показываем — иначе оператор видел бы
 * звёздочки вместо подсказки «ключ сохранён». Пустое поле сервер понимает как
 * «оставить сохранённый ключ».
 */
function keyForInput(key: string): string {
  return key === KEY_MASK ? '' : key
}

/**
 * Трансляция камеры на внешние площадки: YouTube, VK Видео, Rutube и свой
 * RTMP-приёмник.
 *
 * Публикует сервер (ffmpeg берёт поток из go2rtc), поэтому трансляция идёт
 * всю смену, а не пока открыта эта страница: карточка только показывает
 * состояние и даёт кнопки пуска и остановки.
 *
 * Площадка здесь — подсказка с готовым адресом, а не жёсткий список: адрес
 * RTMP редактируемый, и если площадка сменит его, оператору не нужно ждать
 * обновления клиента.
 */
export default function BroadcastPanel({ cameraId }: Props) {
  const { t } = useTranslation()
  const toast = useToast()
  const { can } = usePermissions()
  // Трансляция — действие над камерой, а не просмотр: нужно право управления.
  const canEdit = can('cameras.manage')

  const [state, setState] = useState<BroadcastState | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [platform, setPlatform] = useState('')
  const [server, setServer] = useState('')
  const [key, setKey] = useState('')

  const applyState = useCallback((next: BroadcastState, keepForm = false) => {
    setState(next)
    if (!keepForm) {
      setPlatform(next.platform)
      setServer(next.server)
      setKey(keyForInput(next.key))
    }
  }, [])

  const load = useCallback(async () => {
    try {
      const res = await broadcastAPI.state(cameraId)
      setState(res.data)
      setPlatform((current) => current || res.data.platform)
      setServer((current) => current || res.data.server)
      setKey((current) => current || keyForInput(res.data.key))
      setError(res.data.error || '')
    } catch (e: any) {
      setError(e?.response?.data?.error || t('broadcastPanel.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [cameraId, t])

  // Форма привязана к камере: при переходе к другой камере её надо заполнить
  // заново, иначе оператор увидел бы площадку предыдущей.
  useEffect(() => {
    setLoading(true)
    setState(null)
    setPlatform('')
    setServer('')
    setKey('')
    setError('')
    void load()
  }, [load])

  // Пока трансляция идёт, состояние перечитывается: ffmpeg может упасть
  // (площадка отклонила ключ, пропала сеть), и причина должна появиться на
  // экране без ручного «Обновить».
  useEffect(() => {
    if (!state?.running) return
    const timer = window.setInterval(() => void load(), 5000)
    return () => window.clearInterval(timer)
  }, [state?.running, load])

  const platforms = state?.platforms ?? []
  const current = useMemo(
    () => platforms.find((p) => p.id === platform) ?? null,
    [platforms, platform],
  )

  const choosePlatform = (id: string) => {
    setPlatform(id)
    // Адрес подставляем только если оператор не ввёл свой: правка адреса для
    // выбранной площадки не должна затираться при переключении туда-сюда.
    const next = platforms.find((p) => p.id === id)
    const prevDefault = platforms.find((p) => p.id === platform)?.server ?? ''
    if (next && (server === '' || server === prevDefault)) {
      setServer(next.server)
    }
  }

  const start = async () => {
    setBusy(true)
    setError('')
    try {
      const res = await broadcastAPI.start(cameraId, {
        platform,
        server,
        key,
      })
      applyState(res.data)
      toast.success(t('broadcastPanel.startedToast'))
    } catch (e: any) {
      const data = e?.response?.data
      const message = data?.error || t('broadcastPanel.startFailed')
      setError(message)
      if (data?.state) applyState(data.state as BroadcastState)
      toast.error(message)
    } finally {
      setBusy(false)
    }
  }

  const stop = async () => {
    setBusy(true)
    setError('')
    try {
      const res = await broadcastAPI.stop(cameraId)
      applyState(res.data)
      toast.success(t('broadcastPanel.stoppedToast'))
    } catch (e: any) {
      const message = e?.response?.data?.error || t('broadcastPanel.stopFailed')
      setError(message)
      toast.error(message)
    } finally {
      setBusy(false)
    }
  }

  if (loading) {
    return (
      <div className="card" style={{ padding: 20, display: 'flex', gap: 8, alignItems: 'center' }}>
        <Loader2 size={16} className="spin" />
        {t('broadcastPanel.loading')}
      </div>
    )
  }

  const running = !!state?.running

  return (
    <div className="card" style={{ padding: 20 }}>
      <h3
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          marginTop: 0,
          marginBottom: 8,
          fontSize: 15,
        }}
      >
        <Tv size={18} style={{ color: running ? 'var(--success)' : 'var(--accent)' }} />
        {t('broadcastPanel.title')}
      </h3>
      <p style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 0, marginBottom: 14 }}>
        {t('broadcastPanel.hint')}
      </p>

      <div style={{ fontSize: 13, marginBottom: 14 }}>
        <span style={{ color: 'var(--text-secondary)' }}>
          {running ? t('broadcastPanel.running') : t('broadcastPanel.stopped')}
        </span>
        {running && state?.started_at && (
          <>
            {' · '}
            <span style={{ color: 'var(--success)' }}>
              {t('broadcastPanel.runningSince', {
                time: new Date(state.started_at).toLocaleTimeString(),
              })}
            </span>
          </>
        )}
      </div>

      <div style={{ display: 'grid', gap: 10, marginBottom: 14, maxWidth: 560 }}>
        <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--text-secondary)' }}>{t('broadcastPanel.platform')}</span>
          <select
            className="input"
            value={platform}
            onChange={(e) => choosePlatform(e.target.value)}
            disabled={!canEdit || busy}
          >
            {platforms.map((p) => (
              <option key={p.id} value={p.id}>
                {p.title}
              </option>
            ))}
          </select>
        </label>

        <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--text-secondary)' }}>{t('broadcastPanel.server')}</span>
          <input
            className="input"
            value={server}
            onChange={(e) => setServer(e.target.value)}
            placeholder="rtmp://…"
            spellCheck={false}
            autoComplete="off"
            style={{ fontFamily: 'monospace' }}
            disabled={!canEdit || busy}
          />
        </label>

        <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--text-secondary)' }}>{t('broadcastPanel.key')}</span>
          <input
            className="input"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder={
              state?.key
                ? t('broadcastPanel.keySaved')
                : t('broadcastPanel.keyPlaceholder')
            }
            spellCheck={false}
            autoComplete="off"
            style={{ fontFamily: 'monospace' }}
            disabled={!canEdit || busy}
          />
        </label>

        {current?.hint && (
          <div style={{ fontSize: 12, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
            {current.hint}
          </div>
        )}
      </div>

      {!canEdit && (
        <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 12 }}>
          {t('broadcastPanel.editOnly')}
        </div>
      )}

      {(error || state?.error) && (
        <div style={{ fontSize: 12, color: 'var(--danger, #d33)', marginBottom: 12 }}>
          {error || state?.error}
        </div>
      )}

      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
        {running ? (
          <button className="btn btn-outline btn-sm" disabled={busy || !canEdit} onClick={() => void stop()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Square size={14} />}
            {t('broadcastPanel.stop')}
          </button>
        ) : (
          <button className="btn btn-primary btn-sm" disabled={busy || !canEdit} onClick={() => void start()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Play size={14} />}
            {t('broadcastPanel.start')}
          </button>
        )}
        {/* Пока трансляция идёт, кнопка пуска становится «применить»: так
            оператор может сменить площадку или ключ без остановки вручную. */}
        {running && (
          <button className="btn btn-primary btn-sm" disabled={busy || !canEdit} onClick={() => void start()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Play size={14} />}
            {t('broadcastPanel.restart')}
          </button>
        )}
        <button className="btn btn-outline btn-sm" disabled={busy} onClick={() => void load()}>
          <RefreshCw size={14} />
          {t('broadcastPanel.refresh')}
        </button>
      </div>
    </div>
  )
}
