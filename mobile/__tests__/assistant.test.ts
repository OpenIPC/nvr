import { mediaUrl, speechUrl } from '../src/net/assistant';

/**
 * Проверки адресов чата.
 *
 * Здесь легко ошибиться незаметно: приложение покажет пустую рамку вместо
 * файла, а причина будет в собранном неверно адресе. Поэтому проверяем и
 * сборку URL, и экранирование текста.
 */
describe('assistant url helpers', () => {
  test('speechUrl экранирует текст вопроса', () => {
    const url = speechUrl('http://nvr:8080/', 'что было? 5 & 6');
    expect(url).toBe(
      'http://nvr:8080/api/v1/assistant/speech?text=' +
        encodeURIComponent('что было? 5 & 6'),
    );
    // Двойной слэш перед api ломает маршрут.
    expect(url).not.toContain('8080//api');
  });

  test('mediaUrl для записи ведёт на recording', () => {
    const url = mediaUrl('http://nvr:8080', {
      kind: 'video',
      caption: '',
      camera: 'Двор',
      when: '2026-12-06T22:00:00Z',
      recording_id: 'rec-1',
    });
    expect(url).toBe('http://nvr:8080/api/v1/assistant/media/recording/rec-1');
  });

  test('mediaUrl для снимка ведёт на event', () => {
    const url = mediaUrl('http://nvr:8080', {
      kind: 'photo',
      caption: '',
      camera: 'Двор',
      when: '2026-12-06T22:00:00Z',
      event_id: 'evt-1',
    });
    expect(url).toBe('http://nvr:8080/api/v1/assistant/media/event/evt-1');
  });

  test('mediaUrl без идентификатора возвращает null', () => {
    expect(
      mediaUrl('http://nvr', {
        kind: 'video',
        caption: '',
        camera: 'Двор',
        when: '',
      }),
    ).toBeNull();
  });
});
