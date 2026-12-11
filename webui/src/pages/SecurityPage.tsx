import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ShieldCheck, ShieldOff, ShieldAlert, Plus, Trash2, Loader2, Save, Camera,
} from 'lucide-react'
import {
  camerasAPI, securityAPI,
  type Camera as CameraInfo, type SecurityMode, type SecurityOverview, type SecurityZone,
} from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'

/**
 * Страница «Охрана»: режим, зоны и журнал переключений.
 *
 * Режим — состояние объекта, а не настройка камеры. Поэтому переключение
 * отдельной кнопкой с подтверждением причины, а состав зон правит только
 * администратор: ошибка в зоне периметра оставит часть объекта без охраны,
 * и заметить это можно будет только ночью.
 */
export default function SecurityPage() {
  const { t } = useTranslation()
  const { success, error } = useToast()
  const { can } = usePermissions()

  const [data, setData] = useState<SecurityOverview | null>(null)
  const [cameras, setCameras] = useState<CameraInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)

  // Черновик зоны: редактируется в карточке, сохраняется отдельной кнопкой.
  const [zoneDraft, setZoneDraft] = useState<SecurityZone | null>(null)

  const canManage = can('security.manage')
  const canControl = can('security.control')

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [ov, cams] = await Promise.all([
        securityAPI.overview(),
        camerasAPI.list(),
      ])
      setData(ov.data)
      setCameras(cams.data ?? [])
    } catch (e: any) {
      error(e?.response?.data?.error || t('securityPage.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [error, t])

  useEffect(() => {
    void load()
  }, [load])

  const modeName = useCallback(
    (code: string) => {
      const m = data?.modes.find((x) => x.code === code)
      return m?.name || code
    },
    [data],
  )

  const switchMode = useCallback(
    async (mode: SecurityMode) => {
      if (busy) return
      // Причина необязательна, но попадает в журнал: без неё через месяц
      // никто не вспомнит, почему охрану сняли именно в этот момент.
      const reason = window.prompt(
        t('securityPage.reasonPrompt', { mode: mode.name }),
        '',
      )
      if (reason === null) return
      setBusy(true)
      try {
        const res = await securityAPI.setMode(mode.code, reason)
        setData(res.data)
        success(t('securityPage.modeChanged', { mode: mode.name }))
      } catch (e: any) {
        error(e?.response?.data?.error || t('securityPage.modeFailed'))
      } finally {
        setBusy(false)
      }
    },
    [busy, error, success, t],
  )

  const openZone = useCallback((zone?: SecurityZone) => {
    setZoneDraft(
      zone ?? {
        id: 'new',
        name: '',
        perimeter: false,
        description: '',
        camera_ids: [],
        controller_ids: [],
        active: true,
        created_at: '',
      },
    )
  }, [])

  const saveZone = useCallback(async () => {
    if (!zoneDraft) return
    if (!zoneDraft.name.trim()) {
      error(t('securityPage.zoneNameRequired'))
      return
    }
    setBusy(true)
    try {
      await securityAPI.saveZone(zoneDraft.id, {
        name: zoneDraft.name.trim(),
        perimeter: zoneDraft.perimeter,
        description: zoneDraft.description,
        camera_ids: zoneDraft.camera_ids,
        controller_ids: zoneDraft.controller_ids,
        active: zoneDraft.active,
      })
      setZoneDraft(null)
      await load()
      success(t('securityPage.zoneSaved'))
    } catch (e: any) {
      error(e?.response?.data?.error || t('securityPage.zoneFailed'))
    } finally {
      setBusy(false)
    }
  }, [error, load, success, t, zoneDraft])

  const removeZone = useCallback(
    async (zone: SecurityZone) => {
      if (!window.confirm(t('securityPage.zoneDeleteConfirm', { name: zone.name }))) {
        return
      }
      try {
        await securityAPI.removeZone(zone.id)
        await load()
        success(t('securityPage.zoneDeleted'))
      } catch (e: any) {
        error(e?.response?.data?.error || t('securityPage.zoneFailed'))
      }
    },
    [error, load, success, t],
  )

  const armedCount = data?.armed_camera_ids.length ?? 0
  const current = data?.modes.find((m) => m.code === data.state.mode_code)

  // Камеры зоны показываем плиткой: так видно, что в охране, без перехода
  // в раздел «Камеры».
  const cameraName = useMemo(() => {
    const map = new Map(cameras.map((c) => [c.id, c.name]))
    return (id: string) => map.get(id) || id.slice(0, 8)
  }, [cameras])

  if (loading && !data) {
    return (
      <div style={{ display: 'flex', justifyContent: 'center', padding: 40 }}>
        <Loader2 size={22} className="spin" />
      </div>
    )
  }

  return (
    <div>
      <div className="page-header">
        <div>
          <h1 style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <ShieldCheck size={22} />
            {t('securityPage.title')}
          </h1>
          <p>{t('securityPage.subtitle')}</p>
        </div>
      </div>

      {/* Текущий режим: главное, что должно быть видно с первого взгляда. */}
      <div
        className="card"
        style={{
          padding: 16,
          marginBottom: 16,
          borderLeft: `4px solid ${current?.level === 'alarm'
            ? 'var(--danger)'
            : armedCount > 0 ? 'var(--success)' : 'var(--border)'}`,
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              {armedCount > 0 ? <ShieldAlert size={18} /> : <ShieldOff size={18} />}
              <strong style={{ fontSize: 17 }}>{modeName(data?.state.mode_code ?? '')}</strong>
              <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                {t('securityPage.armedCameras', { count: armedCount })}
              </span>
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 6 }}>
              {t('securityPage.changed', {
                when: data?.state.changed_at
                  ? new Date(data.state.changed_at).toLocaleString()
                  : '—',
                by: data?.state.changed_by || '—',
              })}
              {data?.state.reason ? ` · ${data.state.reason}` : ''}
            </div>
          </div>

          {canControl && (
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              {(data?.modes ?? [])
                .filter((m) => m.system || m.zone_ids.length > 0)
                .map((m) => (
                  <button
                    key={m.code}
                    className={`btn btn-sm ${m.code === data?.state.mode_code ? 'btn-primary' : 'btn-outline'}`}
                    disabled={busy || m.code === data?.state.mode_code}
                    onClick={() => void switchMode(m)}
                  >
                    {m.name}
                  </button>
                ))}
            </div>
          )}
        </div>
      </div>

      {/* Зоны */}
      <div className="card" style={{ padding: 16, marginBottom: 16 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
          <h4 style={{ fontSize: 14, fontWeight: 600 }}>{t('securityPage.zonesTitle')}</h4>
          {canManage && (
            <button className="btn btn-outline btn-sm" onClick={() => openZone()}>
              <Plus size={14} />
              {t('securityPage.addZone')}
            </button>
          )}
        </div>

        {(data?.zones ?? []).length === 0 ? (
          <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
            {t('securityPage.zonesEmpty')}
          </div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {(data?.zones ?? []).map((z) => (
              <div
                key={z.id}
                style={{
                  border: '1px solid var(--border)', borderRadius: 8, padding: 10,
                  opacity: z.active ? 1 : 0.55,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                  <div>
                    <strong style={{ fontSize: 14 }}>{z.name}</strong>
                    {z.perimeter && (
                      <span style={{ marginLeft: 8, fontSize: 11, padding: '2px 6px', borderRadius: 8, background: 'rgba(255,170,0,0.15)' }}>
                        {t('securityPage.perimeter')}
                      </span>
                    )}
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>
                      {z.description || t('securityPage.noDescription')}
                    </div>
                  </div>
                  {canManage && (
                    <div style={{ display: 'flex', gap: 6 }}>
                      <button className="btn btn-outline btn-sm" onClick={() => openZone(z)}>
                        <Save size={13} />
                        {t('securityPage.edit')}
                      </button>
                      <button
                        className="btn btn-outline btn-sm"
                        style={{ color: 'var(--danger)' }}
                        onClick={() => void removeZone(z)}
                      >
                        <Trash2 size={13} />
                      </button>
                    </div>
                  )}
                </div>
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 8 }}>
                  {z.camera_ids.length === 0 ? (
                    <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                      {t('securityPage.zoneNoCameras')}
                    </span>
                  ) : (
                    z.camera_ids.map((id) => (
                      <span
                        key={id}
                        style={{
                          display: 'inline-flex', alignItems: 'center', gap: 4,
                          fontSize: 11, padding: '2px 8px', borderRadius: 10,
                          background: 'rgba(0,0,0,0.05)',
                          color: data?.armed_camera_ids.includes(id)
                            ? 'var(--success)' : 'var(--text-secondary)',
                        }}
                      >
                        <Camera size={11} />
                        {cameraName(id)}
                      </span>
                    ))
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Редактор зоны */}
      {zoneDraft && (
        <div className="card" style={{ padding: 16, marginBottom: 16 }}>
          <h4 style={{ fontSize: 14, fontWeight: 600, marginBottom: 10 }}>
            {zoneDraft.id === 'new' ? t('securityPage.addZone') : t('securityPage.editZone')}
          </h4>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <input
              className="input"
              value={zoneDraft.name}
              onChange={(e) => setZoneDraft({ ...zoneDraft, name: e.target.value })}
              placeholder={t('securityPage.zoneName')}
            />
            <input
              className="input"
              value={zoneDraft.description}
              onChange={(e) => setZoneDraft({ ...zoneDraft, description: e.target.value })}
              placeholder={t('securityPage.zoneDescription')}
            />
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13 }}>
              <input
                type="checkbox"
                checked={zoneDraft.perimeter}
                onChange={(e) => setZoneDraft({ ...zoneDraft, perimeter: e.target.checked })}
              />
              {t('securityPage.zonePerimeterHint')}
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13 }}>
              <input
                type="checkbox"
                checked={zoneDraft.active}
                onChange={(e) => setZoneDraft({ ...zoneDraft, active: e.target.checked })}
              />
              {t('securityPage.zoneActive')}
            </label>

            <div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 6 }}>
                {t('securityPage.zoneCameras')}
              </div>
              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', maxHeight: 200, overflow: 'auto' }}>
                {cameras.map((c) => {
                  const on = zoneDraft.camera_ids.includes(c.id)
                  return (
                    <button
                      key={c.id}
                      className={`btn btn-sm ${on ? 'btn-primary' : 'btn-outline'}`}
                      style={{ fontSize: 12 }}
                      onClick={() =>
                        setZoneDraft({
                          ...zoneDraft,
                          camera_ids: on
                            ? zoneDraft.camera_ids.filter((id) => id !== c.id)
                            : [...zoneDraft.camera_ids, c.id],
                        })
                      }
                    >
                      {c.name}
                    </button>
                  )
                })}
              </div>
            </div>

            <div style={{ display: 'flex', gap: 8 }}>
              <button className="btn btn-primary btn-sm" disabled={busy} onClick={() => void saveZone()}>
                {busy ? <Loader2 size={14} className="spin" /> : <Save size={14} />}
                {t('securityPage.save')}
              </button>
              <button className="btn btn-outline btn-sm" onClick={() => setZoneDraft(null)}>
                {t('securityPage.cancel')}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Журнал переключений */}
      <LogCard modes={data?.modes ?? []} />
    </div>
  )
}

/** Журнал переключений: отдельным компонентом, чтобы страница не разрасталась. */
function LogCard({ modes }: { modes: SecurityMode[] }) {
  const { t } = useTranslation()
  const [items, setItems] = useState<Awaited<ReturnType<typeof securityAPI.log>>['data']['items']>([])

  useEffect(() => {
    void securityAPI.log(50).then((r) => setItems(r.data.items ?? [])).catch(() => {})
  }, [modes])

  const name = (code: string) => modes.find((m) => m.code === code)?.name || code

  return (
    <div className="card" style={{ padding: 16 }}>
      <h4 style={{ fontSize: 14, fontWeight: 600, marginBottom: 10 }}>
        {t('securityPage.logTitle')}
      </h4>
      {items.length === 0 ? (
        <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
          {t('securityPage.logEmpty')}
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          {items.map((item) => (
            <div
              key={item.id}
              style={{
                display: 'flex', gap: 10, fontSize: 12, padding: '4px 0',
                borderBottom: '1px solid var(--border)',
              }}
            >
              <span style={{ color: 'var(--text-secondary)', minWidth: 150 }}>
                {new Date(item.changed_at).toLocaleString()}
              </span>
              <span style={{ flex: 1 }}>
                {name(item.previous)} → <strong>{name(item.mode_code)}</strong>
                {item.reason ? ` · ${item.reason}` : ''}
              </span>
              <span style={{ color: 'var(--text-secondary)' }}>{item.changed_by}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
