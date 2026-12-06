/**
 * Чат с системой из мобильного приложения.
 *
 * Отдельный модуль, а не методы ApiClient: часть запросов — не JSON, а
 * адреса для плеера (`react-native-video` играет по URI с заголовком
 * авторизации), и держать их рядом с остальными удобнее здесь.
 */

/** Файл, который помощник прислал в ответ. */
export interface AssistantMedia {
  kind: 'video' | 'photo';
  /** Подпись: камера, время и описание кадра. */
  caption: string;
  camera: string;
  /** Время события в ISO. */
  when: string;
  /** Идентификатор записи: по нему берётся клип. */
  recording_id?: string;
  /** Идентификатор события: по нему берётся снимок. */
  event_id?: string;
}

/** Ответ помощника. */
export interface AssistantAnswer {
  text: string;
  media?: AssistantMedia;
}

/**
 * Адрес озвучки.
 *
 * Текст уходит в query: плеер не умеет POST, а ответ обычно короче
 * нескольких сотен символов.
 */
export function speechUrl(baseUrl: string, text: string): string {
  const base = baseUrl.replace(/\/+$/, '');
  return `${base}/api/v1/assistant/speech?text=${encodeURIComponent(text)}`;
}

/** Адрес файла, присланного помощником. */
export function mediaUrl(
  baseUrl: string,
  media: AssistantMedia,
): string | null {
  const base = baseUrl.replace(/\/+$/, '');
  if (media.kind === 'video' && media.recording_id) {
    return `${base}/api/v1/assistant/media/recording/${media.recording_id}`;
  }
  if (media.kind === 'photo' && media.event_id) {
    return `${base}/api/v1/assistant/media/event/${media.event_id}`;
  }
  return null;
}
