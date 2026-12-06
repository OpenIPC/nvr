import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Activity, AlertTriangle, Car, Dog, Eye, Package, RefreshCw, ScanFace, User } from 'lucide-react'

import {
  detectionDecisionsAPI,
  detectionStatsAPI,
  type DetectionDecisions,
  type DetectionLogEntry,
  type DetectionStats,
} from '../api/client'

/**
 * Цвета и подписи типов срабатывания.
 *
 * Те же, что в архиве и журнале событий: оператор не должен заново
 * запоминать, что «лицо» фиолетовое, а «номер» зелёный.
 */
const KIND_COLORS: Record<string, string> = {
  object: '#2f81f7',
  line: '#06b6d4',
  face: '#bf5af2',
  plate: '#34c759',
  audio: '#ff453a',
}

const KIND_KEYS: Record<string, string> = {
  object: 'recordingsPage.triggers.object',
  line: 'recordingsPage.triggers.line',
  face: 'recordingsPage.triggers.face',
  plate: 'recordingsPage.triggers.plate',
  audio: 'recordingsPage.triggers.audio',
}

/**
 * Причины отказа детектора по-русски.
 *
 * Код приходит с числами («too_small:0.0021<0.0040»): числа нужны, чтобы
 * понять, насколько не прошло и что менять в настройках, поэтому они
 * остаются в подсказке, а в тексте — короткая фраза.
 */
const REASON_KEYS: Record<string, string> = {
  low_confidence: 'detectionStats.why.lowConfidence',
  class_not_allowed: 'detectionStats.why.classList',
  too_small: 'detectionStats.why.tooSmall',
  too_large: 'detectionStats.why.tooLarge',
  aspect: 'detectionStats.why.aspect',
  outside_zone: 'detectionStats.why.outsideZone',
  ignore_zone: 'detectionStats.why.ignoreZone',
  static: 'detectionStats.why.static',
  cooldown: 'detectionStats.why.cooldown',
  episode_active: 'detectionStats.why.episode',
  recognition_channel: 'detectionStats.why.channel',
  objects_disabled: 'detectionStats.why.disabled',
}

/** Код причины без числовой части. */
function reasonCode(reason?: string): string {
  if (!reason) return ''
  const at = reason.indexOf(':')
  return at > 0 ? reason.slice(0, at) : reason
}

/** Человеческая причина для строки журнала. */
function reasonLabel(reason: string | undefined, t: (key: string) => string): string {
  const code = reasonCode(reason)
  return REASON_KEYS[code] ? t(REASON_KEYS[code]) : code || '—'
}

const CLASS_ICONS: Record<string, typeof User> = {
  person: User,
  car: Car,
  truck: Car,
  bus: Car,
  motorcycle: Car,
  dog: Dog,
  cat: Dog,
}

/** Лента решений обновляется сама: страница про «что происходит сейчас». */
const LOG_REFRESH_MS = 5000

/** Сколько дней назад можно открыть: в журнале больше не хранится. */
const MAX_BACK_DAYS = 30

function todayISO(): string {
  const now = new Date()
  const m = String(now.getMonth() + 1).padStart(2, '0')
  const d = String(now.getDate()).padStart(2, '0')
  return `${now.getFullYear()}-${m}-${d}`
}

function shiftDays(iso: string, delta: number): string {
  const [y, m, d] = iso.split('-').map(Number)
  const date = new Date(y, m - 1, d + delta)
  const mm = String(date.getMonth() + 1).padStart(2, '0')
  const dd = String(date.getDate()).padStart(2, '0')
  return `${date.getFullYear()}-${mm}-${dd}`
}

/**
 * Причина срабатывания одной строкой.
 *
 * Событие хранит массив триггеров; показываем все, кроме класса объекта —
 * он и так стоит рядом отдельной колонкой.
 */
function reasonText(entry: DetectionLogEntry, t: (key: string) => string): string {
  const parts = (entry.triggers ?? [])
    .filter((tr) => tr.type !== 'object')
    .map((tr) => {
      const label = KIND_KEYS[tr.type] ? t(KIND_KEYS[tr.type]) : tr.type
      return tr.detail ? `${label}: ${tr.detail}` : label
    })
  if (parts.length > 0) return Array.from(new Set(parts)).join(', ')

  // Других причин нет — событие создано обычной детекцией объекта.
  // Пишем это словами, а не прочерком: пустая колонка «почему» выглядит
  // как сбой, хотя причина есть — сработал класс объекта.
  const meta = entry.metadata ?? {}
  const extra: string[] = []
  if (meta.crossing) {
    extra.push(`${t('recordingsPage.triggers.line')}: ${String(meta.crossing)}`)
  }
  if (meta.plate_text) extra.push(String(meta.plate_text))
  if (entry.matched_name) extra.push(entry.matched_name)
  if (extra.length > 0) return extra.join(', ')
  return `${t('detectionStats.byClass')}: ${entry.object_class}`
}

/** Что видно по признакам объекта: почему событие прошло фильтры. */
function featureText(entry: DetectionLogEntry): string {
  const meta = entry.metadata ?? {}
  const parts: string[] = []
  if (typeof meta.area === 'number') {
    parts.push(`${(meta.area * 100).toFixed(1)}% кадра`)
  }
  if (meta.color) parts.push(String(meta.color))
  if (meta.color_top) parts.push(`верх: ${meta.color_top}`)
  if (meta.color_bottom) parts.push(`низ: ${meta.color_bottom}`)
  if (typeof meta.frame_w === 'number' && typeof meta.frame_h === 'number') {
    parts.push(`кадр ${meta.frame_w}×${meta.frame_h}`)
  }
  return parts.join(' · ')
}

export default function DetectionStatsPage() {
  const { t } = useTranslation()
  const [date, setDate] = useState(todayISO())
  const [stats, setStats] = useState<DetectionStats | null>(null)
  const [log, setLog] = useState<DetectionLogEntry[]>([])
  const [decisions, setDecisions] = useState<DetectionDecisions | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  /** Живая лента выключена, когда вкладка не видна: не тратим запросы. */
  const logTimer = useRef<number | null>(null)

  const loadStats = useCallback(async (day: string) => {
    setLoading(true)
    try {
      const { data } = await detectionStatsAPI.get(day)
      setStats(data)
      setError('')
    } catch {
      setError(t('detectionStats.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [t])

  const loadLog = useCallback(async () => {
    try {
      const { data } = await detectionStatsAPI.log(60)
      setLog(data.entries)
    } catch {
      // Ошибка ленты не должна сбрасывать статистику: она уже на экране.
    }
  }, [])

  const loadDecisions = useCallback(async () => {
    try {
      const { data } = await detectionDecisionsAPI.list({ limit: 40, minutes: 60 })
      setDecisions(data)
    } catch {
      // Журнал решений — дополнение: без него страница остаётся полезной.
    }
  }, [])

  useEffect(() => {
    void loadStats(date)
  }, [date, loadStats])

  useEffect(() => {
    void loadLog()
    void loadDecisions()
    const tick = () => {
      if (document.visibilityState === 'visible') {
        void loadLog()
        void loadDecisions()
      }
    }
    logTimer.current = window.setInterval(tick, LOG_REFRESH_MS)
    return () => {
      if (logTimer.current) window.clearInterval(logTimer.current)
    }
  }, [loadLog, loadDecisions])

  const hours = useMemo(() => {
    if (!stats) return []
    const max = Math.max(1, ...stats.hours.map((h) => h.total))
    return stats.hours.map((h) => ({ ...h, ratio: h.total / max }))
  }, [stats])

  const kindList = useMemo(() => {
    const kinds = new Set<string>()
    stats?.hours.forEach((h) => Object.keys(h.counts).forEach((k) => kinds.add(k)))
    const order = ['object', 'line', 'face', 'plate', 'audio']
    return Array.from(kinds).sort((a, b) => order.indexOf(a) - order.indexOf(b))
  }, [stats])

  const minDate = shiftDays(todayISO(), -MAX_BACK_DAYS)
  const now = stats?.now

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('detectionStats.title')}</h1>
          <p>{t('detectionStats.subtitle')}</p>
        </div>
        <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
          <input
            type="date"
            value={date}
            min={minDate}
            max={todayISO()}
            onChange={(e) => setDate(e.target.value || todayISO())}
          />
          <button
            className="btn btn-outline btn-sm"
            onClick={() => {
              void loadStats(date)
              void loadLog()
              void loadDecisions()
            }}
            disabled={loading}
          >
            <RefreshCw size={14} style={{ marginRight: 6 }} />
            {t('common.refresh')}
          </button>
        </div>
      </div>

      {error && (
        <div className="card" style={{ marginBottom: 16, color: 'var(--danger-text)' }}>
          <AlertTriangle size={16} style={{ marginRight: 8, verticalAlign: 'middle' }} />
          {error}
        </div>
      )}

      {/* Что происходит прямо сейчас: не привязано к выбранному дню. */}
      <div className="grid" style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', marginBottom: 20 }}>
        <div className="stat-card">
          <div className="stat-label">{t('detectionStats.nowMinute')}</div>
          <div className="stat-value">{now?.last_minute ?? 0}</div>
          <div className="stat-label">{t('detectionStats.eventsPerMinute')}</div>
        </div>
        <div className="stat-card">
          <div className="stat-label">{t('detectionStats.nowHour')}</div>
          <div className="stat-value">{now?.last_hour ?? 0}</div>
          <div className="stat-label">{t('detectionStats.eventsPerHour')}</div>
        </div>
        <div className="stat-card">
          <div className="stat-label">{t('detectionStats.activeCameras')}</div>
          <div className="stat-value">
            {now?.seen_cameras ?? 0}
            <span style={{ fontSize: 16, color: 'var(--text-secondary)' }}>
              {' / '}
              {now?.total_cameras ?? 0}
            </span>
          </div>
          <div className="stat-label">{t('detectionStats.withEventsLastHour')}</div>
        </div>
        <div className="stat-card">
          <div className="stat-label">{t('detectionStats.totalForDay')}</div>
          <div className="stat-value">{stats?.total ?? 0}</div>
          <div className="stat-label" style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
            {Object.entries(stats?.by_kind ?? {}).map(([kind, count]) => (
              <span key={kind} style={{ color: KIND_COLORS[kind] || 'var(--text-secondary)' }}>
                {KIND_KEYS[kind] ? t(KIND_KEYS[kind]) : kind}: {count}
              </span>
            ))}
          </div>
        </div>
      </div>

      {/* По часам: накопительная гистограмма по типам. */}
      <div className="card" style={{ marginBottom: 20 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', marginBottom: 16 }}>
          <h2 style={{ fontSize: 16, margin: 0 }}>{t('detectionStats.byHour')}</h2>
          <div style={{ display: 'flex', gap: 14, flexWrap: 'wrap' }}>
            {kindList.map((kind) => (
              <span key={kind} style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
                <span style={{ width: 10, height: 10, borderRadius: 2, background: KIND_COLORS[kind] || '#8b98a5' }} />
                {KIND_KEYS[kind] ? t(KIND_KEYS[kind]) : kind}
              </span>
            ))}
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'flex-end', gap: 3, height: 180 }}>
          {hours.map((bucket) => (
            <div
              key={bucket.hour}
              title={`${String(bucket.hour).padStart(2, '0')}:00 — ${bucket.total}`}
              style={{ flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'flex-end', height: '100%' }}
            >
              {kindList.map((kind) => {
                const value = bucket.counts[kind] ?? 0
                if (value === 0) return null
                // Высота доли в процентах от максимума часа: сумма долей
                // даёт высоту столбца, и «полка» на графике не появляется.
                const height = (value / Math.max(1, ...hours.map((h) => h.total))) * 100
                return (
                  <div
                    key={kind}
                    style={{
                      background: KIND_COLORS[kind] || '#8b98a5',
                      height: `${height}%`,
                      borderRadius: 2,
                      marginTop: 1,
                    }}
                  />
                )
              })}
              <div style={{ height: 18, textAlign: 'center', fontSize: 10, color: 'var(--text-secondary)' }}>
                {bucket.hour % 3 === 0 ? String(bucket.hour).padStart(2, '0') : ''}
              </div>
            </div>
          ))}
        </div>
        <div style={{ marginTop: 8, fontSize: 12, color: 'var(--text-secondary)' }}>
          {t('detectionStats.hoursHint')}
        </div>
      </div>

      {/* Нагрузка по камерам. */}
      <div className="card" style={{ marginBottom: 20 }}>
        <h2 style={{ fontSize: 16, marginTop: 0 }}>{t('detectionStats.byCamera')}</h2>
        {stats && stats.cameras.length === 0 ? (
          <p style={{ color: 'var(--text-secondary)' }}>{t('detectionStats.noEvents')}</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('eventsPage.thCamera')}</th>
                  <th>{t('detectionStats.events')}</th>
                  <th>{t('detectionStats.perHour')}</th>
                  {kindList.map((kind) => (
                    <th key={kind}>{KIND_KEYS[kind] ? t(KIND_KEYS[kind]) : kind}</th>
                  ))}
                  <th>{t('detectionStats.recognized')}</th>
                  <th>{t('detectionStats.confidence')}</th>
                  <th>{t('detectionStats.lastEvent')}</th>
                </tr>
              </thead>
              <tbody>
                {(stats?.cameras ?? []).map((cam) => (
                  <tr key={cam.camera_id}>
                    <td>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                        <span
                          className={`badge-dot ${cam.status === 'online' ? 'badge-dot-online' : 'badge-dot-offline'}`}
                          title={cam.status || 'unknown'}
                        />
                        {cam.camera_name || cam.camera_id.slice(0, 8)}
                        {!cam.enabled && (
                          <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
                            ({t('detectionStats.disabled')})
                          </span>
                        )}
                      </span>
                    </td>
                    <td style={{ fontWeight: 600 }}>{cam.total}</td>
                    <td>{cam.events_per_hour.toFixed(1)}</td>
                    {kindList.map((kind) => (
                      <td key={kind} style={{ color: KIND_COLORS[kind] || undefined }}>
                        {cam.counts[kind] ?? 0}
                      </td>
                    ))}
                    <td>{cam.recognized}</td>
                    <td>{(cam.avg_confidence * 100).toFixed(0)}%</td>
                    <td style={{ whiteSpace: 'nowrap', fontSize: 13 }}>
                      {cam.last_event ? new Date(cam.last_event).toLocaleTimeString() : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Почему объекты в кадре не стали событиями: причина на каждый отказ. */}
      <div className="card" style={{ marginBottom: 20 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
          <h2 style={{ fontSize: 16, marginTop: 0 }}>{t('detectionStats.rejections')}</h2>
          <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
            {t('detectionStats.rejectionsPeriod')}
          </span>
        </div>

        <div className="grid" style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', marginBottom: 16 }}>
          <div className="stat-card">
            <div className="stat-label">{t('detectionStats.accepted')}</div>
            <div className="stat-value" style={{ color: 'var(--success)' }}>{decisions?.accepted ?? 0}</div>
          </div>
          <div className="stat-card">
            <div className="stat-label">{t('detectionStats.rejectedTotal')}</div>
            <div className="stat-value" style={{ color: 'var(--danger-text)' }}>{decisions?.rejected ?? 0}</div>
          </div>
          <div className="stat-card">
            <div className="stat-label">{t('detectionStats.skippedTotal')}</div>
            <div className="stat-value" style={{ color: 'var(--text-secondary)' }}>{decisions?.skipped ?? 0}</div>
            <div className="stat-label">{t('detectionStats.skippedHint')}</div>
          </div>
        </div>

        {(decisions?.by_reason.length ?? 0) > 0 && (
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginBottom: 16 }}>
            {decisions?.by_reason.map((item) => {
              const total = decisions.rejected || 1
              const share = Math.round((item.count / total) * 100)
              return (
                <span
                  key={item.reason}
                  title={`${item.reason}: ${item.count}`}
                  style={{
                    fontSize: 12,
                    padding: '4px 10px',
                    borderRadius: 6,
                    background: 'rgba(255,59,92,0.10)',
                    color: 'var(--danger-text)',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {reasonLabel(item.reason, t)} — {item.count} ({share}%)
                </span>
              )
            })}
          </div>
        )}

        {(decisions?.entries.length ?? 0) === 0 ? (
          <p style={{ color: 'var(--text-secondary)', marginBottom: 0 }}>
            {t('detectionStats.noRejections')}
          </p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('eventsPage.thTime')}</th>
                  <th>{t('eventsPage.thCamera')}</th>
                  <th>{t('eventsPage.thObject')}</th>
                  <th>{t('eventsPage.thConfidence')}</th>
                </tr>
              </thead>
              <tbody>
                {(decisions?.entries ?? []).slice(0, 25).map((d, i) => {
                  const Icon = CLASS_ICONS[d.object_class] || Eye
                  const isRejected = d.decision === 'rejected'
                  return (
                    <tr key={`${d.camera_id}-${d.timestamp}-${i}`}>
                      <td style={{ whiteSpace: 'nowrap', fontSize: 13 }}>
                        {new Date(d.timestamp).toLocaleTimeString()}
                      </td>
                      <td style={{ fontSize: 13 }}>{d.camera_id.slice(0, 8)}</td>
                      <td>
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                          <Icon size={15} style={{ color: isRejected ? 'var(--danger-text)' : 'var(--text-secondary)' }} />
                          {d.object_class}
                          {d.track_id !== undefined && (
                            <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>ID:{d.track_id}</span>
                          )}
                        </span>
                        {/* Причина — под объектом, а не в отдельной колонке:
                            на узком экране отдельный столбец обрезался, а
                            причина и есть ответ на главный вопрос страницы. */}
                        <div
                          style={{
                            fontSize: 11,
                            marginTop: 2,
                            color: isRejected ? 'var(--danger-text)' : 'var(--text-secondary)',
                          }}
                          title={d.reason || ''}
                        >
                          {d.decision === 'rejected'
                            ? reasonLabel(d.reason, t)
                            : d.decision === 'accepted'
                              ? t('detectionStats.decisionAccepted')
                              : t('detectionStats.decisionSkipped')}
                        </div>
                      </td>
                      <td>{Math.round(d.confidence * 100)}%</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Живая лента решений: что, как и почему. */}
      <div className="card">
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
          <h2 style={{ fontSize: 16, marginTop: 0 }}>{t('detectionStats.liveLog')}</h2>
          <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
            {t('detectionStats.liveLogHint')}
          </span>
        </div>
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('eventsPage.thTime')}</th>
                <th>{t('eventsPage.thCamera')}</th>
                <th>{t('eventsPage.thObject')}</th>
                <th>{t('detectionStats.reason')}</th>
                <th>{t('detectionStats.features')}</th>
                <th>{t('eventsPage.thConfidence')}</th>
                <th>{t('eventsPage.thCaption')}</th>
              </tr>
            </thead>
            <tbody>
              {log.map((entry) => {
                const Icon = CLASS_ICONS[entry.object_class] || Eye
                const kindColor = KIND_COLORS[entry.kind] || 'var(--text-secondary)'
                return (
                  <tr key={entry.id}>
                    <td style={{ whiteSpace: 'nowrap', fontSize: 13 }}>
                      {new Date(entry.timestamp).toLocaleTimeString()}
                    </td>
                    <td style={{ fontSize: 13 }}>{entry.camera_name || entry.camera_id.slice(0, 8)}</td>
                    <td>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                        <Icon size={16} style={{ color: kindColor }} />
                        {entry.object_class}
                      </span>
                    </td>
                    <td style={{ fontSize: 12 }}>{reasonText(entry, t) || '—'}</td>
                    <td style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                      {featureText(entry) || '—'}
                    </td>
                    <td style={{ fontWeight: 600 }}>{Math.round(entry.confidence * 100)}%</td>
                    <td style={{ fontSize: 12, color: 'var(--text-secondary)', maxWidth: 320 }}>
                      {entry.caption || '—'}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
        {log.length === 0 && (
          <p style={{ color: 'var(--text-secondary)' }}>
            <Activity size={14} style={{ marginRight: 6, verticalAlign: 'middle' }} />
            {t('detectionStats.noEvents')}
          </p>
        )}
      </div>
    </div>
  )
}
