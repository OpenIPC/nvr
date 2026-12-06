import React, { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  FlatList,
  Image,
  Linking,
  Pressable,
  RefreshControl,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { useTranslation } from 'react-i18next';

import Video from 'react-native-video';

import { useApp } from '../state/AppContext';
import { describeNetworkError } from '../net/api';
import { joinUrl } from '../net/address';
import { colors, radius, spacing } from '../theme';
import {
  describeEventTime,
  describeMatch,
  describeObjectClass,
  describeTriggers,
  eventOffsetSec,
  type DetectionEvent,
} from '../events';
import type { Recording } from '../types';

/**
 * Лента событий детекции.
 *
 * Отдельный экран, а не часть архива: архив отвечает на вопрос «какое видео
 * есть», а лента — «что произошло». Оператору с телефона чаще нужен второй:
 * он видит тревогу в push и хочет понять, что на камере, не открывая плеер.
 *
 * Данные — GET /events с постраничной подгрузкой: журнал ведётся на сервере
 * и общий для всех устройств, поэтому в памяти телефона его копия не нужна.
 */
export default function EventsScreen({ onBack }: { onBack: () => void }) {
  const { t } = useTranslation();
  const { client, baseUrl, token } = useApp();
  const [events, setEvents] = useState<DetectionEvent[]>([]);
  // Запись, открытая по нажатию на событие, и секунда, на которую её
  // перемотать: событие могло произойти в середине клипа.
  const [playing, setPlaying] = useState<Recording | null>(null);
  const [seekTo, setSeekTo] = useState(0);
  const [playError, setPlayError] = useState<string | null>(null);
  const [noRecording, setNoRecording] = useState<string | null>(null);
  const playerRef = React.useRef<any>(null);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(
    async (nextPage: number, silent = false) => {
      if (!client) return;
      if (!silent) {
        if (nextPage === 1) setLoading(true);
        else setLoadingMore(true);
      }
      try {
        const result = await client.listEvents({ page: nextPage, pageSize: 20 });
        setTotal(result.total);
        setPage(result.page);
        setEvents((prev) =>
          nextPage === 1 ? result.events : [...prev, ...result.events],
        );
        setError(null);
      } catch (err) {
        setError(describeNetworkError(err));
      } finally {
        setLoading(false);
        setLoadingMore(false);
        setRefreshing(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void load(1);
  }, [load]);

  /**
   * Открывает видео события.
   *
   * В базе прямой связи «событие → запись» нет: клип собирается по
   * тревоге, и его границы известны только по времени. Запись ищет
   * сервер, а позицию считаем как разницу между временем события и
   * началом клипа.
   */
  const openEvent = useCallback(
    async (item: DetectionEvent) => {
      if (!client) return;
      setNoRecording(null);
      setPlayError(null);
      try {
        const recording = await client.getEventRecording(item.id);
        setSeekTo(eventOffsetSec(item.timestamp, recording.start_time));
        setPlaying(recording);
      } catch (e) {
        // «Записи нет» — не ошибка сети: клип не собирался или удалён по
        // сроку хранения. Говорить в этом случае «проверьте связь» было бы
        // неправдой, поэтому текст берём из перевода, а не из ответа.
        const notFound = (e as { notFound?: boolean } | null)?.notFound;
        setNoRecording(notFound ? t('events.noRecording') : describeNetworkError(e));
      }
    },
    [client, t],
  );

  const playbackUrl = React.useMemo(() => {
    if (!playing?.url || !token) return null;
    const full = joinUrl(baseUrl, playing.url);
    const separator = full.includes('?') ? '&' : '?';
    return `${full}${separator}jwt=${encodeURIComponent(token)}`;
  }, [playing, token, baseUrl]);

  const hasMore = events.length < total;

  // Экран загрузки — ниже всех хуков.
  //
  // Раньше этот возврат стоял выше `openEvent` и `playbackUrl`, и это ломало
  // экран: первый рендер («данные грузятся») проходил без последних двух
  // хуков, а второй — уже с ними. React в таком случае выдаёт «change in the
  // order of Hooks», состояние компонента рвётся, и на телефоне остаётся
  // серый экран: список не рисуется, нажатия не работают. Любой возврат до
  // конца блока хуков — ошибка, даже если он «всего лишь» про индикатор.
  if (loading && events.length === 0) {
    return (
      <View style={styles.centered}>
        <ActivityIndicator color={colors.primary} size="large" />
        <Text style={styles.centeredText}>{t('events.loading')}</Text>
      </View>
    );
  }

  // Плеер на весь экран: список событий временно скрыт, как и в поиске по
  // архиву — смотреть видео и листать ленту одновременно не нужно.
  if (playing) {
    return (
      <View style={styles.container}>
        <View style={styles.header}>
          <Pressable
            style={styles.headerButton}
            onPress={() => {
              setPlaying(null);
              setSeekTo(0);
              setPlayError(null);
            }}
          >
            <Text style={styles.headerButtonText}>{t('events.back')}</Text>
          </Pressable>
          <View style={styles.headerText}>
            <Text style={styles.title} numberOfLines={1}>
              {playing.camera_name || t('events.unknownCamera')}
            </Text>
          </View>
        </View>
        {/* Вёрстка повторяет плеер поиска по архиву: там он проверен на
            живых телефонах. Отличие одно — высота задана соотношением
            сторон, а не flex: у Video без явных размеров на Android кадр
            не отрисовывается, и остаётся пустое полотно. */}
        <View style={styles.playerBox}>
          {playbackUrl ? (
            <Video
              ref={playerRef}
              source={{ uri: playbackUrl }}
              style={styles.player}
              resizeMode="contain"
              controls
              paused={false}
              // Кадр открывается не с начала записи: сразу перематываем на
              // время события, иначе оператор искал бы его вручную.
              onLoad={() => {
                if (seekTo > 0) {
                  try {
                    playerRef.current?.seek(seekTo, 0);
                  } catch {
                    // Плеер мог ещё не быть готов — тогда смотрим с начала
                    // клипа; падать из-за перемотки незачем.
                  }
                }
              }}
              onError={(e) => {
                console.warn('событие: видео не открылось', playbackUrl, e);
                setPlayError(t('archive.playbackFailed'));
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
        {playError ? (
          <View style={styles.errorBox}>
            <Text style={styles.errorText}>{playError}</Text>
            {/* Запасной путь: если встроенный плеер не смог открыть файл
                (например, телефон не знает кодек), тот же адрес можно
                открыть браузером — он отдаётся по обычному HTTP. */}
            {playbackUrl ? (
              <Pressable
                style={styles.headerButton}
                onPress={() => void Linking.openURL(playbackUrl)}
              >
                <Text style={styles.headerButtonText}>
                  {t('events.openInBrowser')}
                </Text>
              </Pressable>
            ) : null}
          </View>
        ) : null}
      </View>
    );
  }

  return (
    <View style={styles.container}>
      <View style={styles.header}>
        <View style={styles.headerText}>
          <Text style={styles.title}>{t('events.title')}</Text>
          <Text style={styles.subtitle}>
            {total > 0
              ? t('events.subtitleCount', { count: total })
              : t('events.subtitleEmpty')}
          </Text>
        </View>
        <Pressable style={styles.headerButton} onPress={onBack}>
          <Text style={styles.headerButtonText}>{t('events.toCameras')}</Text>
        </Pressable>
      </View>

      {error && (
        <View style={styles.errorBox}>
          <Text style={styles.errorText}>{error}</Text>
        </View>
      )}

      {noRecording ? (
        <Text style={styles.playError}>{noRecording}</Text>
      ) : null}

      <FlatList
        data={events}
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
        onEndReachedThreshold={0.4}
        onEndReached={() => {
          // Догружаем следующую страницу только когда она есть: иначе
          // onEndReached срабатывал бы на каждом движении и слал бы
          // одинаковые запросы.
          if (hasMore && !loadingMore) void load(page + 1);
        }}
        ListEmptyComponent={
          <Text style={styles.emptyText}>{t('events.empty')}</Text>
        }
        ListFooterComponent={
          loadingMore ? (
            <ActivityIndicator
              color={colors.textSecondary}
              style={styles.footerSpinner}
            />
          ) : null
        }
        renderItem={({ item }) => (
          <Pressable style={styles.card} onPress={() => void openEvent(item)}>
            <View style={styles.cardTop}>
              <Text style={styles.object} numberOfLines={1}>
                {describeObjectClass(item.object_class, t)}
              </Text>
              <Text style={styles.time}>
                {describeEventTime(item.timestamp, t)}
              </Text>
            </View>

            <Text style={styles.details} numberOfLines={2}>
              {item.camera_name || t('events.unknownCamera')} ·{' '}
              {describeTriggers(item, t)}
              {item.confidence > 0
                ? ` · ${Math.round(item.confidence * 100)}%`
                : ''}
            </Text>

            {item.caption ? (
              <Text style={styles.caption} numberOfLines={3}>
                {item.caption}
              </Text>
            ) : null}

            {describeMatch(item) ? (
              <Text style={styles.match} numberOfLines={1}>
                {describeMatch(item)}
              </Text>
            ) : null}

            {/* Снимок — тег img, поэтому токен идёт параметром: заголовок
                Authorization картинка передать не умеет. */}
            {baseUrl && token ? (
              <Image
                style={styles.snapshot}
                source={{
                  uri: `${baseUrl}/api/v1/events/${item.id}/snapshot?jwt=${encodeURIComponent(token)}`,
                }}
                resizeMode="cover"
              />
            ) : null}

            <Text style={styles.videoHint}>{t('events.openVideo')}</Text>
          </Pressable>
        )}
      />
    </View>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: colors.background },
  centered: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    backgroundColor: colors.background,
  },
  centeredText: { marginTop: spacing.md, color: colors.textSecondary },
  header: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    padding: spacing.lg,
    borderBottomWidth: StyleSheet.hairlineWidth,
    borderBottomColor: colors.border,
  },
  headerText: { flex: 1 },
  title: { fontSize: 20, fontWeight: '700', color: colors.text },
  subtitle: { fontSize: 13, color: colors.textSecondary, marginTop: 2 },
  headerButton: {
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    borderRadius: radius.sm,
    backgroundColor: colors.surface,
  },
  headerButtonText: { color: colors.primary, fontWeight: '600' },
  playerBox: { width: '100%', aspectRatio: 16 / 9, backgroundColor: '#000' },
  player: { width: '100%', height: '100%' },
  playerPlaceholder: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
  },
  placeholderText: { color: colors.textSecondary, fontSize: 14 },
  videoHint: {
    color: colors.primary,
    fontSize: 12,
    marginTop: spacing.sm,
  },
  errorBox: {
    margin: spacing.lg,
    padding: spacing.md,
    borderRadius: radius.sm,
    backgroundColor: colors.surface,
  },
  errorText: { color: colors.danger },
  playError: {
    color: '#ff8a65',
    fontSize: 13,
    paddingHorizontal: spacing.lg,
    paddingVertical: spacing.sm,
  },
  list: { padding: spacing.lg, gap: spacing.md },
  card: {
    padding: spacing.md,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
    gap: spacing.xs,
  },
  cardTop: { flexDirection: 'row', justifyContent: 'space-between' },
  object: { fontSize: 16, fontWeight: '600', color: colors.text, flex: 1 },
  time: { fontSize: 13, color: colors.textSecondary },
  details: { fontSize: 13, color: colors.textSecondary },
  match: { fontSize: 13, color: colors.primary },
  // Описание кадра: второстепенный текст, но до трёх строк — по нему
  // оператор понимает, что именно произошло, без открытия снимка.
  caption: {
    marginTop: spacing.xs,
    fontSize: 12,
    lineHeight: 16,
    color: colors.textSecondary,
    fontStyle: 'italic',
  },
  snapshot: {
    marginTop: spacing.xs,
    width: '100%',
    aspectRatio: 16 / 9,
    borderRadius: radius.sm,
    backgroundColor: colors.background,
  },
  emptyText: {
    color: colors.textSecondary,
    textAlign: 'center',
    marginTop: spacing.lg,
  },
  footerSpinner: { marginVertical: spacing.md },
});
