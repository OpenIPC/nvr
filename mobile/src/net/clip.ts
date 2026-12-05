/**
 * Ссылка на вырезанный фрагмент записи.
 *
 * Сервер режет файл сам (`GET /api/v1/recordings/clip`) и отдаёт готовый
 * mp4: телефону не нужно скачивать запись целиком, чтобы сохранить
 * десятисекундный эпизод, и не нужен ffmpeg на устройстве.
 *
 * Границы передаются в секундах с долями. Кадр — это 1/25 или 1/30
 * секунды, поэтому целых секунд мало: оператор отмечает именно тот кадр,
 * который видит на экране.
 */

import { joinUrl } from './address';

export interface ClipRequest {
  /** Путь файла записи в том виде, в каком его отдал сервер (`local:...`). */
  path: string;
  /** Начало фрагмента в секундах от начала записи. */
  from: number;
  /** Конец фрагмента в секундах от начала записи. */
  to: number;
  /** Имя файла для сохранения, без пути. */
  name: string;
  /** Токен доступа: файл открывает системный плеер, а он не шлёт заголовки. */
  token: string;
}

/**
 * Собирает адрес фрагмента.
 *
 * Токен идёт в query, а не в заголовке: ссылку открывает браузер или
 * системный плеер телефона, и подставить туда `Authorization` некому.
 */
export function buildClipUrl(baseUrl: string, request: ClipRequest): string {
  const params = [
    `path=${encodeURIComponent(request.path)}`,
    `from=${request.from.toFixed(3)}`,
    `to=${request.to.toFixed(3)}`,
    `name=${encodeURIComponent(request.name)}`,
    `jwt=${encodeURIComponent(request.token)}`,
  ].join('&');

  return `${joinUrl(baseUrl, '/api/v1/recordings/clip')}?${params}`;
}

/**
 * Имя файла фрагмента: камера и два момента времени.
 *
 * Моменты считаются от начала записи, а не от начала суток: запись может
 * пересекать полночь, и «23:59:58–00:00:03» читалось бы как ошибка.
 */
export function clipFileName(
  cameraName: string,
  startTime: string,
  from: number,
  to: number,
): string {
  const start = new Date(startTime);
  const base = Number.isNaN(start.getTime()) ? 0 : start.getTime();

  const clock = (offset: number) => {
    const at = new Date(base + offset * 1000);
    const pad = (value: number) => value.toString().padStart(2, '0');
    return [
      pad(at.getHours()),
      pad(at.getMinutes()),
      pad(at.getSeconds()),
    ].join('-');
  };

  // Название камеры может содержать что угодно: сервер всё равно вычистит
  // имя файла, но слэши и кавычки лучше убрать здесь, чтобы в интерфейсе
  // не мелькало то, чего в файле не будет.
  const safeName = cameraName.replace(/[\\/:*?"<>|]+/g, ' ').trim() || 'clip';

  return `${safeName}_${clock(from)}_${clock(to)}.mp4`;
}
