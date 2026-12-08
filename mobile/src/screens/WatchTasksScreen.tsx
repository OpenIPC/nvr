import React, { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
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
import type { WatchTask } from '../net/watch';
import { describeTask } from '../net/watch';
import { colors, radius, spacing } from '../theme';

/**
 * Экран «Наблюдение»: задачи, которые человек поставил словами.
 *
 * Создаются они в «Помощнике» — там же и подтверждаются. Здесь только
 * список и два действия: выключить (задача остаётся, уведомления молчат)
 * и удалить. Выключение отдельно от удаления намеренно: «пока не надо» —
 * это не то же самое, что «забудь навсегда», и человек не должен бояться
 * потерять формулировку, если просто устал от сообщений.
 */
export default function WatchTasksScreen({
  onBack,
  onOpenHits,
}: {
  onBack: () => void;
  /** Открывает историю срабатываний выбранной задачи. */
  onOpenHits: (task: WatchTask) => void;
}) {
  const { t } = useTranslation();
  const { client } = useApp();

  const [tasks, setTasks] = useState<WatchTask[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);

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
        const list = await client.listWatchTasks();
        setTasks(list);
        setError(null);
      } catch (e) {
        setError(describeNetworkError(e));
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void load();
  }, [load]);

  const toggle = useCallback(
    async (task: WatchTask) => {
      if (!client || busyId) return;
      setBusyId(task.id);
      try {
        await client.setWatchTaskActive(task.id, !task.active);
        // Меняем на месте, не перечитывая список: ответ сервера уже
        // подтвердил изменение, а лишний запрос только мигает экраном.
        setTasks((prev) =>
          prev.map((item) =>
            item.id === task.id ? { ...item, active: !task.active } : item,
          ),
        );
      } catch (e) {
        setError(describeNetworkError(e));
      } finally {
        setBusyId(null);
      }
    },
    [busyId, client],
  );

  const doRemove = useCallback(
    async (task: WatchTask) => {
      if (!client || busyId) return;
      setBusyId(task.id);
      try {
        await client.deleteWatchTask(task.id);
        setTasks((prev) => prev.filter((item) => item.id !== task.id));
      } catch (e) {
        setError(describeNetworkError(e));
      } finally {
        setBusyId(null);
      }
    },
    [busyId, client],
  );

  const confirmRemove = useCallback(
    (task: WatchTask) => {
      Alert.alert(t('watch.deleteTitle'), t('watch.deleteBody'), [
        { text: t('watch.cancel'), style: 'cancel' },
        {
          text: t('watch.delete'),
          style: 'destructive',
          onPress: () => void doRemove(task),
        },
      ]);
    },
    [doRemove, t],
  );

  const renderItem = ({ item }: { item: WatchTask }) => {
    const busy = busyId === item.id;
    const meta: string[] = [];
    if (item.triggered_count > 0) {
      meta.push(t('watch.triggers', { count: item.triggered_count }));
    }
    if (item.last_triggered_at) {
      meta.push(
        t('watch.lastTriggered', { when: formatWhen(item.last_triggered_at) }),
      );
    }
    if (item.expires_at) {
      meta.push(t('watch.expires', { when: formatWhen(item.expires_at) }));
    }
    if (item.once) {
      meta.push(t('watch.once'));
    }

    return (
      <View style={[styles.card, !item.active && styles.cardPaused]}>
        <View style={styles.cardHeader}>
          <Text style={styles.cardTitle} numberOfLines={2}>
            {item.title}
          </Text>
          <Text style={item.active ? styles.stateOn : styles.stateOff}>
            {item.active ? t('watch.active') : t('watch.paused')}
          </Text>
        </View>

        <Text style={styles.criteria} numberOfLines={2}>
          {describeTask(item)}
        </Text>

        {meta.length > 0 && (
          <Text style={styles.meta}>{meta.join(' · ')}</Text>
        )}

        <View style={styles.actions}>
          <Pressable
            style={styles.action}
            // История доступна всегда: пустой журнал — тоже ответ на
            // вопрос «почему ничего не приходит».
            onPress={() => onOpenHits(item)}
            disabled={busy}
          >
            <Text style={styles.actionText}>{t('watch.history')}</Text>
          </Pressable>
          <Pressable
            style={[styles.action, busy && styles.actionDisabled]}
            onPress={() => void toggle(item)}
            disabled={busy}
          >
            {busy ? (
              <ActivityIndicator size="small" color={colors.primary} />
            ) : (
              <Text style={styles.actionText}>
                {item.active ? t('watch.disable') : t('watch.enable')}
              </Text>
            )}
          </Pressable>
          <Pressable
            style={[styles.action, styles.deleteAction]}
            onPress={() => confirmRemove(item)}
            disabled={busy}
          >
            <Text style={[styles.actionText, styles.deleteText]}>
              {t('watch.delete')}
            </Text>
          </Pressable>
        </View>
      </View>
    );
  };

  return (
    <View style={styles.container}>
      <View style={styles.header}>
        <Pressable style={styles.back} onPress={onBack}>
          <Text style={styles.backText}>‹</Text>
        </Pressable>
        <View style={{ flex: 1 }}>
          <Text style={styles.title}>{t('watch.title')}</Text>
          <Text style={styles.subtitle}>{t('watch.subtitle')}</Text>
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
          data={tasks}
          keyExtractor={(item) => item.id}
          renderItem={renderItem}
          contentContainerStyle={[
            styles.list,
            tasks.length === 0 && styles.listEmpty,
          ]}
          refreshControl={
            <RefreshControl
              refreshing={refreshing}
              onRefresh={() => void load('refresh')}
              tintColor={colors.primary}
            />
          }
          ListEmptyComponent={
            <Text style={styles.emptyText}>{t('watch.empty')}</Text>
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
  list: { padding: spacing.md, gap: spacing.md },
  listEmpty: { flexGrow: 1, justifyContent: 'center' },
  emptyText: {
    color: colors.textSecondary,
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
    paddingHorizontal: spacing.lg,
  },
  errorBox: {
    marginHorizontal: spacing.md,
    marginBottom: spacing.sm,
    padding: spacing.md,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.danger,
  },
  errorText: { color: colors.danger, fontSize: 13 },
  card: {
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    padding: spacing.md,
    gap: spacing.sm,
  },
  cardPaused: { opacity: 0.65 },
  cardHeader: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: spacing.sm,
  },
  cardTitle: { flex: 1, color: colors.text, fontSize: 16, fontWeight: '600' },
  stateOn: { color: colors.primary, fontSize: 12, fontWeight: '600' },
  stateOff: { color: colors.textSecondary, fontSize: 12, fontWeight: '600' },
  criteria: { color: colors.text, fontSize: 14 },
  meta: { color: colors.textSecondary, fontSize: 12 },
  actions: {
    flexDirection: 'row',
    justifyContent: 'flex-end',
    gap: spacing.md,
    marginTop: spacing.xs,
  },
  action: { paddingVertical: spacing.xs, paddingHorizontal: spacing.sm },
  actionDisabled: { opacity: 0.5 },
  deleteAction: {},
  actionText: { color: colors.primary, fontSize: 14, fontWeight: '500' },
  deleteText: { color: colors.danger },
});
