/**
 * Раскладка записей по часам суток.
 *
 * Лента — единственное место в приложении, где время считается вручную.
 * Ошибка здесь не падает, а показывает неверную картину: запись «не в том
 * часу» выглядит как сбой сервера, и искать причину будут не там.
 */

import { buildTimeline, startOfLocalDay } from '../src/components/ArchiveTimeline';
import type { Recording } from '../src/types';

/** Запись для тестов: всё, кроме времени и длительности, ленте не нужно. */
function recording(id: string, at: Date, duration: number): Recording {
  return {
    id,
    camera_id: 'c1',
    start_time: at.toISOString(),
    end_time: new Date(at.getTime() + duration * 1000).toISOString(),
    duration,
    file_size: 1000,
    trigger_type: 'object',
  } as Recording;
}

describe('buildTimeline', () => {
  const day = new Date(2026, 11, 5, 0, 0, 0);

  it('ставит запись в час, в котором она началась', () => {
    const rows = buildTimeline(
      [
        recording('a', new Date(2026, 11, 5, 14, 30, 0), 20),
        recording('b', new Date(2026, 11, 5, 14, 59, 50), 60),
        recording('c', new Date(2026, 11, 5, 3, 5, 0), 10),
      ],
      day,
    );

    expect(rows[14].map((s) => s.recording.id)).toEqual(['a', 'b']);
    expect(rows[3].map((s) => s.recording.id)).toEqual(['c']);
    expect(rows[15]).toHaveLength(0);
  });

  it('считает смещение внутри часа и ширину в долях часа', () => {
    const rows = buildTimeline(
      [recording('a', new Date(2026, 11, 5, 6, 15, 0), 900)],
      day,
    );

    // 6:15 — это четверть часа, 900 с — ещё четверть.
    expect(rows[6][0].offset).toBeCloseTo(0.25, 5);
    expect(rows[6][0].width).toBeCloseTo(0.25, 5);
  });

  it('обрезает запись по концу часа, а не рисует её поверх следующего', () => {
    const rows = buildTimeline(
      [recording('a', new Date(2026, 11, 5, 14, 59, 0), 600)],
      day,
    );

    // До конца часа остаётся минута — столько и рисуется.
    expect(rows[14][0].width).toBeCloseTo(60 / 3600, 5);
    expect(rows[15]).toHaveLength(0);
  });

  it('запись через полночь остаётся в своём часу', () => {
    const rows = buildTimeline(
      [recording('a', new Date(2026, 11, 5, 23, 59, 59), 30)],
      day,
    );
    expect(rows[23]).toHaveLength(1);
  });

  it('отбрасывает записи других суток', () => {
    const rows = buildTimeline(
      [
        recording('prev', new Date(2026, 11, 4, 23, 0, 0), 60),
        recording('next', new Date(2026, 11, 6, 0, 30, 0), 60),
        recording('now', new Date(2026, 11, 5, 12, 0, 0), 60),
      ],
      day,
    );

    const ids = rows.flat().map((s) => s.recording.id);
    expect(ids).toEqual(['now']);
  });

  it('нулевую длительность считает за полсекунды, чтобы полоска была видна', () => {
    const rows = buildTimeline(
      [recording('a', new Date(2026, 11, 5, 9, 0, 0), 0)],
      day,
    );
    expect(rows[9][0].width).toBeGreaterThan(0);
  });

  it('возвращает 24 строки даже без записей', () => {
    expect(buildTimeline([], day)).toHaveLength(24);
  });
});

describe('startOfLocalDay', () => {
  it('обнуляет время и не меняет дату', () => {
    const at = startOfLocalDay(new Date(2026, 11, 5, 18, 42, 13, 500));
    expect(at.getFullYear()).toBe(2026);
    expect(at.getMonth()).toBe(11);
    expect(at.getDate()).toBe(5);
    expect(at.getHours()).toBe(0);
    expect(at.getMinutes()).toBe(0);
    expect(at.getMilliseconds()).toBe(0);
  });
});
