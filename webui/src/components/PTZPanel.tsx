import { useState, useCallback, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ptzAPI,
  type PTZPreset,
  type PTZAutoState,
  type PTZAutoSettings,
  type PTZTrackState,
  type PTZTrackSettings,
} from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'
import {
  ChevronUp, ChevronDown, ChevronLeft, ChevronRight,
  ZoomIn, ZoomOut, Circle, Loader2, Camera, Info,
} from 'lucide-react'

interface Props {
  cameraId: string
}

/**
 * PTZPanel — пульт управления поворотной камерой (ONVIF).
 *
 * Каждая кнопка отправляет короткое движение (ContinuousMove + автостоп
 * на бэкенде). Такой подход надёжнее AbsoluteMove: он работает на всех
 * камерах, включая те, что не поддерживают абсолютное позиционирование.
 */
export default function PTZPanel({ cameraId }: Props) {
  const toast = useToast()
  const { t } = useTranslation()
  // Без права на поворот пульт не показываем: иначе каждая попытка
  // нажатия завершалась бы ошибкой 403 и выглядела как поломка камеры.
  const { can } = usePermissions()
  const [busy, setBusy] = useState<string | null>(null)
  const [presets, setPresets] = useState<PTZPreset[]>([])
  const [loadingPresets, setLoadingPresets] = useState(false)
  // Авто-возврат: камера сама едет домой после простоя.
  const [autoState, setAutoState] = useState<PTZAutoState | null>(null)
  const [autoBusy, setAutoBusy] = useState(false)
  // Слежение за человеком.
  const [trackState, setTrackState] = useState<PTZTrackState | null>(null)
  const [trackBusy, setTrackBusy] = useState(false)

  // Длительность шага: чем дольше, тем больше поворот.
  const [stepMs, setStepMs] = useState(400)

  const loadPresets = useCallback(async () => {
    setLoadingPresets(true)
    try {
      const res = await ptzAPI.presets(cameraId)
      setPresets(res.data || [])
    } catch {
      setPresets([])
    } finally {
      setLoadingPresets(false)
    }
  }, [cameraId])

  const loadAuto = useCallback(async () => {
    try {
      const res = await ptzAPI.autoState(cameraId)
      setAutoState(res.data)
    } catch {
      setAutoState(null)
    }
  }, [cameraId])

  const loadTrack = useCallback(async () => {
    try {
      const res = await ptzAPI.trackState(cameraId)
      setTrackState(res.data)
    } catch {
      setTrackState(null)
    }
  }, [cameraId])

  useEffect(() => {
    loadPresets()
    loadAuto()
    loadTrack()
    // Состояние слежения меняется само: обновляем раз в пару секунд,
    // чтобы видеть «ведёт / ищет / простой» без перезагрузки страницы.
    const timer = setInterval(() => void loadTrack(), 3000)
    return () => clearInterval(timer)
  }, [loadPresets, loadAuto, loadTrack])

  // Сохраняет настройку авто-возврата сразу после изменения: отдельной
  // кнопки «применить» нет — меньше шансов забыть сохранить.
  const saveAuto = async (patch: Partial<PTZAutoSettings>) => {
    if (!autoState) return
    setAutoBusy(true)
    try {
      const next = { ...autoState.settings, ...patch }
      const res = await ptzAPI.setAuto(cameraId, next)
      setAutoState({ ...autoState, settings: res.data })
    } catch (e: any) {
      toast.error(e?.response?.data?.error || t('ptzPanel.autoFailed'))
    } finally {
      setAutoBusy(false)
    }
  }

  const saveTrack = async (patch: Partial<PTZTrackSettings>) => {
    if (!trackState) return
    setTrackBusy(true)
    try {
      const next = { ...trackState.settings, ...patch }
      const res = await ptzAPI.setTrack(cameraId, next)
      setTrackState({ ...trackState, settings: res.data })
    } catch (e: any) {
      toast.error(e?.response?.data?.error || t('ptzPanel.trackFailed'))
    } finally {
      setTrackBusy(false)
    }
  }

  // Сохраняет текущее положение как новый домашний пресет и сразу
  // включает возврат: именно этого ждут от кнопки «сделать домом».
  const saveAsHome = async () => {
    setAutoBusy(true)
    try {
      const name = `Дом (${new Date().toLocaleTimeString()})`
      const preset = await ptzAPI.setPreset(cameraId, name)
      const base = autoState?.settings ?? { enabled: true, return_delay_sec: 15 }
      await ptzAPI.setAuto(cameraId, {
        ...base,
        enabled: true,
        home_preset: preset.data.token,
      })
      await loadPresets()
      await loadAuto()
      toast.success(t('ptzPanel.saveHomeDone'))
    } catch (e: any) {
      toast.error(e?.response?.data?.error || t('ptzPanel.autoFailed'))
    } finally {
      setAutoBusy(false)
    }
  }

  const move = async (key: string, pan: number, tilt: number, zoom = 0) => {
    setBusy(key)
    try {
      await ptzAPI.move(cameraId, pan, tilt, zoom, stepMs)
    } catch (e: any) {
      toast.error(e?.response?.data?.error || t('ptzPanel.moveFailed'))
    } finally {
      // Небольшая задержка, чтобы кнопка не «мигала» при быстрых кликах.
      setTimeout(() => setBusy(null), 150)
    }
  }

  const stop = async () => {
    setBusy('stop')
    try {
      await ptzAPI.stop(cameraId)
    } catch {
      // Остановка может не пройти, если камера уже стоит — это не ошибка.
    } finally {
      setBusy(null)
    }
  }

  const gotoPreset = async (token: string, name: string) => {
    setBusy('preset-' + token)
    try {
      await ptzAPI.gotoPreset(cameraId, token)
      toast.success(t('ptzPanel.presetMoved', { name: name || token }))
    } catch (e: any) {
      toast.error(e?.response?.data?.error || t('ptzPanel.presetFailed'))
    } finally {
      setBusy(null)
    }
  }

  // Общий стиль для кнопок-стрелок: компактные, квадратные.
  const padBtn: React.CSSProperties = {
    width: 44, height: 44, display: 'flex',
    alignItems: 'center', justifyContent: 'center', padding: 0,
  }

  // Без права на поворот пульт не показываем: иначе нажатия заканчивались
  // бы ошибкой 403 и выглядели как неисправность камеры.
  if (!can('ptz.control')) {
    return (
      <div className="card" style={{ display: 'flex', gap: 8, fontSize: 13, color: 'var(--text-secondary)' }}>
        <Info size={16} style={{ flexShrink: 0, marginTop: 2 }} />
        <span>{t('noRightsHint')}</span>
      </div>
    )
  }

  return (
    <div className="card">
      <h3 style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 4, fontSize: 15 }}>
        <Camera size={18} style={{ color: 'var(--accent)' }} />
        {t('ptzPanel.title')}
      </h3>
      <p style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 12 }}>
        {t('ptzPanel.subtitle')}
      </p>

      {/* Крестовина направлений */}
      <div style={{
        display: 'grid',
        gridTemplateColumns: 'repeat(3, 44px)',
        gridTemplateRows: 'repeat(3, 44px)',
        gap: 6,
        justifyContent: 'center',
        marginBottom: 12,
      }}>
        <span />
        <button
          className="btn btn-outline btn-sm"
          style={padBtn}
          onClick={() => move('up', 0, 0.4)}
          disabled={busy !== null}
          title={t('ptzPanel.up')}
        >
          {busy === 'up' ? <Loader2 size={16} className="spin" /> : <ChevronUp size={18} />}
        </button>
        <span />

        <button
          className="btn btn-outline btn-sm"
          style={padBtn}
          onClick={() => move('left', -0.4, 0)}
          disabled={busy !== null}
          title={t('ptzPanel.left')}
        >
          {busy === 'left' ? <Loader2 size={16} className="spin" /> : <ChevronLeft size={18} />}
        </button>
        <button
          className="btn btn-outline btn-sm"
          style={padBtn}
          onClick={stop}
          disabled={busy !== null}
          title={t('ptzPanel.stop')}
        >
          {busy === 'stop' ? <Loader2 size={16} className="spin" /> : <Circle size={14} />}
        </button>
        <button
          className="btn btn-outline btn-sm"
          style={padBtn}
          onClick={() => move('right', 0.4, 0)}
          disabled={busy !== null}
          title={t('ptzPanel.right')}
        >
          {busy === 'right' ? <Loader2 size={16} className="spin" /> : <ChevronRight size={18} />}
        </button>

        <span />
        <button
          className="btn btn-outline btn-sm"
          style={padBtn}
          onClick={() => move('down', 0, -0.4)}
          disabled={busy !== null}
          title={t('ptzPanel.down')}
        >
          {busy === 'down' ? <Loader2 size={16} className="spin" /> : <ChevronDown size={18} />}
        </button>
        <span />
      </div>

      {/* Зум */}
      <div style={{ display: 'flex', gap: 8, justifyContent: 'center', marginBottom: 12 }}>
        <button
          className="btn btn-outline btn-sm"
          style={{ flex: 1, justifyContent: 'center' }}
          onClick={() => move('zoom-in', 0, 0, 0.6)}
          disabled={busy !== null}
        >
          {busy === 'zoom-in' ? <Loader2 size={14} className="spin" /> : <ZoomIn size={14} />}
          {t('ptzPanel.zoomIn')}
        </button>
        <button
          className="btn btn-outline btn-sm"
          style={{ flex: 1, justifyContent: 'center' }}
          onClick={() => move('zoom-out', 0, 0, -0.6)}
          disabled={busy !== null}
        >
          {busy === 'zoom-out' ? <Loader2 size={14} className="spin" /> : <ZoomOut size={14} />}
          {t('ptzPanel.zoomOut')}
        </button>
      </div>

      {/* Длительность шага */}
      <div style={{ marginBottom: 12 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, color: 'var(--text-secondary)', marginBottom: 4 }}>
          <span>{t('ptzPanel.stepMs')}</span>
          <span>{stepMs} мс</span>
        </div>
        <input
          type="range"
          min={100}
          max={2000}
          step={100}
          value={stepMs}
          onChange={e => setStepMs(Number(e.target.value))}
          style={{ width: '100%' }}
        />
      </div>

      {/* Пресеты */}
      <div>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6 }}>
          <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.presets')}</span>
          <button
            className="btn btn-outline btn-sm"
            style={{ padding: '2px 8px', fontSize: 11 }}
            onClick={loadPresets}
            disabled={loadingPresets}
          >
            {loadingPresets ? <Loader2 size={12} className="spin" /> : t('ptzPanel.refresh')}
          </button>
        </div>
        {presets.length === 0 ? (
          <p style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
            {t('ptzPanel.noPresets')}
          </p>
        ) : (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
            {presets.map(p => (
              <button
                key={p.token}
                className="btn btn-outline btn-sm"
                style={{ padding: '3px 10px', fontSize: 11 }}
                onClick={() => gotoPreset(p.token, p.name)}
                disabled={busy !== null}
              >
                {busy === 'preset-' + p.token ? <Loader2 size={12} className="spin" /> : null}
                {p.name || p.token}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Авто-возврат: «камера смотрит не туда» решается таймером и
          домашним пресетом, ещё без слежения за целью. */}
      {autoState && (
        <div style={{ marginTop: 16, borderTop: '1px solid var(--border)', paddingTop: 12 }}>
          <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12, marginBottom: 8 }}>
            <input
              type="checkbox"
              checked={autoState.settings.enabled}
              disabled={autoBusy}
              onChange={e => void saveAuto({ enabled: e.target.checked })}
            />
            {t('ptzPanel.autoReturn')}
          </label>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 8 }}>
            <select
              value={autoState.settings.home_preset || ''}
              disabled={autoBusy}
              onChange={e => void saveAuto({ home_preset: e.target.value })}
              style={{ flex: 1, fontSize: 12, padding: '4px 6px' }}
            >
              <option value="">{t('ptzPanel.autoPresetNone')}</option>
              {presets.map(p => (
                <option key={p.token} value={p.token}>{p.name || p.token}</option>
              ))}
            </select>
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 8 }}>            <button
              className="btn btn-outline btn-sm"
              style={{ padding: '3px 10px', fontSize: 11 }}
              disabled={autoBusy || !autoState.settings.enabled}
              onClick={() => void saveAuto({ remember_home: true })}
            >
              {t('ptzPanel.autoRememberHome')}
            </button>
            {autoState.settings.has_home && (
              <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
                {t('ptzPanel.autoHomeSaved')}
              </span>
            )}
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 8 }}>            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
              {t('ptzPanel.autoDelay')}
            </span>
            <input
              key={autoState.settings.return_delay_sec}
              type="number"
              min={5}
              max={3600}
              defaultValue={autoState.settings.return_delay_sec}
              disabled={autoBusy}
              onBlur={e => void saveAuto({ return_delay_sec: Number(e.target.value) })}
              style={{ width: 80, fontSize: 12, padding: '4px 6px' }}
            />
            <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
              {t('ptzPanel.autoDelayUnit')}
            </span>
          </div>

          <button
            className="btn btn-outline btn-sm"
            onClick={() => void saveAsHome()}
            disabled={autoBusy}
            title={t('ptzPanel.saveHomeHint')}
          >
            {autoBusy ? <Loader2 size={12} className="spin" /> : null}
            {t('ptzPanel.saveHome')}
          </button>
        </div>
      )}

      {/* Слежение за человеком: короткие шаги, мёртвая зона, остановка
          при потере. Без зума и поиска — это следующий этап. */}
      {trackState && (
        <div style={{ marginTop: 16, borderTop: '1px solid var(--border)', paddingTop: 12 }}>
          <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12, marginBottom: 6 }}>
            <input
              type="checkbox"
              checked={trackState.settings.enabled}
              disabled={trackBusy}
              onChange={e => void saveTrack({ enabled: e.target.checked })}
            />
            {t('ptzPanel.trackEnabled')}
          </label>

          <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginBottom: 8 }}>
            {t('ptzPanel.trackMode')}: {t(`ptzPanel.trackMode_${trackState.mode}`)}
            {trackState.mode === 'tracking' && trackState.track_id
              ? ` #${trackState.track_id}`
              : ''}
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 6 }}>
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackHfov')}</span>
            <input
              key={'hfov-' + trackState.settings.hfov_deg}
              type="number"
              min={5}
              max={180}
              defaultValue={trackState.settings.hfov_deg}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ hfov_deg: Number(e.target.value) })}
              style={{ width: 70, fontSize: 12, padding: '4px 6px' }}
            />
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackConfirm')}</span>
            <input
              key={'confirm-' + trackState.settings.confirm_frames}
              type="number"
              min={1}
              max={30}
              defaultValue={trackState.settings.confirm_frames}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ confirm_frames: Number(e.target.value) })}
              style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
            />
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackDeadband')}</span>
            <input
              key={'deadband-' + trackState.settings.deadband}
              type="number"
              min={1}
              max={40}
              defaultValue={Math.round(trackState.settings.deadband * 100)}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ deadband: Number(e.target.value) / 100 })}
              style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
            />
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackSpeed')}</span>
            <input
              key={'speed-' + trackState.settings.speed}
              type="number"
              min={0.05}
              max={1}
              step={0.05}
              defaultValue={trackState.settings.speed}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ speed: Number(e.target.value) })}
              style={{ width: 70, fontSize: 12, padding: '4px 6px' }}
            />
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginTop: 6 }}>
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackCoast')}</span>
            <input
              key={'coast-' + trackState.settings.coast_ticks}
              type="number"
              min={0}
              max={10}
              defaultValue={trackState.settings.coast_ticks}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ coast_ticks: Number(e.target.value) })}
              style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
            />
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackSearchSteps')}</span>
            <input
              key={'search-' + trackState.settings.search_steps}
              type="number"
              min={0}
              max={40}
              defaultValue={trackState.settings.search_steps}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ search_steps: Number(e.target.value) })}
              style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
            />
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.trackSearchStep')}</span>
            <input
              key={'step-' + trackState.settings.search_step_deg}
              type="number"
              min={1}
              max={90}
              defaultValue={trackState.settings.search_step_deg}
              disabled={trackBusy}
              onBlur={e => void saveTrack({ search_step_deg: Number(e.target.value) })}
              style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
            />
          </div>

          {/* Авто-зум: вдали человека не разобрать на общем плане. */}
          <div style={{ marginTop: 10, borderTop: '1px dashed var(--border)', paddingTop: 10 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12, marginBottom: 6 }}>
              <input
                type="checkbox"
                checked={trackState.settings.auto_zoom}
                disabled={trackBusy}
                onChange={e => void saveTrack({ auto_zoom: e.target.checked })}
              />
              {t('ptzPanel.autoZoom')}
            </label>
            <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginBottom: 6 }}>
              {t('ptzPanel.autoZoomHint')}
            </div>
            <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.zoomTarget')}</span>
              <input
                key={'zoomtarget-' + trackState.settings.zoom_target_share}
                type="number"
                min={10}
                max={90}
                defaultValue={Math.round(trackState.settings.zoom_target_share * 100)}
                disabled={trackBusy || !trackState.settings.auto_zoom}
                onBlur={e => void saveTrack({ zoom_target_share: Number(e.target.value) / 100 })}
                style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
              />
              <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{t('ptzPanel.zoomMax')}</span>
              <input
                key={'zoommax-' + trackState.settings.zoom_max}
                type="number"
                min={5}
                max={100}
                defaultValue={Math.round(trackState.settings.zoom_max * 100)}
                disabled={trackBusy || !trackState.settings.auto_zoom}
                onBlur={e => void saveTrack({ zoom_max: Number(e.target.value) / 100 })}
                style={{ width: 60, fontSize: 12, padding: '4px 6px' }}
              />
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
