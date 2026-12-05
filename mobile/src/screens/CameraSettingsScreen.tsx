import React, { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { useTranslation } from 'react-i18next';
import { useApp } from '../state/AppContext';
import { describeNetworkError } from '../net/api';
import {
  DraftValue,
  IR_CUT_MODES,
  MAIN_SIZES,
  SUB_SIZES,
  SettingsPatch,
  VIDEO_CODECS,
  booleanPatch,
  isEmptyPatch,
  isValidSize,
  numberPatch,
  stringPatch,
} from '../net/cameraSettings';
import { colors, radius, spacing } from '../theme';
import type {
  AudioSettings,
  Camera,
  CameraSettings,
  CameraSettingsView,
} from '../types';

/**
 * Настройки камеры и её звука.
 *
 * Экран намеренно разделён на две вкладки: в первой — то, что записывается
 * в прошивку камеры (кодирование, ночной режим, надпись на видео), во
 * второй — то, что решает сервер (включать звук, перекодировать, искать
 * крик и выстрел). Смешивать их в один список значило бы прятать разницу
 * между «настройка камеры» и «настройка нашего сервера».
 *
 * Сохраняется только изменённое. Камера на каждую запись перезапускает
 * кодировщик, поэтому «сохранить всё» — это рывок записи в архиве после
 * каждой правки одного поля.
 */
export default function CameraSettingsScreen({
  camera,
  onBack,
}: {
  camera: Camera;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { client } = useApp();

  const [tab, setTab] = useState<'camera' | 'audio'>('camera');
  const [view, setView] = useState<CameraSettingsView | null>(null);
  const [audio, setAudio] = useState<AudioSettings | null>(null);
  const [draft, setDraft] = useState<Record<string, DraftValue>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  // Камера не умеет настраиваться (или сервер не знает её API) — поля
  // показываем, но не даём менять: пустой экран был бы менее понятен.
  const [readOnly, setReadOnly] = useState(false);
  const [readOnlyReason, setReadOnlyReason] = useState<string | null>(null);

  const seedCamera = useCallback((settings: CameraSettings) => {
    const next: Record<string, DraftValue> = {};
    const numbers: Array<[string, number | undefined]> = [
      ['main_fps', settings.main_fps],
      ['main_bitrate', settings.main_bitrate],
      ['sub_fps', settings.sub_fps],
      ['sub_bitrate', settings.sub_bitrate],
    ];
    for (const [key, value] of numbers) {
      // Ноль сервер отдаёт, когда значение прочитать не удалось (поле не
      // нашлось в конфигурации камеры). Показывать «0 кадров в секунду»
      // значит врать: оставляем поле пустым.
      if (value !== undefined && value > 0) next[key] = String(value);
    }
    const strings: Array<[string, string | undefined]> = [
      ['main_size', settings.main_size],
      ['main_codec', settings.main_codec],
      ['sub_size', settings.sub_size],
      // Прошивка отдаёт размер как «1.0», а кнопки подписаны «0/1/2»:
      // приводим к целому виду, иначе значение не подсветится на кнопке.
      ['osd_size', normalizeChoice(settings.osd_size)],
      ['osd_template', settings.osd_template],
      ['night_ir_cut', settings.night_mode?.ir_cut],
    ];
    for (const [key, value] of strings) {
      if (value !== undefined) next[key] = value;
    }
    const booleans: Array<[string, boolean | undefined]> = [
      ['sub_enabled', settings.sub_enabled],
      ['mirror', settings.mirror],
      ['flip', settings.flip],
      ['osd_enabled', settings.osd_enabled],
      ['osd_outline', settings.osd_outline],
      ['night_color_to_gray', settings.night_mode?.color_to_gray],
    ];
    for (const [key, value] of booleans) {
      if (value !== undefined) next[key] = value;
    }
    return next;
  }, []);

  const seedAudio = useCallback((settings: AudioSettings) => {
    return {
      has_microphone: settings.has_microphone,
      enabled: settings.enabled,
      volume: String(Math.round(settings.volume * 100)),
      source_codec: settings.source_codec,
      transcode: settings.transcode,
      detect_audio: settings.detect_audio,
      audio_threshold: String(settings.audio_threshold),
      speaker_enabled: settings.speaker_enabled,
      speaker_codec: settings.speaker_codec,
    } as Record<string, DraftValue>;
  }, []);

  const load = useCallback(async () => {
    if (!client) return;
    setLoading(true);
    setError(null);

    // Два запроса независимы: если звук не отдался, настройки камеры всё
    // равно нужно показать, и наоборот.
    const [cameraResult, audioResult] = await Promise.allSettled([
      client.getCameraSettings(camera.id),
      client.getAudioSettings(camera.id),
    ]);

    if (cameraResult.status === 'fulfilled') {
      setView(cameraResult.value);
      setReadOnly(Boolean(cameraResult.value.read_only));
      setReadOnlyReason(cameraResult.value.read_only_reason || null);
      setDraft((prev) => ({ ...prev, ...seedCamera(cameraResult.value.settings) }));
    } else {
      setError(describeNetworkError(cameraResult.reason));
    }

    if (audioResult.status === 'fulfilled') {
      setAudio(audioResult.value);
      setDraft((prev) => ({ ...prev, ...seedAudio(audioResult.value) }));
    } else if (cameraResult.status === 'fulfilled') {
      // Настройки камеры есть, а звука нет — говорим об этом, но экран жив.
      setError(describeNetworkError(audioResult.reason));
    }

    setLoading(false);
  }, [client, camera.id, seedCamera, seedAudio]);

  useEffect(() => {
    void load();
  }, [load]);

  const set = (key: string, value: DraftValue) => {
    setDraft((prev) => ({ ...prev, [key]: value }));
    setNotice(null);
  };

  /** Патч настроек прошивки: только то, что действительно изменилось. */
  const cameraPatch = (): SettingsPatch => {
    const settings = view?.settings ?? {};
    const flat: Record<string, unknown> = {
      main_fps: settings.main_fps,
      main_bitrate: settings.main_bitrate,
      sub_fps: settings.sub_fps,
      sub_bitrate: settings.sub_bitrate,
      main_size: settings.main_size,
      main_codec: settings.main_codec,
      sub_size: settings.sub_size,
      sub_enabled: settings.sub_enabled,
      mirror: settings.mirror,
      flip: settings.flip,
      osd_enabled: settings.osd_enabled,
      osd_size: normalizeChoice(settings.osd_size),
      osd_template: settings.osd_template,
      osd_outline: settings.osd_outline,
    };
    const patch: SettingsPatch = {
      ...numberPatch(flat, draft, ['main_fps', 'main_bitrate', 'sub_fps', 'sub_bitrate']),
      ...stringPatch(flat, draft, ['main_size', 'main_codec', 'sub_size', 'osd_size', 'osd_template']),
      ...booleanPatch(flat, draft, ['sub_enabled', 'mirror', 'flip', 'osd_enabled', 'osd_outline']),
    };

    // Ночной режим лежит вложенным объектом: прошивка ждёт его отдельным
    // разделом, а плоские ключи в патч попасть не должны.
    const night = settings.night_mode ?? {};
    const nightPatch: SettingsPatch = {
      ...booleanPatch({ color_to_gray: night.color_to_gray }, draft, ['night_color_to_gray']),
      ...stringPatch({ ir_cut: night.ir_cut }, draft, ['night_ir_cut']),
    };
    // Ключи в черновике названы иначе, чем в прошивке — переносим вручную.
    if ('night_color_to_gray' in nightPatch) {
      nightPatch.color_to_gray = nightPatch.night_color_to_gray;
      delete nightPatch.night_color_to_gray;
    }
    if ('night_ir_cut' in nightPatch) {
      nightPatch.ir_cut = nightPatch.night_ir_cut;
      delete nightPatch.night_ir_cut;
    }
    if (!isEmptyPatch(nightPatch)) {
      patch.night_mode = nightPatch;
    }
    return patch;
  };

  /** Патч настроек звука. */
  const audioPatch = (): SettingsPatch => {
    const settings = audio as AudioSettings | null;
    if (!settings) return {};
    const flat: Record<string, unknown> = {
      has_microphone: settings.has_microphone,
      enabled: settings.enabled,
      source_codec: settings.source_codec,
      transcode: settings.transcode,
      detect_audio: settings.detect_audio,
      speaker_enabled: settings.speaker_enabled,
      speaker_codec: settings.speaker_codec,
    };
    const patch: SettingsPatch = {
      ...booleanPatch(flat, draft, [
        'has_microphone',
        'enabled',
        'transcode',
        'detect_audio',
        'speaker_enabled',
      ]),
      ...stringPatch(flat, draft, ['source_codec', 'speaker_codec']),
    };

    // Громкость и порог в интерфейсе в процентах, в API — доли 0..1.
    const volume = Number(draft.volume);
    if (Number.isFinite(volume) && Math.round(settings.volume * 100) !== volume) {
      patch.volume = Math.max(0, Math.min(1, volume / 100));
    }
    const threshold = Number(String(draft.audio_threshold ?? '').replace(',', '.'));
    if (Number.isFinite(threshold) && Math.abs(settings.audio_threshold - threshold) > 1e-9) {
      patch.audio_threshold = threshold;
    }
    return patch;
  };

  const save = async () => {
    if (!client) return;
    setError(null);
    setNotice(null);

    const cameraSettingsPatch = cameraPatch();
    const soundPatch = audioPatch();
    const empty = isEmptyPatch(cameraSettingsPatch) && isEmptyPatch(soundPatch);
    if (empty) {
      setNotice(t('cameraSettings.noChanges'));
      return;
    }

    // Размер кадра проверяем до отправки: прошивка отклонит мусор, но
    // пока она это делает, поток уже перезапущен.
    for (const key of ['main_size', 'sub_size']) {
      const value = cameraSettingsPatch[key];
      if (typeof value === 'string' && value !== '' && !isValidSize(value)) {
        setError(t('cameraSettings.badSize', { value }));
        return;
      }
    }

    setSaving(true);
    try {
      if (!isEmptyPatch(cameraSettingsPatch)) {
        const updated = await client.updateCameraSettings(camera.id, cameraSettingsPatch);
        if (updated) setView(updated);
      }
      if (!isEmptyPatch(soundPatch)) {
        const updated = await client.updateAudioSettings(
          camera.id,
          soundPatch as Partial<AudioSettings>,
        );
        setAudio(updated);
      }
      setNotice(t('cameraSettings.saved'));
      // Перечитываем: камера могла скорректировать значения (например,
      // привести размер кадра к поддерживаемому), и показывать надо то,
      // что она применила.
      await load();
    } catch (err) {
      setError(describeNetworkError(err));
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return (
      <View style={styles.container}>
        <View style={styles.centered}>
          <ActivityIndicator color={colors.primary} />
          <Text style={styles.centeredText}>{t('cameraSettings.loading')}</Text>
        </View>
      </View>
    );
  }

  const settings = view?.settings;

  return (
    <View style={styles.container}>
      <ScrollView contentContainerStyle={styles.body}>
        <Text style={styles.title}>{camera.name}</Text>
        <Text style={styles.subtitle}>
          {view?.device?.soc
            ? `${view.device.soc}${view.device.sensor ? ` · ${view.device.sensor}` : ''}`
            : camera.ip || t('cameraSettings.unknownDevice')}
          {view?.device?.firmware ? ` · ${view.device.firmware}` : ''}
        </Text>

        {readOnly && (
          <View style={styles.warning}>
            <Text style={styles.warningText}>
              {readOnlyReason || t('cameraSettings.readOnly')}
            </Text>
          </View>
        )}

        <View style={styles.tabs}>
          {(['camera', 'audio'] as const).map((value) => (
            <Pressable
              key={value}
              style={[styles.tab, tab === value && styles.tabActive]}
              onPress={() => setTab(value)}
            >
              <Text style={[styles.tabText, tab === value && styles.tabTextActive]}>
                {value === 'camera'
                  ? t('cameraSettings.tabCamera')
                  : t('cameraSettings.tabAudio')}
              </Text>
            </Pressable>
          ))}
        </View>

        {error && (
          <View style={styles.errorBox}>
            <Text style={styles.errorText}>{error}</Text>
          </View>
        )}
        {notice && (
          <View style={styles.noticeBox}>
            <Text style={styles.noticeText}>{notice}</Text>
          </View>
        )}

        {tab === 'camera' && settings && (
          <>
            <Text style={styles.section}>{t('cameraSettings.videoSection')}</Text>

            <Chips
              label={t('cameraSettings.mainCodec')}
              options={VIDEO_CODECS.map((value) => ({ value, label: value.toUpperCase() }))}
              value={String(draft.main_codec ?? '')}
              disabled={readOnly}
              onSelect={(value) => set('main_codec', value)}
            />
            <Chips
              label={t('cameraSettings.mainSize')}
              options={sizes(MAIN_SIZES, String(draft.main_size ?? ''))}
              value={String(draft.main_size ?? '')}
              disabled={readOnly}
              onSelect={(value) => set('main_size', value)}
            />
            <NumberRow
              label={t('cameraSettings.mainFps')}
              value={String(draft.main_fps ?? '')}
              disabled={readOnly}
              onChange={(value) => set('main_fps', value)}
            />
            <NumberRow
              label={t('cameraSettings.mainBitrate')}
              value={String(draft.main_bitrate ?? '')}
              hint={t('cameraSettings.bitrateHint')}
              disabled={readOnly}
              onChange={(value) => set('main_bitrate', value)}
            />

            <Chips
              label={t('cameraSettings.subEnabled')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.sub_enabled === false ? 'off' : 'on'}
              disabled={readOnly}
              onSelect={(value) => set('sub_enabled', value === 'on')}
            />
            <Chips
              label={t('cameraSettings.subSize')}
              options={sizes(SUB_SIZES, String(draft.sub_size ?? ''))}
              value={String(draft.sub_size ?? '')}
              disabled={readOnly}
              onSelect={(value) => set('sub_size', value)}
            />
            <NumberRow
              label={t('cameraSettings.subFps')}
              value={String(draft.sub_fps ?? '')}
              disabled={readOnly}
              onChange={(value) => set('sub_fps', value)}
            />

            <Text style={styles.section}>{t('cameraSettings.imageSection')}</Text>
            <Chips
              label={t('cameraSettings.mirror')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.mirror ? 'on' : 'off'}
              disabled={readOnly}
              onSelect={(value) => set('mirror', value === 'on')}
            />
            <Chips
              label={t('cameraSettings.flip')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.flip ? 'on' : 'off'}
              disabled={readOnly}
              onSelect={(value) => set('flip', value === 'on')}
            />

            <Text style={styles.section}>{t('cameraSettings.nightSection')}</Text>
            <Chips
              label={t('cameraSettings.colorToGray')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.night_color_to_gray ? 'on' : 'off'}
              disabled={readOnly}
              onSelect={(value) => set('night_color_to_gray', value === 'on')}
            />
            <Chips
              label={t('cameraSettings.irCut')}
              options={IR_CUT_MODES.map((value) => ({
                value,
                label: t(`cameraSettings.irCut_${value}`),
              }))}
              value={String(draft.night_ir_cut ?? '')}
              disabled={readOnly}
              onSelect={(value) => set('night_ir_cut', value)}
            />

            <Text style={styles.section}>{t('cameraSettings.osdSection')}</Text>
            <Chips
              label={t('cameraSettings.osdEnabled')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.osd_enabled ? 'on' : 'off'}
              disabled={readOnly}
              onSelect={(value) => set('osd_enabled', value === 'on')}
            />
            <Text style={styles.fieldLabel}>{t('cameraSettings.osdTemplate')}</Text>
            <TextInput
              style={[styles.input, readOnly && styles.inputDisabled]}
              value={String(draft.osd_template ?? '')}
              onChangeText={(value) => set('osd_template', value)}
              editable={!readOnly}
              autoCorrect={false}
              autoCapitalize="none"
              placeholder="openIPC %d.%m.%Y %H:%M:%S"
              placeholderTextColor={colors.textMuted}
            />
            <Text style={styles.hintText}>{t('cameraSettings.osdTemplateHint')}</Text>
            <Chips
              label={t('cameraSettings.osdSize')}
              options={[
                { value: '0', label: t('cameraSettings.osdSizeSmall') },
                { value: '1', label: t('cameraSettings.osdSizeMedium') },
                { value: '2', label: t('cameraSettings.osdSizeLarge') },
              ]}
              value={String(draft.osd_size ?? '')}
              disabled={readOnly}
              onSelect={(value) => set('osd_size', value)}
            />
          </>
        )}

        {tab === 'audio' && audio && (
          <>
            <Text style={styles.section}>{t('cameraSettings.audioSection')}</Text>
            <Chips
              label={t('cameraSettings.hasMicrophone')}
              options={[
                { value: 'on', label: t('cameraSettings.micYes') },
                { value: 'off', label: t('cameraSettings.micNo') },
              ]}
              value={draft.has_microphone ? 'on' : 'off'}
              onSelect={(value) => set('has_microphone', value === 'on')}
            />
            <Chips
              label={t('cameraSettings.audioEnabled')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.enabled ? 'on' : 'off'}
              onSelect={(value) => set('enabled', value === 'on')}
            />
            <Chips
              label={t('cameraSettings.volume')}
              options={['0', '25', '50', '75', '100'].map((value) => ({
                value,
                label: `${value}%`,
              }))}
              value={String(draft.volume ?? '')}
              onSelect={(value) => set('volume', value)}
            />
            <Chips
              label={t('cameraSettings.transcode')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.transcode ? 'on' : 'off'}
              onSelect={(value) => set('transcode', value === 'on')}
            />

            <Text style={styles.section}>{t('cameraSettings.detectionSection')}</Text>
            <Chips
              label={t('cameraSettings.detectAudio')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.detect_audio ? 'on' : 'off'}
              onSelect={(value) => set('detect_audio', value === 'on')}
            />
            <NumberRow
              label={t('cameraSettings.audioThreshold')}
              value={String(draft.audio_threshold ?? '')}
              hint={t('cameraSettings.audioThresholdHint')}
              onChange={(value) => set('audio_threshold', value)}
            />

            <Text style={styles.section}>{t('cameraSettings.speakerSection')}</Text>
            <Chips
              label={t('cameraSettings.speakerEnabled')}
              options={[
                { value: 'on', label: t('common.on') },
                { value: 'off', label: t('common.off') },
              ]}
              value={draft.speaker_enabled ? 'on' : 'off'}
              onSelect={(value) => set('speaker_enabled', value === 'on')}
            />
            <Text style={styles.hintText}>{t('cameraSettings.speakerHint')}</Text>
          </>
        )}

        {tab === 'audio' && !audio && (
          <Text style={styles.hintText}>{t('cameraSettings.audioUnavailable')}</Text>
        )}
      </ScrollView>

      <View style={styles.footer}>
        <Pressable
          style={[styles.button, styles.buttonPrimary, (saving || readOnly) && styles.buttonDisabled]}
          onPress={() => void save()}
          disabled={saving || readOnly}
        >
          <Text style={styles.buttonText}>
            {saving ? t('cameraSettings.saving') : t('cameraSettings.save')}
          </Text>
        </Pressable>
        <Pressable style={[styles.button, styles.buttonBack]} onPress={onBack}>
          <Text style={styles.buttonText}>{t('cameraSettings.back')}</Text>
        </Pressable>
      </View>
    </View>
  );
}

/**
 * Приводит значение-перечисление к целому виду.
 *
 * Прошивка отдаёт размер OSD как «1.0», а не «1». Сравнение с черновиком
 * шло бы по строке, и каждое сохранение отправляло бы «1» поверх «1.0» —
 * то есть перезаписывало бы настройку, которую никто не менял.
 */
function normalizeChoice(value: string | undefined): string | undefined {
  if (value === undefined || value === '') return value;
  const number = Number(value);
  return Number.isFinite(number) ? String(number) : value;
}

/** Типовые размеры кадра плюс текущий, если он не входит в список. */
function sizes(
  base: readonly string[],
  current: string,
): Array<{ value: string; label: string }> {
  const all = current && !base.includes(current) ? [current, ...base] : [...base];
  return all.map((value) => ({ value, label: value }));
}

function Chips({
  label,
  options,
  value,
  onSelect,
  disabled,
}: {
  label: string;
  options: Array<{ value: string; label: string }>;
  value: string;
  onSelect: (value: string) => void;
  disabled?: boolean;
}) {
  return (
    <View style={styles.field}>
      <Text style={styles.fieldLabel}>{label}</Text>
      <View style={styles.chips}>
        {options.map((option) => {
          const active = option.value === value;
          return (
            <Pressable
              key={option.value}
              style={[styles.chip, active && styles.chipActive, disabled && styles.chipDisabled]}
              onPress={() => onSelect(option.value)}
              disabled={disabled}
            >
              <Text style={[styles.chipText, active && styles.chipTextActive]}>
                {option.label}
              </Text>
            </Pressable>
          );
        })}
      </View>
    </View>
  );
}

function NumberRow({
  label,
  value,
  hint,
  onChange,
  disabled,
}: {
  label: string;
  value: string;
  hint?: string;
  onChange: (value: string) => void;
  disabled?: boolean;
}) {
  return (
    <View style={styles.field}>
      <Text style={styles.fieldLabel}>{label}</Text>
      <TextInput
        style={[styles.input, disabled && styles.inputDisabled]}
        value={value}
        onChangeText={onChange}
        editable={!disabled}
        keyboardType="numbers-and-punctuation"
      />
      {hint ? <Text style={styles.hintText}>{hint}</Text> : null}
    </View>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: colors.background },
  body: { padding: spacing.lg, paddingBottom: spacing.xl, gap: spacing.sm },
  title: { fontSize: 22, fontWeight: '700', color: colors.text },
  subtitle: { fontSize: 12, color: colors.textSecondary, marginBottom: spacing.sm },

  tabs: { flexDirection: 'row', gap: spacing.sm, marginBottom: spacing.sm },
  tab: {
    flex: 1,
    alignItems: 'center',
    paddingVertical: spacing.sm,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  tabActive: { borderColor: colors.primary, backgroundColor: `${colors.primary}22` },
  tabText: { fontSize: 13, color: colors.textSecondary },
  tabTextActive: { color: colors.text, fontWeight: '600' },

  section: {
    fontSize: 12,
    fontWeight: '700',
    color: colors.textMuted,
    textTransform: 'uppercase',
    marginTop: spacing.lg,
  },
  field: { gap: spacing.xs },
  fieldLabel: { fontSize: 13, color: colors.textSecondary },
  chips: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  chip: {
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.sm,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    backgroundColor: colors.surface,
  },
  chipActive: { borderColor: colors.primary, backgroundColor: `${colors.primary}22` },
  chipDisabled: { opacity: 0.5 },
  chipText: { fontSize: 13, color: colors.textSecondary },
  chipTextActive: { color: colors.text, fontWeight: '600' },

  input: {
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
    color: colors.text,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    fontSize: 14,
  },
  inputDisabled: { opacity: 0.5 },
  hintText: { fontSize: 11, color: colors.textMuted, lineHeight: 16 },

  warning: {
    borderWidth: 1,
    borderColor: colors.warning,
    backgroundColor: 'rgba(245,158,11,0.12)',
    borderRadius: radius.md,
    padding: spacing.md,
  },
  warningText: { color: colors.text, fontSize: 13, lineHeight: 19 },
  errorBox: {
    borderWidth: 1,
    borderColor: colors.danger,
    backgroundColor: 'rgba(239,68,68,0.12)',
    borderRadius: radius.md,
    padding: spacing.md,
  },
  errorText: { color: colors.text, fontSize: 13 },
  noticeBox: {
    borderWidth: 1,
    borderColor: colors.success,
    backgroundColor: `${colors.primary}22`,
    borderRadius: radius.md,
    padding: spacing.md,
  },
  noticeText: { color: colors.text, fontSize: 13 },

  footer: {
    flexDirection: 'row',
    gap: spacing.sm,
    padding: spacing.lg,
    borderTopWidth: 1,
    borderTopColor: colors.border,
  },
  button: {
    flex: 1,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.md,
    paddingVertical: spacing.md,
    alignItems: 'center',
  },
  buttonPrimary: { borderColor: colors.primary, backgroundColor: `${colors.primary}22` },
  buttonBack: { borderColor: colors.primary },
  buttonDisabled: { opacity: 0.5 },
  buttonText: { color: colors.text, fontSize: 14, fontWeight: '600' },

  centered: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: spacing.md },
  centeredText: { color: colors.textSecondary, fontSize: 14 },
});
