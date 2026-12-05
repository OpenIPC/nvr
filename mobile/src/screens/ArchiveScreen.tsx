import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ActivityIndicator,
  BackHandler,
  FlatList,
  Linking,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import Video, { VideoRef } from 'react-native-video';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { dateLocale } from '../i18n';
import { useApp } from '../state/AppContext';
import { describeNetworkError } from '../net/api';
import { joinUrl } from '../net/address';
import { buildClipUrl, clipFileName } from '../net/clip';
import ArchiveTimeline, { startOfLocalDay } from '../components/ArchiveTimeline';
import { colors, radius, spacing, triggerColors } from '../theme';
import type { Camera, Recording } from '../types';

/** Сколько записей запрашивать за раз. */
const PAGE_SIZE = 20;

/**
 * Причины записи для фильтра.
 *
 * Значения совпадают с trigger_type в базе: фильтрация идёт на сервере,
 * и придумывать свои названия нельзя — иначе выбор в телефоне перестанет
 * совпадать с тем, что видно в веб-интерфейсе.
 */
const TRIGGERS: Array<{ value: string | null; labelKey: string }> = [
  { value: null, labelKey: 'archive.filterAll' },
  { value: 'object', labelKey: 'archive.filterObject' },
  { value: 'line', labelKey: 'archive.filterLine' },
  { value: 'face', labelKey: 'archive.filterFace' },
  { value: 'plate', labelKey: 'archive.filterPlate' },
  { value: 'acs', labelKey: 'archive.filterAcs' },
  { value: 'manual', labelKey: 'archive.filterManual' },
  { value: 'always', labelKey: 'archive.filterAlways' },
];

/**
 * Названия причин записи в строке списка.
 *
 * Ключи совпадают с trigger_type; неизвестное значение показывается как
 * пришло с сервера.
 */
const TRIGGER_LABEL_KEYS: Record<string, string> = {
  face: 'archive.triggerFace',
  plate: 'archive.triggerPlate',
  line: 'archive.triggerLine',
  object: 'archive.triggerObject',
  acs: 'archive.triggerAcs',
  audio: 'archive.triggerAudio',
  always: 'archive.triggerAlways',
  manual: 'archive.triggerManual',
};

/** Приводит длительность в секундах к виду «5:03». */
function formatDuration(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds));
  const minutes = Math.floor(total / 60);
  const rest = total % 60;
  return `${minutes}:${rest.toString().padStart(2, '0')}`;
}

/**
 * Время с десятыми долями: «0:05.3».
 *
 * Границы фрагмента нужны точнее секунды: оператор отмечает кадр, а их
 * в секунде двадцать пять — целых секунд не хватает, чтобы показать, что
 * отмечено именно то, что он видел.
 */
function formatClockFine(seconds: number): string {
  const total = Math.max(0, seconds);
  const minutes = Math.floor(total / 60);
  const rest = total - minutes * 60;
  return `${minutes}:${rest.toFixed(1).padStart(4, '0')}`;
}

/** Приводит размер файла к читаемому виду. */
function formatSize(bytes: number, t: TFunction): string {
  if (bytes >= 1e9) return `${(bytes / 1e9).toFixed(2)} ${t('archive.unitGB')}`;
  if (bytes >= 1e6) return `${(bytes / 1e6).toFixed(1)} ${t('archive.unitMB')}`;
  if (bytes >= 1e3) return `${(bytes / 1e3).toFixed(0)} ${t('archive.unitKB')}`;
  return `${bytes} ${t('archive.unitB')}`;
}

/** Дата и время записи в местном времени телефона. */
function formatDateTime(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleString(dateLocale(), {
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

/**
 * Архив записей.
 *
 * Список можно сузить до одной камеры: при открытии из карточки камеры
 * показываются только её записи. Полный архив открывается кнопкой из
 * списка камер.
 */
export default function ArchiveScreen({
  camera,
  onBack,
}: {
  camera?: Camera;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { client, current, token } = useApp();
  const [recordings, setRecordings] = useState<Recording[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [playing, setPlaying] = useState<Recording | null>(null);
  const [playError, setPlayError] = useState<string | null>(null);

  // Положение воспроизведения и границы будущего фрагмента в секундах от
  // начала записи. Метки ставятся по текущему кадру: оператор видит нужный
  // момент и нажимает «Начало», а не вводит время руками.
  const [position, setPosition] = useState(0);
  const [markStart, setMarkStart] = useState<number | null>(null);
  const [markEnd, setMarkEnd] = useState<number | null>(null);
  const [clipError, setClipError] = useState<string | null>(null);
  const [clipBusy, setClipBusy] = useState(false);
  const videoRef = useRef<VideoRef>(null);

  // «Назад» системы закрывает открытую запись, как и кнопка в плеере: иначе
  // роутер ушёл бы со всего архива и список записей с фильтрами пропал бы.
  useEffect(() => {
    if (!playing) return;
    const subscription = BackHandler.addEventListener('hardwareBackPress', () => {
      setPlaying(null);
      return true;
    });
    return () => subscription.remove();
  }, [playing]);
  // Фильтр по камере: пусто — весь архив.
  const [cameraFilter, setCameraFilter] = useState<string | null>(
    camera?.id ?? null,
  );
  const [cameras, setCameras] = useState<Camera[]>([]);
  // Причина записи: объект, номер, пересечение линии, СКУД и т. п.
  // Пусто — все причины. Сервер фильтрует по trigger_type, поэтому
  // список не приходится сужать на телефоне.
  const [triggerFilter, setTriggerFilter] = useState<string | null>(null);
  // Поиск по расшифровке события: номер машины, имя человека, класс.
  const [searchInput, setSearchInput] = useState('');
  const [searchQuery, setSearchQuery] = useState('');

  // Лента суток: список отвечает на вопрос «что записалось», а лента —
  // когда шла запись и где в сутках провалы. Это разные вопросы, поэтому
  // на экране два режима, и данные у них разные: список — по страницам,
  // лента — все записи выбранного дня сразу.
  const [mode, setMode] = useState<'list' | 'timeline'>('list');
  const [day, setDay] = useState<Date>(() => startOfLocalDay(new Date()));
  const [dayRecords, setDayRecords] = useState<Recording[]>([]);
  const [dayLoading, setDayLoading] = useState(false);
  const [dayError, setDayError] = useState<string | null>(null);

  const load = useCallback(
    async (targetPage: number, silent = false) => {
      if (!client) return;
      if (!silent) setLoading(true);
      try {
        const result = await client.listRecordings({
          cameraId: cameraFilter ?? undefined,
          trigger: triggerFilter ?? undefined,
          search: searchQuery || undefined,
          page: targetPage,
          pageSize: PAGE_SIZE,
        });
        // На первой странице заменяем список, на следующих — добавляем:
        // так работает подгрузка при прокрутке.
        setRecordings((prev) =>
          targetPage === 1 ? result.recordings : [...prev, ...result.recordings],
        );
        setTotal(result.total);
        setPage(targetPage);
        setError(null);
      } catch (err) {
        setError(describeNetworkError(err));
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [client, cameraFilter, triggerFilter, searchQuery],
  );

  // Список камер нужен для фильтра. Если экран открыт из карточки, список
  // всё равно запрашиваем: пользователь может захотеть посмотреть архив
  // другой камеры, не выходя из экрана.
  useEffect(() => {
    if (!client) return;
    let cancelled = false;
    (async () => {
      try {
        const list = await client.listCameras();
        if (!cancelled) setCameras(list);
      } catch {
        // Ошибку списка камер здесь не показываем: архив важнее, а фильтр
        // без списка просто останется недоступным.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [client]);

  useEffect(() => {
    void load(1);
  }, [load]);

  // Поиск с задержкой: запрос на каждую букву заставлял бы сервер
  // перечитывать архив на каждом нажатии, а результат всё равно
  // показывался бы с миганием списка.
  useEffect(() => {
    const timer = setTimeout(() => {
      setSearchQuery(searchInput.trim());
    }, 400);
    return () => clearTimeout(timer);
  }, [searchInput]);

  /**
   * Адрес файла записи.
   *
   * Сервер отдаёт относительную ссылку намеренно (подписанная ссылка MinIO
   * ломается при доступе с другого адреса), поэтому приклеиваем адрес
   * выбранного сервера. Токен идёт в query: плеер не шлёт заголовки.
   */
  const playbackUrl = useMemo(() => {
    if (!playing?.url || !token) return null;
    const full = joinUrl(current?.baseUrl ?? '', playing.url);
    const separator = full.includes('?') ? '&' : '?';
    return `${full}${separator}jwt=${encodeURIComponent(token)}`;
  }, [playing, token, current]);

  const openRecording = (recording: Recording) => {
    if (!recording.url) {
      setError(t('archive.noFileLink'));
      return;
    }
    setPlayError(null);
    // Метки принадлежат записи: у следующей записи своё начало отсчёта,
    // и старые секунды означали бы совсем другие кадры.
    setPosition(0);
    setMarkStart(null);
    setMarkEnd(null);
    setClipError(null);
    setPlaying(recording);
  };

  const onEndReached = () => {
    // Подгружаем следующую страницу, только если она есть.
    if (!loading && recordings.length < total) {
      void load(page + 1, true);
    }
  };

  /**
   * Читает все записи выбранных суток.
   *
   * Лента показывает сутки целиком, поэтому постраничная подгрузка не
   * годится: пока оператор крутит список часов, дописывать записи в
   * середину дня было бы некуда. Сутки — это несколько сотен записей
   * (на стенде 280), поэтому читаем страницами по сто с пределом в 800:
   * больше на телефоне всё равно не различить на ленте.
   */
  const loadDay = useCallback(
    async (target: Date) => {
      if (!client) return;
      setDayLoading(true);
      try {
        const from = startOfLocalDay(target);
        const to = new Date(from.getTime());
        to.setDate(to.getDate() + 1);

        let collected: Recording[] = [];
        let pageNumber = 1;
        while (collected.length < 800) {
          const result = await client.listRecordings({
            cameraId: cameraFilter ?? undefined,
            from: from.toISOString(),
            to: to.toISOString(),
            page: pageNumber,
            pageSize: 100,
          });
          collected = collected.concat(result.recordings);
          if (result.recordings.length < 100 || collected.length >= result.total) {
            break;
          }
          pageNumber += 1;
        }

        setDayRecords(collected);
        setDayError(null);
      } catch (err) {
        setDayError(describeNetworkError(err));
      } finally {
        setDayLoading(false);
      }
    },
    [client, cameraFilter],
  );

  useEffect(() => {
    if (mode !== 'timeline') return;
    void loadDay(day);
  }, [mode, day, loadDay]);

  // Сегодняшнюю ленту вперёд листать некуда: записей из будущего нет, а
  // пустые сутки только сбивают с толку.
  const isToday = startOfLocalDay(new Date()).getTime() === day.getTime();

  if (playing) {
    const isHevc = (playing.codec || '').toLowerCase().includes('h265')
      || (playing.codec || '').toLowerCase().includes('hevc');

    const clipFrom = markStart;
    const clipTo = markEnd;
    const clipLength = clipFrom != null && clipTo != null ? clipTo - clipFrom : 0;
    // Кадр — это 1/25 секунды. Фрагмент короче двух кадров сервер вырежет,
    // но смотреть в нём будет нечего, поэтому кнопка сразу недоступна.
    const clipReady = clipFrom != null && clipTo != null && clipLength >= 0.08;

    const putStartMark = () => {
      setMarkStart(position);
      // Конец раньше начала — не границы фрагмента, а недоразумение:
      // сбрасываем его, чтобы загрузка не ушла с перевёрнутым диапазоном.
      setMarkEnd((prev) => (prev != null && prev <= position ? null : prev));
      setClipError(null);
    };

    const putEndMark = () => {
      setMarkEnd(position);
      setMarkStart((prev) => (prev != null && prev >= position ? null : prev));
      setClipError(null);
    };

    const saveClip = async () => {
      if (clipFrom == null || clipTo == null) return;
      if (!token || !playing.file_path) {
        setClipError(t('archive.noFileLink'));
        return;
      }
      setClipBusy(true);
      setClipError(null);
      try {
        const url = buildClipUrl(current?.baseUrl ?? '', {
          path: playing.file_path,
          from: clipFrom,
          to: clipTo,
          name: clipFileName(
            playing.camera_name || camera?.name || t('archive.camera'),
            playing.start_time,
            clipFrom,
            clipTo,
          ),
          token,
        });
        // Режет сервер, а файл открывает система: браузер сохранит mp4 в
        // загрузки, откуда его можно переслать. Своей загрузки в приложении
        // нет — для неё нужен модуль файловой системы, а вырезать всё равно
        // дешевле на сервере, где уже есть ffmpeg.
        const supported = await Linking.canOpenURL(url).catch(() => false);
        if (!supported) {
          setClipError(t('archive.clipOpenFailed'));
          return;
        }
        await Linking.openURL(url);
      } catch (err) {
        setClipError(describeNetworkError(err));
      } finally {
        setClipBusy(false);
      }
    };

    return (
      <View style={styles.container}>
        <View style={styles.playerBox}>
          {playbackUrl ? (
            <Video
              ref={videoRef}
              source={{ uri: playbackUrl }}
              style={styles.player}
              resizeMode="contain"
              controls
              paused={false}
              progressUpdateInterval={250}
              onProgress={(data) => setPosition(data.currentTime)}
              onError={(event) => {
                const message =
                  event?.error?.errorString
                  || event?.error?.localizedDescription
                  || '';
                // HEVC — частая причина отказа: не все телефоны умеют его
                // декодировать, и браузер в веб-интерфейсе падает так же.
                setPlayError(
                  isHevc
                    ? t('archive.hevcUnsupported')
                    : message || t('archive.playbackFailed'),
                );
              }}
            />
          ) : (
            <View style={styles.playerPlaceholder}>
              <Text style={styles.placeholderText}>
                {t('archive.fileLinkUnavailable')}
              </Text>
            </View>
          )}
        </View>

        {playError && (
          <View style={styles.warning}>
            <Text style={styles.warningText}>{playError}</Text>
          </View>
        )}

        <ScrollView contentContainerStyle={styles.playerInfo}>
          <Text style={styles.recordTitle}>
            {playing.camera_name || camera?.name || t('archive.recording')}
          </Text>
          <Text style={styles.recordMeta}>
            {formatDateTime(playing.start_time)} ·{' '}
            {formatDuration(playing.duration)} · {formatSize(playing.file_size, t)}
          </Text>
          {playing.resolution && (
            <Text style={styles.recordMeta}>
              {playing.resolution}
              {playing.codec ? ` · ${playing.codec.toUpperCase()}` : ''}
            </Text>
          )}
        </ScrollView>

        {/* Фрагмент отмечается по текущему кадру: нажать в тот момент,
            который нужно показать. Ручной ввод времени здесь был бы
            издевательством над оператором, который разбирает событие. */}
        <View style={styles.clipBox}>
          <View style={styles.clipRow}>
            <Pressable
              style={styles.clipMark}
              onPress={putStartMark}
              disabled={!playbackUrl}
            >
              <Text style={styles.clipMarkText}>
                {clipFrom != null
                  ? t('archive.markStartAt', { time: formatClockFine(clipFrom) })
                  : t('archive.markStart')}
              </Text>
            </Pressable>
            <Pressable
              style={styles.clipMark}
              onPress={putEndMark}
              disabled={!playbackUrl}
            >
              <Text style={styles.clipMarkText}>
                {clipTo != null
                  ? t('archive.markEndAt', { time: formatClockFine(clipTo) })
                  : t('archive.markEnd')}
              </Text>
            </Pressable>
            <Pressable
              style={styles.clipMark}
              onPress={() => {
                setMarkStart(null);
                setMarkEnd(null);
                setClipError(null);
              }}
              disabled={clipFrom == null && clipTo == null}
            >
              <Text style={styles.clipMarkText}>{t('archive.markClear')}</Text>
            </Pressable>
          </View>

          <Text style={styles.clipRange}>
            {clipReady
              ? t('archive.clipRange', {
                  from: formatClockFine(clipFrom ?? 0),
                  to: formatClockFine(clipTo ?? 0),
                  length: clipLength.toFixed(1),
                })
              : t('archive.clipHint')}
          </Text>

          {clipError && <Text style={styles.clipError}>{clipError}</Text>}

          <Pressable
            style={[styles.clipSave, !clipReady && styles.clipSaveDisabled]}
            disabled={!clipReady || clipBusy}
            onPress={() => {
              void saveClip();
            }}
          >
            <Text style={styles.clipSaveText}>
              {clipBusy ? t('archive.clipSaving') : t('archive.clipSave')}
            </Text>
          </Pressable>
        </View>

        <Pressable
          style={styles.backButton}
          onPress={() => {
            setPlaying(null);
            setPlayError(null);
          }}
        >
          <Text style={styles.backButtonText}>{t('archive.backToList')}</Text>
        </Pressable>
      </View>
    );
  }

  return (
    <View style={styles.container}>
      <View style={styles.header}>
        <Text style={styles.title}>{t('archive.title')}</Text>
        <Text style={styles.subtitle}>
          {cameraFilter
            ? cameras.find((c) => c.id === cameraFilter)?.name
              || t('archive.oneCamera')
            : t('archive.allCameras')}{' '}
          · {t('archive.recordCount', { count: total })}
        </Text>
      </View>

      {cameras.length > 0 && (
        <ScrollView
          horizontal
          showsHorizontalScrollIndicator={false}
          contentContainerStyle={styles.filters}
        >
          <Pressable
            style={[styles.chip, !cameraFilter && styles.chipActive]}
            onPress={() => setCameraFilter(null)}
          >
            <Text
              style={[styles.chipText, !cameraFilter && styles.chipTextActive]}
            >
              {t('archive.allCameras')}
            </Text>
          </Pressable>
          {cameras.map((item) => (
            <Pressable
              key={item.id}
              style={[
                styles.chip,
                cameraFilter === item.id && styles.chipActive,
              ]}
              onPress={() => setCameraFilter(item.id)}
            >
              <Text
                style={[
                  styles.chipText,
                  cameraFilter === item.id && styles.chipTextActive,
                ]}
                numberOfLines={1}
              >
                {item.name}
              </Text>
            </Pressable>
          ))}
        </ScrollView>
      )}

      {/* Поиск по расшифровке события: номер, имя человека, класс.
          Сервер ищет по trigger_detail, поэтому запрос не зависит от
          того, сколько записей уже загружено на телефон. */}
      <View style={styles.searchRow}>
        <TextInput
          style={styles.searchInput}
          value={searchInput}
          onChangeText={setSearchInput}
          placeholder={t('archive.searchPlaceholder')}
          placeholderTextColor={colors.textMuted}
          autoCorrect={false}
          autoCapitalize="none"
          returnKeyType="search"
        />
        {searchInput ? (
          <Pressable
            style={styles.searchClear}
            onPress={() => setSearchInput('')}
          >
            <Text style={styles.searchClearText}>×</Text>
          </Pressable>
        ) : null}
      </View>

      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={styles.filters}
      >
        {TRIGGERS.map((item) => {
          const active = triggerFilter === item.value;
          return (
            <Pressable
              key={item.value ?? 'all'}
              style={[styles.chip, active && styles.chipActive]}
              onPress={() => setTriggerFilter(item.value)}
            >
              <Text style={[styles.chipText, active && styles.chipTextActive]}>
                {t(item.labelKey)}
              </Text>
            </Pressable>
          );
        })}
      </ScrollView>

      {/* Два режима: список отвечает «что записалось», лента — «когда шла
          запись и где провалы». На телефоне они мешают друг другу, поэтому
          переключаются, а не стоят рядом. */}
      <View style={styles.modeRow}>
        {(['list', 'timeline'] as const).map((value) => (
          <Pressable
            key={value}
            style={[styles.modeTab, mode === value && styles.modeTabActive]}
            onPress={() => setMode(value)}
          >
            <Text
              style={[
                styles.modeText,
                mode === value && styles.modeTextActive,
              ]}
            >
              {value === 'list' ? t('archive.modeList') : t('archive.modeTimeline')}
            </Text>
          </Pressable>
        ))}
      </View>

      {error && (
        <View style={styles.errorBox}>
          <Text style={styles.errorText}>{error}</Text>
        </View>
      )}

      {mode === 'list' ? (
      <FlatList
        data={recordings}
        keyExtractor={(item) => item.id}
        contentContainerStyle={styles.list}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            onRefresh={() => {
              setRefreshing(true);
              void load(1, true);
            }}
            tintColor={colors.textSecondary}
          />
        }
        onEndReached={onEndReached}
        onEndReachedThreshold={0.4}
        ListEmptyComponent={
          loading ? (
            <View style={styles.centered}>
              <ActivityIndicator color={colors.primary} />
              <Text style={styles.centeredText}>{t('archive.loading')}</Text>
            </View>
          ) : (
            <View style={styles.centered}>
              <Text style={styles.centeredText}>{t('archive.empty')}</Text>
            </View>
          )
        }
        ListFooterComponent={
          loading && recordings.length > 0 ? (
            <ActivityIndicator
              color={colors.textSecondary}
              style={styles.footerLoader}
            />
          ) : null
        }
        renderItem={({ item }) => {
          const trigger = item.trigger_type || 'object';
          const triggerColor = triggerColors[trigger] || colors.textSecondary;
          return (
            <Pressable style={styles.record} onPress={() => openRecording(item)}>
              <View style={styles.recordLeft}>
                <Text style={styles.recordTime}>
                  {formatDateTime(item.start_time)}
                </Text>
                <Text style={styles.recordCamera} numberOfLines={1}>
                  {item.camera_name || t('archive.camera')}
                </Text>
                <View style={styles.recordBadges}>
                  <View
                    style={[
                      styles.triggerBadge,
                      {
                        borderColor: triggerColor,
                        backgroundColor: `${triggerColor}22`,
                      },
                    ]}
                  >
                    <Text style={[styles.triggerText, { color: triggerColor }]}>
                      {TRIGGER_LABEL_KEYS[trigger] ? t(TRIGGER_LABEL_KEYS[trigger]) : trigger}
                    </Text>
                  </View>
                  {item.trigger_detail ? (
                    <Text style={styles.triggerDetail} numberOfLines={1}>
                      {item.trigger_detail}
                    </Text>
                  ) : null}
                </View>
              </View>

              <View style={styles.recordRight}>
                <Text style={styles.recordDuration}>
                  {formatDuration(item.duration)}
                </Text>
                <Text style={styles.recordSize}>
                  {formatSize(item.file_size, t)}
                </Text>
              </View>
            </Pressable>
          );
        }}
      />
      ) : (
        <ScrollView contentContainerStyle={styles.timelineBody}>
          <View style={styles.dayRow}>
            <Pressable
              style={styles.dayButton}
              onPress={() => {
                const prev = new Date(day.getTime());
                prev.setDate(prev.getDate() - 1);
                setDay(startOfLocalDay(prev));
              }}
            >
              <Text style={styles.dayButtonText}>‹</Text>
            </Pressable>

            <Pressable
              style={styles.dayLabelBox}
              onPress={() => setDay(startOfLocalDay(new Date()))}
            >
              <Text style={styles.dayLabel}>
                {day.toLocaleDateString(dateLocale(), {
                  weekday: 'short',
                  day: '2-digit',
                  month: '2-digit',
                })}
              </Text>
            </Pressable>

            <Pressable
              style={[styles.dayButton, isToday && styles.dayButtonOff]}
              disabled={isToday}
              onPress={() => {
                const next = new Date(day.getTime());
                next.setDate(next.getDate() + 1);
                setDay(startOfLocalDay(next));
              }}
            >
              <Text style={styles.dayButtonText}>›</Text>
            </Pressable>
          </View>

          {dayError && (
            <View style={styles.errorBox}>
              <Text style={styles.errorText}>{dayError}</Text>
            </View>
          )}

          {dayLoading ? (
            <View style={styles.centered}>
              <ActivityIndicator color={colors.primary} />
              <Text style={styles.centeredText}>{t('archive.loading')}</Text>
            </View>
          ) : (
            <ArchiveTimeline
              day={day}
              recordings={dayRecords}
              onOpen={openRecording}
            />
          )}
        </ScrollView>
      )}

      <Pressable style={styles.backButton} onPress={onBack}>
        <Text style={styles.backButtonText}>{t('archive.toCameras')}</Text>
      </Pressable>
    </View>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: colors.background },
  header: { padding: spacing.lg, paddingBottom: spacing.sm },
  title: { fontSize: 26, fontWeight: '700', color: colors.text },
  subtitle: { fontSize: 13, color: colors.textSecondary, marginTop: spacing.xs },

  filters: { paddingHorizontal: spacing.lg, gap: spacing.sm, paddingBottom: spacing.sm },
  modeRow: {
    flexDirection: 'row',
    marginHorizontal: spacing.lg,
    marginBottom: spacing.sm,
    gap: spacing.sm,
  },
  modeTab: {
    flex: 1,
    alignItems: 'center',
    paddingVertical: spacing.sm,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  modeTabActive: {
    borderColor: colors.primary,
    backgroundColor: `${colors.primary}22`,
  },
  modeText: { fontSize: 13, color: colors.textSecondary },
  modeTextActive: { color: colors.text, fontWeight: '600' },

  timelineBody: { paddingBottom: spacing.lg },
  dayRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    marginHorizontal: spacing.lg,
    marginBottom: spacing.sm,
  },
  dayButton: {
    width: 40,
    height: 40,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  dayButtonOff: { opacity: 0.35 },
  dayButtonText: { fontSize: 20, color: colors.text },
  dayLabelBox: {
    flex: 1,
    alignItems: 'center',
    paddingVertical: spacing.sm,
  },
  dayLabel: { fontSize: 15, fontWeight: '600', color: colors.text },
  searchRow: {
    flexDirection: 'row',
    alignItems: 'center',
    marginHorizontal: spacing.lg,
    marginBottom: spacing.sm,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
    paddingHorizontal: spacing.md,
  },
  searchInput: {
    flex: 1,
    color: colors.text,
    fontSize: 14,
    paddingVertical: spacing.md,
  },
  searchClear: {
    paddingHorizontal: spacing.sm,
    paddingVertical: spacing.xs,
  },
  searchClearText: {
    color: colors.textSecondary,
    fontSize: 20,
    lineHeight: 22,
  },
  chip: {
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: 999,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    backgroundColor: colors.surface,
    maxWidth: 180,
  },
  chipActive: { borderColor: colors.primary, backgroundColor: `${colors.primary}22` },
  chipText: { fontSize: 13, color: colors.textSecondary },
  chipTextActive: { color: colors.text, fontWeight: '600' },

  list: { padding: spacing.lg, paddingTop: spacing.sm, gap: spacing.sm },
  record: {
    flexDirection: 'row',
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    padding: spacing.md,
    gap: spacing.md,
  },
  recordLeft: { flex: 1, gap: spacing.xs },
  recordTime: { fontSize: 14, fontWeight: '600', color: colors.text },
  recordCamera: { fontSize: 12, color: colors.textSecondary },
  recordBadges: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm, marginTop: 2 },
  triggerBadge: {
    borderWidth: 1,
    borderRadius: radius.sm,
    paddingHorizontal: spacing.sm,
    paddingVertical: 1,
  },
  triggerText: { fontSize: 10, fontWeight: '600' },
  triggerDetail: { fontSize: 11, color: colors.textMuted, flexShrink: 1 },
  recordRight: { alignItems: 'flex-end', justifyContent: 'center' },
  recordDuration: { fontSize: 14, fontWeight: '600', color: colors.text },
  recordSize: { fontSize: 11, color: colors.textMuted, marginTop: 2 },

  playerBox: { width: '100%', aspectRatio: 16 / 9, backgroundColor: '#000' },
  player: { width: '100%', height: '100%' },
  playerPlaceholder: { flex: 1, alignItems: 'center', justifyContent: 'center' },
  placeholderText: { color: colors.textSecondary, fontSize: 14 },

  warning: {
    margin: spacing.lg,
    marginBottom: 0,
    backgroundColor: 'rgba(245,158,11,0.12)',
    borderWidth: 1,
    borderColor: colors.warning,
    borderRadius: radius.md,
    padding: spacing.md,
  },
  warningText: { color: colors.text, fontSize: 13, lineHeight: 19 },
  playerInfo: { padding: spacing.lg, gap: spacing.xs },
  recordTitle: { fontSize: 18, fontWeight: '700', color: colors.text },
  recordMeta: { fontSize: 13, color: colors.textSecondary },

  clipBox: {
    marginHorizontal: spacing.lg,
    marginBottom: spacing.md,
    padding: spacing.md,
    gap: spacing.sm,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
  },
  clipRow: { flexDirection: 'row', gap: spacing.sm },
  clipMark: {
    flex: 1,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.sm,
    paddingVertical: spacing.sm,
    alignItems: 'center',
  },
  clipMarkText: { fontSize: 12, color: colors.text, fontWeight: '600' },
  clipRange: { fontSize: 12, color: colors.textSecondary },
  clipError: { fontSize: 12, color: colors.danger },
  clipSave: {
    borderWidth: 1,
    borderColor: colors.primary,
    backgroundColor: `${colors.primary}22`,
    borderRadius: radius.md,
    paddingVertical: spacing.md,
    alignItems: 'center',
  },
  clipSaveDisabled: { opacity: 0.45 },
  clipSaveText: { fontSize: 14, color: colors.text, fontWeight: '600' },

  backButton: {
    margin: spacing.lg,
    borderWidth: 1,
    borderColor: colors.primary,
    borderRadius: radius.md,
    paddingVertical: spacing.md,
    alignItems: 'center',
  },
  backButtonText: { color: colors.text, fontSize: 15, fontWeight: '500' },

  errorBox: {
    marginHorizontal: spacing.lg,
    marginBottom: spacing.sm,
    backgroundColor: 'rgba(239,68,68,0.12)',
    borderWidth: 1,
    borderColor: colors.danger,
    borderRadius: radius.md,
    padding: spacing.md,
  },
  errorText: { color: colors.text, fontSize: 13 },
  centered: {
    alignItems: 'center',
    justifyContent: 'center',
    paddingVertical: spacing.xxl,
    gap: spacing.md,
  },
  centeredText: { color: colors.textSecondary, fontSize: 14 },
  footerLoader: { paddingVertical: spacing.lg },
});
