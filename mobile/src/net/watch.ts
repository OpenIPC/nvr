/**
 * Задачи наблюдения: адресные подписки на события камер.
 *
 * Экран показывает список своих задач; создаются они словами в
 * «Помощнике», а здесь их можно выключить или удалить. Так человек видит,
 * что система о нём помнит, и может быстро прекратить шум, не вспоминая
 * формулировку.
 */
export interface WatchTask {
  id: string;
  title: string;
  source_text: string;
  channel: string;
  active: boolean;
  triggered_count: number;
  last_triggered_at?: string;
  expires_at?: string;
  cooldown_minutes: number;
  once: boolean;
  detection_kinds: string[];
  object_classes: string[];
  colors: string[];
  camera_ids: string[];
  match_types: string[];
  person_names: string[];
  face_ids: string[];
  plate_patterns: { mode: string; value: string }[];
  created_at: string;
}

/**
 * Коротко описывает критерии задачи для строки списка.
 *
 * Название задачи задаётся при создании, но рядом полезно видеть, из чего
 * она собрана: «Номер «132»» без подробностей не отвечает на вопрос, на
 * каких камерах и по какому правилу она сработает.
 */
export function describeTask(task: WatchTask): string {
  const parts: string[] = [];

  for (const pattern of task.plate_patterns ?? []) {
    if (pattern.value) {
      parts.push(`№ ${pattern.value}`);
    }
  }
  for (const name of task.person_names ?? []) {
    if (name) {
      parts.push(name);
    }
  }
  if ((task.match_types ?? []).includes('unknown')) {
    parts.push('?');
  }
  for (const cls of task.object_classes ?? []) {
    if (cls) {
      parts.push(cls);
    }
  }
  for (const color of task.colors ?? []) {
    if (color) {
      parts.push(color);
    }
  }

  if (parts.length === 0) {
    return task.source_text || '—';
  }
  return parts.join(', ');
}

/**
 * Одно срабатывание задачи.
 *
 * Зачем нужно: в списке задач видно только «срабатывала N раз». Проверить,
 * не ошибается ли система, можно лишь по истории — камера, время и
 * совпавший признак показывают, было ли это ложное срабатывание.
 */
export interface WatchHit {
  id: string;
  task_id: string;
  event_id?: string;
  camera_id?: string;
  camera_name: string;
  event_type: string;
  detail: string;
  matched_name: string;
  object_class: string;
  /** Сколько совпадений подавила задержка повторов. */
  suppressed_count: number;
  occurred_at: string;
}

/** Короткая строка о том, что именно совпало. */
export function describeHit(hit: WatchHit): string {
  const parts: string[] = [];
  if (hit.detail) {
    parts.push(hit.detail);
  } else if (hit.matched_name) {
    parts.push(hit.matched_name);
  } else if (hit.object_class) {
    parts.push(hit.object_class);
  }
  if (hit.camera_name) {
    parts.push(hit.camera_name);
  }
  return parts.join(' · ');
}
