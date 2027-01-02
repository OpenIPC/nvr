import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Building2, Loader2, RefreshCw, Save } from 'lucide-react'
import { cityGatewayAPI, type CityGatewayState } from '../api/client'
import { useToast } from '../context/ToastContext'

/** Маска пароля, которую присылает сервер вместо самого пароля. */
const PASSWORD_MASK = '*****'

/**
 * Настройки городского шлюза: раздача потоков камер в ГИС «ЕЦХД» Москвы и
 * ГМЦ Санкт-Петербурга.
 *
 * Всё, что нужно центру, чтобы забрать поток: наш публичный адрес, порт 9785,
 * логин с паролем и белый список адресов центра (его даёт сам центр — с этих
 * адресов он и будет подключаться). Состав камер включается в карточке камеры,
 * вкладка «Город».
 */
export default function CityGatewaySettingsPanel() {
  const { t } = useTranslation()
  const toast = useToast()

  const [state, setState] = useState<CityGatewayState | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const [enabled, setEnabled] = useState(false)
  const [addr, setAddr] = useState('')
  const [allowText, setAllowText] = useState('')
  const [user, setUser] = useState('city')
  const [password, setPassword] = useState('')

  const apply = useCallback((next: CityGatewayState) => {
    setState(next)
    setEnabled(next.enabled)
    setAddr(next.addr || '')
    setAllowText((next.allow || []).join('\n'))
    setUser(next.user || 'city')
    // Маску в поле пароля не показываем: иначе оператор видел бы звёздочки
    // вместо подсказки «пароль сохранён». Пустое поле сервер понимает как
    // «оставить сохранённый пароль».
    setPassword(next.password === PASSWORD_MASK ? '' : next.password || '')
  }, [])

  const load = useCallback(async () => {
    try {
      const res = await cityGatewayAPI.state()
      apply(res.data)
    } catch (e: any) {
      setError(e?.response?.data?.error || t('cityGatewayPanel.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [t, apply])

  useEffect(() => {
    setLoading(true)
    void load()
  }, [load])

  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const allow = allowText
        .split(/[\n,;]+/)
        .map((v) => v.trim())
        .filter(Boolean)
      const res = await cityGatewayAPI.save({ enabled, addr, allow, user, password })
      apply(res.data)
      toast.success(t('cityGatewayPanel.savedToast'))
    } catch (e: any) {
      const message = e?.response?.data?.error || t('cityGatewayPanel.saveFailed')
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
        {t('cityGatewayPanel.loading')}
      </div>
    )
  }

  return (
    <div style={{ display: 'grid', gap: 16 }}>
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
          <Building2 size={18} style={{ color: enabled ? 'var(--success)' : 'var(--accent)' }} />
          {t('cityGatewayPanel.title')}
        </h3>
        <p style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 0, marginBottom: 16 }}>
          {t('cityGatewayPanel.hint')}
        </p>

        <label
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            fontSize: 13,
            marginBottom: 16,
            cursor: 'pointer',
          }}
        >
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          {t('cityGatewayPanel.enabled')}
        </label>

        <div style={{ display: 'grid', gap: 12, maxWidth: 620 }}>
          <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
            <span style={{ color: 'var(--text-secondary)' }}>{t('cityGatewayPanel.addr')}</span>
            <input
              className="input"
              value={addr}
              onChange={(e) => setAddr(e.target.value)}
              placeholder="203.0.113.7 или nvr.example.ru"
              spellCheck={false}
              autoComplete="off"
              style={{ fontFamily: 'monospace' }}
            />
            <span style={{ color: 'var(--text-secondary)', lineHeight: 1.5 }}>
              {t('cityGatewayPanel.addrHint', { port: state?.port ?? 9785 })}
            </span>
          </label>

          <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
            <span style={{ color: 'var(--text-secondary)' }}>{t('cityGatewayPanel.allow')}</span>
            <textarea
              className="input"
              value={allowText}
              onChange={(e) => setAllowText(e.target.value)}
              placeholder={'10.20.30.0/24\n203.0.113.7'}
              rows={4}
              spellCheck={false}
              style={{ fontFamily: 'monospace', resize: 'vertical' }}
            />
            <span style={{ color: 'var(--text-secondary)', lineHeight: 1.5 }}>
              {t('cityGatewayPanel.allowHint')}
            </span>
          </label>

          <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
            <span style={{ color: 'var(--text-secondary)' }}>{t('cityGatewayPanel.user')}</span>
            <input
              className="input"
              value={user}
              onChange={(e) => setUser(e.target.value)}
              spellCheck={false}
              autoComplete="off"
              style={{ fontFamily: 'monospace' }}
            />
          </label>

          <label style={{ display: 'grid', gap: 4, fontSize: 12 }}>
            <span style={{ color: 'var(--text-secondary)' }}>{t('cityGatewayPanel.password')}</span>
            <input
              className="input"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={
                state?.has_password
                  ? t('cityGatewayPanel.passwordSaved')
                  : t('cityGatewayPanel.passwordPlaceholder')
              }
              spellCheck={false}
              autoComplete="new-password"
              style={{ fontFamily: 'monospace' }}
            />
            <span style={{ color: 'var(--text-secondary)', lineHeight: 1.5 }}>
              {t('cityGatewayPanel.passwordHint')}
            </span>
          </label>
        </div>

        {error && (
          <div style={{ fontSize: 12, color: 'var(--danger, #d33)', marginTop: 12 }}>{error}</div>
        )}

        <div style={{ display: 'flex', gap: 8, marginTop: 16 }}>
          <button className="btn btn-primary btn-sm" disabled={busy} onClick={() => void save()}>
            {busy ? <Loader2 size={14} className="spin" /> : <Save size={14} />}
            {t('cityGatewayPanel.save')}
          </button>
          <button className="btn btn-outline btn-sm" disabled={busy} onClick={() => void load()}>
            <RefreshCw size={14} />
            {t('cityGatewayPanel.refresh')}
          </button>
        </div>
      </div>

      <div className="card" style={{ padding: 20 }}>
        <h3 style={{ marginTop: 0, marginBottom: 10, fontSize: 15 }}>
          {t('cityGatewayPanel.camerasTitle')}
        </h3>
        {state && state.cameras.length > 0 ? (
          <table style={{ width: '100%', fontSize: 13, borderCollapse: 'collapse' }}>
            <thead>
              <tr style={{ color: 'var(--text-secondary)', textAlign: 'left' }}>
                <th style={{ padding: '6px 8px', fontWeight: 500 }}>{t('cityGatewayPanel.colCamera')}</th>
                <th style={{ padding: '6px 8px', fontWeight: 500 }}>{t('cityGatewayPanel.colState')}</th>
                <th style={{ padding: '6px 8px', fontWeight: 500 }}>{t('cityGatewayPanel.colReaders')}</th>
              </tr>
            </thead>
            <tbody>
              {state.cameras.map((cam) => (
                <tr key={cam.camera_id} style={{ borderTop: '1px solid var(--border, #2a2a2a)' }}>
                  <td style={{ padding: '6px 8px' }}>{cam.name || cam.camera_id.slice(0, 8)}</td>
                  <td style={{ padding: '6px 8px', color: cam.running ? 'var(--success)' : 'var(--danger, #d33)' }}>
                    {cam.running
                      ? t('cityGatewayPanel.stateRunning')
                      : cam.error || t('cityGatewayPanel.stateStopped')}
                  </td>
                  <td style={{ padding: '6px 8px' }}>
                    {cam.readers > 0 ? `${cam.readers}` : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
            {t('cityGatewayPanel.camerasEmpty')}
          </div>
        )}
      </div>

      <div className="card" style={{ padding: 20 }}>
        <h3 style={{ marginTop: 0, marginBottom: 10, fontSize: 15 }}>
          {t('cityGatewayPanel.journalTitle')}
        </h3>
        {state && state.journal.length > 0 ? (
          <div style={{ fontSize: 12, fontFamily: 'monospace', display: 'grid', gap: 4 }}>
            {state.journal.slice(0, 30).map((ev, i) => (
              <div key={i} style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                <span style={{ color: 'var(--text-secondary)' }}>
                  {new Date(ev.at).toLocaleTimeString()}
                </span>
                <span style={{ color: ev.allowed ? 'var(--success)' : 'var(--danger, #d33)' }}>
                  {ev.allowed ? '✓' : '✗'}
                </span>
                <span>{ev.action}</span>
                <span>{ev.ip}</span>
                <span style={{ color: 'var(--text-secondary)' }}>{ev.user}</span>
                {ev.reason && <span style={{ color: 'var(--danger, #d33)' }}>{ev.reason}</span>}
              </div>
            ))}
          </div>
        ) : (
          <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
            {t('cityGatewayPanel.journalEmpty')}
          </div>
        )}
      </div>
    </div>
  )
}
