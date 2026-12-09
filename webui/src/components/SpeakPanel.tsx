import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { speakAPI, type TTSVoice } from '../api/client'
import { useToast } from '../context/ToastContext'
import { usePermissions } from '../context/PermissionsContext'
import { Loader2, Megaphone, Info } from 'lucide-react'

interface Props {
  cameraId: string
  /** Умеет ли камера принимать звук. Ложь — показываем пояснение. */
  backchannel: boolean
}

/**
 * Панель озвучки: система говорит в динамик камеры.
 *
 * Зачем отдельно от TalkPanel. Там оператор говорит микрофоном — это живая
 * связь, и микрофон занимает человек. Здесь текст произносит синтезатор:
 * фразу можно подготовить заранее, повторить и использовать в сценарии
 * охраны ночью, когда у оператора нет времени говорить самому.
 *
 * Быстрые фразы — не украшение: в тревоге набор текста отнимает секунды, а
 * готовые формулировки уже проверены на улице (слышно и не пугает соседей).
 */
export default function SpeakPanel({ cameraId, backchannel }: Props) {
  const toast = useToast()
  const { t } = useTranslation()
  const { can } = usePermissions()

  const [text, setText] = useState('')
  const [voice, setVoice] = useState('')
  const [voices, setVoices] = useState<TTSVoice[]>([])
  const [sending, setSending] = useState(false)

  // Список голосов запрашиваем один раз: он статический и общий для всех
  // камер. Ошибку глотаем — без списка остаётся голос по умолчанию.
  useEffect(() => {
    let alive = true
    speakAPI
      .voices()
      .then((res) => {
        if (alive) setVoices(res.data.voices ?? [])
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [])

  const quick: string[] = t('speakPanel.quickPhrases', {
    returnObjects: true,
  }) as unknown as string[]

  const say = async (phrase?: string) => {
    const body = (phrase ?? text).trim()
    if (!body) return
    setSending(true)
    try {
      const res = await speakAPI.speak(cameraId, body, voice || undefined)
      // Время показываем сразу: оператор должен понимать, что фраза звучит
      // не мгновенно, а столько, сколько длится речь.
      toast.success(t('speakPanel.queued', { seconds: Math.ceil(res.data.seconds) }))
      if (!phrase) setText('')
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      // «Нет динамика» — это состояние камеры, а не ошибка оператора:
      // говорим об этом словами, а не кодом ответа.
      toast.error(
        /динамик|обратн/i.test(msg) ? t('speakPanel.noSpeaker') : msg,
      )
    } finally {
      setSending(false)
    }
  }

  if (!can('audio.talk')) {
    return (
      <div
        style={{
          display: 'flex',
          alignItems: 'flex-start',
          gap: 8,
          padding: 12,
          borderRadius: 8,
          background: 'rgba(0,0,0,0.02)',
          fontSize: 13,
          color: 'var(--text-secondary)',
        }}
      >
        <Info size={16} style={{ flexShrink: 0, marginTop: 2 }} />
        <span>{t('noRightsHint')}</span>
      </div>
    )
  }

  if (!backchannel) {
    // Не рисуем неработающую кнопку: сервер всё равно ответит 501, но
    // человек уже успеет решить, что система сломана.
    return (
      <div
        style={{
          display: 'flex',
          alignItems: 'flex-start',
          gap: 8,
          fontSize: 13,
          color: 'var(--text-secondary)',
        }}
      >
        <Info size={16} style={{ flexShrink: 0, marginTop: 2 }} />
        <span>{t('speakPanel.noSpeaker')}</span>
      </div>
    )
  }

  return (
    <div>
      <div style={{ display: 'flex', gap: 8, alignItems: 'flex-start' }}>
        <textarea
          className="input"
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder={t('speakPanel.placeholder')}
          maxLength={300}
          rows={2}
          style={{ flex: 1, resize: 'vertical', fontSize: 13 }}
        />
        {voices.length > 0 && (
          <select
            className="input"
            value={voice}
            onChange={(e) => setVoice(e.target.value)}
            style={{ width: 140 }}
            title={t('speakPanel.voice')}
          >
            <option value="">{t('speakPanel.voiceDefault')}</option>
            {voices.map((v) => (
              <option key={v.value} value={v.value}>
                {v.label}
              </option>
            ))}
          </select>
        )}
      </div>

      <div
        style={{
          display: 'flex',
          gap: 8,
          marginTop: 8,
          flexWrap: 'wrap',
          alignItems: 'center',
        }}
      >
        <button
          className="btn btn-primary btn-sm"
          onClick={() => say()}
          disabled={sending || !text.trim()}
        >
          {sending ? (
            <Loader2 size={14} className="spin" />
          ) : (
            <Megaphone size={14} />
          )}
          {t('speakPanel.say')}
        </button>
        {Array.isArray(quick) &&
          quick.map((phrase) => (
            <button
              key={phrase}
              className="btn btn-sm"
              onClick={() => say(phrase)}
              disabled={sending}
              style={{ fontSize: 12 }}
            >
              {phrase}
            </button>
          ))}
      </div>
    </div>
  )
}
