import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  discoveryAPI,
  type DiscoveryServer,
  type DiscoveryStatus,
} from '../api/client'
import { Radar, RefreshCw, Loader2, CheckCircle2, XCircle, Info } from 'lucide-react'

/**
 * Обнаружение сервера в локальной сети.
 *
 * Зачем это в интерфейсе. Клиенту не нужно вводить адрес сервера — он
 * находит его сам по mDNS. Но когда клиент сервер «не видит», проверить это
 * со стороны сервера было нечем: то ли объявление не поднялось, то ли
 * multicast в сети закрыт, то ли клиент ищет другое имя службы.
 *
 * Здесь видно состояние объявления и есть кнопка самопроверки: сервер
 * слушает сеть три секунды и показывает, кого нашёл. Если себя не нашёл —
 * дело в сети, а не в клиенте.
 */
export default function DiscoveryPanel() {
  const { t } = useTranslation()
  const [status, setStatus] = useState<DiscoveryStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [probing, setProbing] = useState(false)
  const [found, setFound] = useState<DiscoveryServer[] | null>(null)
  const [probeError, setProbeError] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await discoveryAPI.status()
      setStatus(res.data)
      setFailed(false)
    } catch {
      setFailed(true)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const probe = async () => {
    setProbing(true)
    setProbeError(null)
    try {
      const res = await discoveryAPI.probe()
      setFound(res.data.servers ?? [])
      setProbeError(res.data.error)
    } catch (err: any) {
      setProbeError(err.response?.data?.error || t('serverPage.discoveryProbeFailed'))
    } finally {
      setProbing(false)
    }
  }

  const cardStyle: React.CSSProperties = {
    background: 'var(--card-bg, #1a1d23)',
    border: '1px solid var(--border, #2a2d35)',
    borderRadius: 12,
    padding: 20,
    marginBottom: 16,
  }
  const hintStyle: React.CSSProperties = {
    fontSize: 12,
    color: 'var(--text-secondary, #9aa0aa)',
    marginTop: 6,
    lineHeight: 1.5,
  }

  return (
    <div style={cardStyle}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, marginBottom: 12 }}>
        <Radar size={20} />
        <h2 style={{ margin: 0, fontSize: 17 }}>{t('serverPage.discoveryTitle')}</h2>
        {/* Точка состояния: объявление либо опубликовано, либо нет — это
            первое, что смотрит администратор. */}
        {status && (
          <span
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              fontSize: 13,
              color: status.running ? 'var(--success, #22c55e)' : 'var(--text-secondary, #9aa0aa)',
            }}
          >
            {status.running ? <CheckCircle2 size={15} /> : <XCircle size={15} />}
            {status.running
              ? t('serverPage.discoveryRunning')
              : t('serverPage.discoveryStopped')}
          </span>
        )}
        <button
          className="btn btn-outline btn-sm"
          onClick={() => void load()}
          disabled={loading}
          style={{ marginLeft: 'auto', display: 'flex', alignItems: 'center', gap: 6 }}
        >
          {loading ? <Loader2 size={14} className="spin" /> : <RefreshCw size={14} />}
          {t('serverPage.discoveryRefresh')}
        </button>
      </div>

      <p style={{ ...hintStyle, marginTop: 0 }}>{t('serverPage.discoveryHint')}</p>

      {failed && (
        <div style={{ ...hintStyle, display: 'flex', alignItems: 'center', gap: 6 }}>
          <Info size={13} />
          {t('serverPage.discoveryUnavailable')}
        </div>
      )}

      {status && (
        <div style={{ fontSize: 13, lineHeight: 1.8 }}>
          <div>
            <span style={{ color: 'var(--text-secondary, #9aa0aa)' }}>
              {t('serverPage.discoveryName')}:
            </span>{' '}
            <strong>{status.instance}</strong>
          </div>
          <div>
            <span style={{ color: 'var(--text-secondary, #9aa0aa)' }}>
              {t('serverPage.discoveryAddress')}:
            </span>{' '}
            <code>
              {status.host}:{status.port}
              {status.api_path}
            </code>
          </div>
          {status.error && (
            <div style={{ color: 'var(--danger)', marginTop: 6 }}>{status.error}</div>
          )}
        </div>
      )}

      <button
        className="btn btn-outline btn-sm"
        onClick={() => void probe()}
        disabled={probing}
        style={{ marginTop: 14, display: 'flex', alignItems: 'center', gap: 6 }}
      >
        {probing ? <Loader2 size={14} className="spin" /> : <Radar size={14} />}
        {probing ? t('serverPage.discoveryProbing') : t('serverPage.discoveryProbe')}
      </button>

      {probeError && (
        <div style={{ ...hintStyle, color: 'var(--danger)' }}>{probeError}</div>
      )}

      {found && (
        <div style={{ marginTop: 10, fontSize: 13 }}>
          {found.length === 0 ? (
            <div style={{ ...hintStyle, marginTop: 0 }}>
              {t('serverPage.discoveryNothing')}
            </div>
          ) : (
            <div style={{ display: 'grid', gap: 6 }}>
              {found.map((s) => (
                <div
                  key={s.instance + s.host}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 8,
                    border: '1px solid var(--border, #2a2d35)',
                  }}
                >
                  <div style={{ fontWeight: 600 }}>{s.instance}</div>
                  <div style={{ ...hintStyle, marginTop: 2 }}>
                    {s.addresses.join(', ') || s.host}:{s.port}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
