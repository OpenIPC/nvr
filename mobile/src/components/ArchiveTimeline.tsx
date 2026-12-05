import React, { useMemo, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { useTranslation } from 'react-i18next';
import { colors, radius, spacing, triggerColors } from '../theme';
import type { Recording } from '../types';

/** Одна запись на ленте: положение и ширина — в долях часа. */
export interface TimelineSegment {
  recording: Recording;
  /** Смещение от начала часа, 0..1. */
  offset: number;
  /** Ширина в долях часа, 0..1. */
  width: number;
}

/** Начало местных суток для указанного момента. */
export function startOfLocalDay(at: Date): Date {
  const day = new Date(at.getTime());
  day.setHours(0, 0, 0, 0);
  return day;
}

/** Начало местных суток в миллисекундах. */
function startOfDay(at: Date): number {
  return startOfLocalDay(at).getTime();
}

/**
 * Раскладывает записи дня по часам.
 *
 * Запись принадлежит тому часу, в котором началась, и обрезается по его
 * концу: иначе запись, начавшаяся в 14:59, нарисовалась бы поверх всего
 * следующего часа. Записи вне суток отбрасываются — период приходит с
 * сервера по местному времени телефона, но округление до секунды всё же
 * может дать запись «за краем».
 */
export function buildTimeline(
  recordings: Recording[],
  day: Date,
): TimelineSegment[][] {
  const rows: TimelineSegment[][] = Array.from({ length: 24 }, () => []);
  const dayStart = startOfDay(day);

  for (const recording of recordings) {
    const startedAt = new Date(recording.start_time).getTime();
    if (Number.isNaN(startedAt)) continue;

    const offsetInDay = (startedAt - dayStart) / 1000;
    if (offsetInDay < 0 || offsetInDay >= 86400) continue;

    const hour = Math.floor(offsetInDay / 3600);
    const offsetInHour = offsetInDay - hour * 3600;
    // Длительность приходит с сервера в секундах; нулевая означала бы
    // невидимую запись, поэтому считается хотя бы за полсекунды.
    const length = Math.min(Math.max(recording.duration, 0.5), 3600 - offsetInHour);

    rows[hour].push({
      recording,
      offset: offsetInHour / 3600,
      width: length / 3600,
    });
  }

  return rows;
}

/**
 * Лента суток: двадцать четыре часа и записи на них.
 *
 * Список отвечает на вопрос «что записалось», но не показывает, когда
 * именно шла запись и где в сутках провалы. Лента отвечает именно на это:
 * видно, что ночью камера писалась раз в час по датчику, а с восьми утра —
 * непрерывно.
 *
 * Ширина дорожки известна только после разметки, поэтому блоки ставятся
 * в пикселях, а не в процентах: запись длиной десять секунд — это 0.3%
 * часа, и в процентах она была бы тоньше волоса.
 */
export default function ArchiveTimeline({
  day,
  recordings,
  onOpen,
}: {
  day: Date;
  recordings: Recording[];
  onOpen: (recording: Recording) => void;
}) {
  const { t } = useTranslation();
  const [trackWidth, setTrackWidth] = useState(0);

  const rows = useMemo(() => buildTimeline(recordings, day), [recordings, day]);

  return (
    <View style={styles.container}>
      <Text style={styles.summary}>
        {t('archive.timelineSummary', {
          count: recordings.length,
          hours: rows.filter((row) => row.length > 0).length,
        })}
      </Text>

      <View
        style={styles.tracks}
        onLayout={(event) => setTrackWidth(event.nativeEvent.layout.width)}
      >
        {rows.map((segments, hour) => (
          <View key={hour} style={styles.row}>
            <Text style={[styles.hour, segments.length === 0 && styles.hourEmpty]}>
              {hour.toString().padStart(2, '0')}
            </Text>

            <View style={styles.track}>
              {trackWidth > 0 &&
                segments.map((segment) => {
                  const trigger = segment.recording.trigger_type || 'object';
                  const color = triggerColors[trigger] || colors.textSecondary;
                  return (
                    <Pressable
                      key={segment.recording.id}
                      // Четыре пикселя — минимальная видимая ширина: иначе
                      // десятисекундная запись на экране телефона не видна.
                      style={{
                        position: 'absolute',
                        left: segment.offset * trackWidth,
                        width: Math.max(segment.width * trackWidth, 3),
                        top: 4,
                        bottom: 4,
                        borderRadius: 2,
                        backgroundColor: color,
                      }}
                      onPress={() => onOpen(segment.recording)}
                      accessibilityLabel={t('archive.timelineOpen')}
                    />
                  );
                })}
            </View>

            <Text style={[styles.count, segments.length === 0 && styles.countEmpty]}>
              {segments.length > 0 ? segments.length : ''}
            </Text>
          </View>
        ))}
      </View>

      {recordings.length === 0 && (
        <Text style={styles.empty}>{t('archive.timelineEmpty')}</Text>
      )}

      <Text style={styles.legend}>{t('archive.timelineLegend')}</Text>
    </View>
  );
}

const ROW_HEIGHT = 26;

const styles = StyleSheet.create({
  container: { paddingHorizontal: spacing.lg, paddingBottom: spacing.md },
  summary: {
    fontSize: 12,
    color: colors.textSecondary,
    marginBottom: spacing.sm,
  },
  tracks: {
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
    paddingVertical: spacing.sm,
    paddingRight: spacing.sm,
  },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    height: ROW_HEIGHT,
    gap: spacing.sm,
  },
  hour: {
    width: 22,
    fontSize: 11,
    color: colors.textSecondary,
    textAlign: 'right',
  },
  hourEmpty: { color: colors.textMuted, opacity: 0.6 },
  track: {
    flex: 1,
    height: ROW_HEIGHT - 8,
    backgroundColor: colors.background,
    borderRadius: 2,
  },
  count: {
    width: 22,
    fontSize: 10,
    color: colors.textMuted,
    textAlign: 'right',
  },
  countEmpty: { opacity: 0 },
  empty: {
    fontSize: 13,
    color: colors.textSecondary,
    marginTop: spacing.md,
    textAlign: 'center',
  },
  legend: {
    fontSize: 11,
    color: colors.textMuted,
    marginTop: spacing.sm,
  },
});
