import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Building2, Copy, Loader2, Play, RefreshCw, Square, Users } from 'lucide-react'
import { cityGatewayAPI, type CityCameraState } from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'

interface Props {
  cameraId: string
}

/**
 * Раздача камеры в городскую систему видеонаблюдения (ГИС «ЕЦХД» Москвы,
 * ГМЦ Санкт-Петербурга).
 *
 * Здесь не «трансляция»: центр сам забирает поток по RTSP с нашего публичного
 * адреса и порта 9785, а шлюз пускает его только с адресов из белого списка и
 * только с верным паролем. Задача карточки — включить камеру в раздачу,
 * выбрать профиль потока (ЕЦХД просит H.264 Baseline не меньше 720p, 15 к/с,
 * 1 Мбит/с), видеть, забирает ли кто-то поток, и выдать оператору готовый
 * текст для формы подключения.
 */
export default function CityPanel({ cameraId }: Props) {
  const { t } = useTranslation()
  const toast = useToast()
  const { can } = usePermissions()
  const canEdit = can('cameras.manage')

  const [state, setState] = useState<CityCameraState | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [mode, setMode] = useState('transcode')
  const [profile, setProfile] = useState('')

  const apply = useCallback((next: CityCameraState) => {
    setState(next)
    setMode(next.mode || 'transcode')
    setProfile(next.profile || (next.profiles && next.profiles[0]?.id) || '')
  }, [])

  const load = useCallback(async () => {
    try {
      const res = await cityGatewayAPI.camera(cameraId)
      apply(res.data)
      setError(res.data.error || '')
    } catch (e: any) {
      setError(e?.response?.data?.error || t('cityPanel.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [cameraId, t, apply])

  useEffect(() => {
    setLoading(true)
    setState(null)
    setError('')
    void load()
  }, [load])

  // Пока поток идёт, состояние перечитывается: ffmpeg мог упасть, а читатель
  // мог подключиться или отключиться — это должно быть видно без «Обновить».
  useEffect(() => {
    if (!state?.running) return
    const timer = window.setInterval(() => void load(), 5000)
    return () => window.clearInterval(timer)
  }, [state?.running, load])

  const start = async () => {
    setBusy(true)
    setError('')
    try {
      const res = await cityGatewayAPI.cameraStart(cameraId, { mode, profile })
      apply(res.data)
      toast.success(t('cityPanel.startedToast'))
    } catch (e: any) {
      const data = e?.response?.data
      const message = data?.error || t('cityPanel.startFailed')
      setError(message)
      if (data?.state) apply(data.state as CityCameraState)
      toast.error(message)
    } finally {
      setBusy(false)
    }
  }

  const stop = async () => {
    setBusy(true)
    setError('')
    try {
      const res = await cityGatewayAPI.cameraStop(cameraId)
      apply(res.data)
      toast.success(t('cityPanel.stoppedToast'))
    } catch (e: any) {
      const message = e?.response?.data?.error || t('cityPanel.stopFailed')
      setError(message)
      toast.error(message)
    } finally {
      setBusy(false)
    }
  }

  const copyFormText = async () => {
    if (!state?.form_text) return
    try {
      await navigator.clipboard.writeText(state.form_text)
      toast.success(t('cityPanel.copiedToast'))
    } catch {
      toast.error(t('cityPanel.copyFailed'))
    }
  }

  if (loading) {
    return (
      <div className="card" style={{ padding: 20, display: 'flex', gap: 8, alignItems: 'center' }}>
        <Loader2 size={16} className="spin" />
        {t('cityPanel.loading')}
      </div>
    )
  }

  const running = !!state?.running
  const readers = state?.readers ?? 0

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
        <Building2 size={18} style={{ color: running ? 'var(--success)' : 'var(--accent)' }} />
        {t('cityPanel.title')}
      </h3>
      <p style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 0, marginBottom: 14 }}>
        {t('cityPanel.hint')}
      </p>

      {/* Шлюз не настроен — включать камеру бессмысленно: центр получит отказ.
          Показываем это сразу, а не после нажатия «Включить». */}
      {state && (!state.gateway_enabled || !state.has_password || state.allow_empty) && (
        <div
          style={{
            fontSize: 13,
            marginBottom: 14,
            padding: '10px 12px',
            borderRadius: 8,
            background: 'var(--warning-bg, rgba(240,180,40,.12))',
            color: 'var(--warning, #b8860b)',
            lineHeight: 1.5,
          }}
        >
          {t('cityPanel.gatewayNotReady')}
        </div>
      )}

      <div style={{ fontSize: 13, marginBottom: 14 }}>
        <span style={{ color: 'var(--text-secondary)' }}>
          {running ? t('cityPanel.running') : t('cityPanel.stopped')}
        </span>
        {running && state?.started_at && (
          <>
            {' · '}
            <span style={{ color: 'var(--success)' }}>
              {t('cityPanel.runningSince', {
                time: new Date(state.started_at).toLocaleTimeString(),
              })}
            </span>
          </>
        )}
      </div>

      {running && (
        <div style={{ fontSize: 13, marginBottom: 14, display: 'flex', alignItems: 'center', gap: 8 }}>
          <Users size={14} style={{ color: readers > 0 ? 'var(--success)' : 'var(--text-secondary)' }} />
          {readers > 0 ? (
            <span style={{ color: 'var(--success)' }}>
              {t('cityPanel.readersNow', { count: readers })}
              {state?.reader_addrs?.length ? ` (${state.reader_addrs.join(', ')})` : ''}
            </span>
          ) : (
            <span style={{ color: 'var(--text-secondary)' }}>{t('cityPanel.noReaders')}</span>
          )}
        </div>
      )}

      {!canEdit && (
        <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 12 }}>
          {t('cityPanel.editOnly')}
        </div>
      )}

      <div style={{ display: 'grid', gap: 10, marginBottom: 14, maxWidth: 560 }}>
        <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--text-secondary)' }}>{t('cityPanel.mode')}</span>
          <select
            className="input"
            value={mode}
            onChange={(e) => setMode(e.target.value)}
            disabled={!canEdit || busy}
          >
            <option value="transcode">{t('cityPanel.modeTranscode')}</option>
            <option value="copy">{t('cityPanel.modeCopy')}</option>
          </select>
        </label>

        <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
          <span style={{ color: 'var(--text-secondary)' }}>{t('cityPanel.profile')}</span>
          <select
            className="input"
            value={profile}
            onChange={(e) => setProfile(e.target.value)}
            disabled={!canEdit || busy || mode === 'copy'}
          >
            {(state?.profiles || []).map((p) => (
              <option key={p.id} value={p.id}>
                {p.title}
              </option>
            ))}
          </select>
        </label>

        <div style={{ fontSize: 12, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
          {mode === 'copy' ? t('cityPanel.modeCopyHint') : t('cityPanel.modeTranscodeHint')}
        </div>
      </div>

      {(error || state?.error) && (
        <div style={{ fontSize: 12, color: 'var(--danger, #d33)', marginBottom: 12 }}>
          {error || state?.error}
        </div>
      )}

      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginBottom: state?.url ? 16 : 0 }}>
        {running ? (
          <button className="btn btn-outline btn-sm" disabled={busy || !canEdit} onClick={() => void stop()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Square size={14} />}
            {t('cityPanel.stop')}
          </button>
        ) : (
          <button className="btn btn-primary btn-sm" disabled={busy || !canEdit} onClick={() => void start()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Play size={14} />}
            {t('cityPanel.start')}
          </button>
        )}
        {/* Пока поток идёт, «Начать» превращается в «применить»: так оператор
            меняет профиль без ручной остановки. */}
        {running && (
          <button className="btn btn-primary btn-sm" disabled={busy || !canEdit} onClick={() => void start()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Play size={14} />}
            {t('cityPanel.restart')}
          </button>
        )}
        <button className="btn btn-outline btn-sm" disabled={busy} onClick={() => void load()}>
          <RefreshCw size={14} />
          {t('cityPanel.refresh')}
        </button>
      </div>

      {state?.url && (
        <div style={{ borderTop: '1px solid var(--border, #2a2a2a)', paddingTop: 14 }}>
          <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 6 }}>
            {t('cityPanel.urlLabel')}
          </div>
          <div
            style={{
              fontFamily: 'monospace',
              fontSize: 12,
              wordBreak: 'break-all',
              marginBottom: 12,
            }}
          >
            {state.url}
          </div>
          {state.form_text && (
            <>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 6 }}>
                {t('cityPanel.formLabel')}
              </div>
              <pre
                style={{
                  fontSize: 12,
                  lineHeight: 1.5,
                  margin: 0,
                  padding: 12,
                  borderRadius: 8,
                  background: 'var(--bg-secondary, rgba(255,255,255,.04))',
                  whiteSpace: 'pre-wrap',
                }}
              >
                {state.form_text}
              </pre>
              <button
                className="btn btn-outline btn-sm"
                style={{ marginTop: 10 }}
                onClick={() => void copyFormText()}
              >
                <Copy size={14} />
                {t('cityPanel.copyForm')}
              </button>
            </>
          )}
        </div>
      )}
    </div>
  )
}
