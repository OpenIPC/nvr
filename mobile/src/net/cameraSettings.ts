/**
 * Сборка патча настроек камеры.
 *
 * Сервер (и прошивка камеры за ним) принимает частичный патч: в теле
 * уходит только изменённое, остальное не трогается. Это важно не из
 * аккуратности: камера на каждую запись перезапускает кодировщик, и
 * «сохранить всё, что было на экране» означало бы сброс потока и рывок
 * записи в архиве после каждой правки строки OSD.
 *
 * Поэтому экран хранит черновик, а перед сохранением сравнивает его с тем,
 * что пришло с сервера, — сравнение и есть самое хрупкое место во всей
 * затее, ради него этот модуль и выделен без React.
 */

/** Значение поля в черновике: строка из поля ввода или булево из переключателя. */
export type DraftValue = string | boolean | undefined;

/** Что изменилось — объект для PATCH. */
export type SettingsPatch = Record<string, unknown>;

const isBoolean = (value: unknown): value is boolean =>
  typeof value === 'boolean';

/**
 * Приводит введённое число к числу или к undefined.
 *
 * Пустая строка — это «оператор стёр поле», а не ноль: ноль в битрейте
 * означал бы «без ограничения», и молча отправлять его нельзя. Запятая
 * как десятичный разделитель — обычное дело на телефонной клавиатуре.
 */
export function parseNumber(raw: DraftValue): number | undefined {
  if (typeof raw !== 'string') return undefined;
  const trimmed = raw.trim().replace(',', '.');
  if (trimmed === '') return undefined;
  const value = Number(trimmed);
  return Number.isFinite(value) ? value : undefined;
}

/**
 * Собирает патч по списку числовых полей.
 *
 * Поле попадает в патч, только если оно изменилось и его удалось разобрать
 * как число. Стёртое поле не отправляется: это способ передумать, а не
 * требование «поставь ноль».
 */
export function numberPatch(
  original: Record<string, unknown>,
  draft: Record<string, DraftValue>,
  keys: string[],
): SettingsPatch {
  const patch: SettingsPatch = {};
  for (const key of keys) {
    const raw = draft[key];
    const parsed = parseNumber(raw);
    if (parsed === undefined) continue;
    if (original[key] === parsed) continue;
    patch[key] = parsed;
  }
  return patch;
}

/**
 * Собирает патч по строковым полям (кодек, размер кадра, шаблон OSD).
 *
 * Пустая строка отправляется как есть — так стирают шаблон. Но только
 * если она действительно изменилась: иначе каждое сохранение писало бы в
 * камеру пустую строку поверх пустой.
 */
export function stringPatch(
  original: Record<string, unknown>,
  draft: Record<string, DraftValue>,
  keys: string[],
): SettingsPatch {
  const patch: SettingsPatch = {};
  for (const key of keys) {
    const raw = draft[key];
    if (typeof raw !== 'string') continue;
    if (original[key] === raw) continue;
    patch[key] = raw;
  }
  return patch;
}

/**
 * Собирает патч по переключателям.
 *
 * Здесь наоборот: `undefined` — это «переключателя нет на экране», а не
 * «выключено». Отличить одно от другого обязательно, иначе скрытый
 * переключатель выключил бы настройку на камере.
 */
export function booleanPatch(
  original: Record<string, unknown>,
  draft: Record<string, DraftValue>,
  keys: string[],
): SettingsPatch {
  const patch: SettingsPatch = {};
  for (const key of keys) {
    const raw = draft[key];
    if (!isBoolean(raw)) continue;
    if (original[key] === raw) continue;
    patch[key] = raw;
  }
  return patch;
}

/** Есть ли что сохранять. Пустой объект — нечего, и кнопка неактивна. */
export function isEmptyPatch(patch: SettingsPatch): boolean {
  return Object.keys(patch).length === 0;
}

/**
 * Проверяет, что размер кадра записан как «1920x1080».
 *
 * Прошивка отклоняет всё остальное, но узнать об этом после сохранения —
 * значит погасить поток камеры на время записи. Лучше не отправлять.
 */
export function isValidSize(value: string): boolean {
  return /^\d{2,5}x\d{2,5}$/i.test(value.trim());
}

/** Допустимые кодеки основного потока. */
export const VIDEO_CODECS = ['h264', 'h265'] as const;

/** Допустимые режимы ИК-фильтра. */
export const IR_CUT_MODES = ['auto', 'on', 'off'] as const;

/** Типовые размеры кадра: их и предлагаем кнопками. */
export const MAIN_SIZES = ['1920x1080', '1280x960', '1280x720'] as const;

/** Типовые размеры кадра для дополнительного потока. */
export const SUB_SIZES = ['704x576', '640x480', '640x360'] as const;
