import React, { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  FlatList,
  Pressable,
  RefreshControl,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { useTranslation } from 'react-i18next';

import { useApp } from '../state/AppContext';
import { describeNetworkError } from '../net/api';
import type { WatchHit, WatchTask } from '../net/watch';
import { describeHit } from '../net/watch';
import { colors, radius, spacing } from '../theme';

/**
 * История срабатываний одной задачи наблюдения.
 *
 * Зачем отдельный экран: в списке задач видно лишь «срабатывала N раз».
 * Проверить, не ловит ли задача лишнее, можно только по журналу — здесь
 * видно время, камеру и совпавший признак. Если задача срабатывает на
 * чужого человека или на номер с похожими цифрами, это заметно сразу.
 */
export default function WatchTaskHitsScreen({
  task,
  onBack,
}: {
  task: WatchTask;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { client } = useApp();

  const [hits, setHits] = useState<WatchHit[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // hasMore снимаем, когда сервер вернул меньше страницы: иначе «показать
  // ещё» будет крутиться вхолостую после конца журнала.
  const [hasMore, setHasMore] = useState(true);

  const load = useCallback(
    async (mode: 'initial' | 'refresh' = 'initial') => {
      if (!client) {
        setLoading(false);
        return;
      }
      if (mode === 'refresh') {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      try {
        const list = await client.listWatchTaskHits(task.id, { limit: 50 });
        setHits(list);
        setHasMore(list.length >= 50);
        setError(null);
      } catch (e) {
        setError(describeNetworkError(e));
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [client, task.id],
  );

  useEffect(() => {
    void load();
  }, [load]);

  const loadMore = useCallback(async () => {
    if (!client || loadingMore || !hasMore || hits.length === 0) {
      return;
    }
    setLoadingMore(true);
    try {
      const oldest = hits[hits.length - 1];
      const next = await client.listWatchTaskHits(task.id, {
        limit: 50,
        before: oldest.occurred_at,
      });
      // Дубликаты отсекаем по идентификатору: граница по времени может
      // попасть на запись, которую уже показываем.
      setHits((prev) => {
        const seen = new Set(prev.map((item) => item.id));
        return [...prev, ...next.filter((item) => !seen.has(item.id))];
      });
      setHasMore(next.length >= 50);
    } catch (e) {
      setError(describeNetworkError(e));
    } finally {
      setLoadingMore(false);
    }
  }, [client, hasMore, hits, loadingMore, task.id]);

  const renderItem = ({ item }: { item: WatchHit }) => (
    <View style={styles.row}>
      <View style={styles.rowHeader}>
        <Text style={styles.time}>{formatWhen(item.occurred_at)}</Text>
        {item.suppressed_count > 0 && (
          <Text style={styles.suppressed}>
            {t('watch.suppressed', { count: item.suppressed_count })}
          </Text>
        )}
      </View>
      <Text style={styles.detail} numberOfLines={2}>
        {describeHit(item) || '—'}
      </Text>
    </View>
  );

  return (
    <View style={styles.container}>
      <View style={styles.header}>
        <Pressable style={styles.back} onPress={onBack}>
          <Text style={styles.backText}>‹</Text>
        </Pressable>
        <View style={{ flex: 1 }}>
          <Text style={styles.title}>{t('watch.historyTitle')}</Text>
          <Text style={styles.subtitle} numberOfLines={1}>
            {task.title}
          </Text>
        </View>
      </View>

      {error && (
        <View style={styles.errorBox}>
          <Text style={styles.errorText}>{error}</Text>
        </View>
      )}

      {loading ? (
        <View style={styles.center}>
          <ActivityIndicator color={colors.primary} />
        </View>
      ) : (
        <FlatList
          data={hits}
          keyExtractor={(item) => item.id}
          renderItem={renderItem}
          contentContainerStyle={[
            styles.list,
            hits.length === 0 && styles.listEmpty,
          ]}
          refreshControl={
            <RefreshControl
              refreshing={refreshing}
              onRefresh={() => void load('refresh')}
              tintColor={colors.primary}
            />
          }
          onEndReachedThreshold={0.4}
          onEndReached={() => void loadMore()}
          ListFooterComponent={
            loadingMore ? (
              <ActivityIndicator
                style={{ marginVertical: spacing.md }}
                color={colors.primary}
              />
            ) : null
          }
          ListEmptyComponent={
            // Счётчик мог накопиться до появления журнала: тогда пустой
            // список — не ошибка, а отсутствие старых записей.
            <Text style={styles.emptyText}>
              {task.triggered_count > 0
                ? t('watch.historyEmptyLegacy', { count: task.triggered_count })
                : t('watch.historyEmpty')}
            </Text>
          }
        />
      )}
    </View>
  );
}

/** Показывает дату по-человечески; некорректную оставляет как есть. */
function formatWhen(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toLocaleString();
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: colors.background },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: spacing.md,
    paddingTop: spacing.md,
    paddingBottom: spacing.sm,
  },
  back: { paddingRight: spacing.md },
  backText: { color: colors.primary, fontSize: 22 },
  title: { color: colors.text, fontSize: 20, fontWeight: '600' },
  subtitle: { color: colors.textSecondary, fontSize: 12, marginTop: 2 },
  center: { flex: 1, alignItems: 'center', justifyContent: 'center' },
  list: { padding: spacing.md, gap: spacing.sm },
  listEmpty: { flexGrow: 1, justifyContent: 'center' },
  emptyText: {
    color: colors.textSecondary,
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
    paddingHorizontal: spacing.lg,
  },
  row: {
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    padding: spacing.md,
    borderWidth: 1,
    borderColor: colors.border,
  },
  rowHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    marginBottom: 4,
  },
  time: { color: colors.textSecondary, fontSize: 12 },
  suppressed: { color: colors.textSecondary, fontSize: 11 },
  detail: { color: colors.text, fontSize: 14, lineHeight: 20 },
  errorBox: {
    marginHorizontal: spacing.md,
    marginBottom: spacing.sm,
    backgroundColor: 'rgba(255,80,80,0.12)',
    borderRadius: radius.sm,
    padding: spacing.sm,
  },
  errorText: { color: colors.danger, fontSize: 12 },
});
