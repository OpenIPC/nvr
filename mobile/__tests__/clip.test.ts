/**
 * Ссылка на фрагмент записи.
 *
 * Ссылку открывает браузер или системный плеер телефона, а не приложение:
 * заголовок Authorization туда подставить некому, поэтому токен обязан
 * ехать в query. Если он потеряется или экранируется неправильно, сервер
 * ответит 401 и кнопка «Сохранить фрагмент» будет молча не работать —
 * тест держит формат ссылки.
 */

import { buildClipUrl, clipFileName } from '../src/net/clip';

describe('buildClipUrl', () => {
  const base = 'http://192.168.1.51:8080';

  it('собирает путь, границы, имя и токен', () => {
    const url = buildClipUrl(base, {
      path: 'local:cam1/2026-12-05_22-00-00.mp4',
      from: 12.48,
      to: 18.32,
      name: 'Камера двора_22-00-12_22-00-18.mp4',
      token: 'eyJhbGciOi.abc.def',
    });

    expect(url.startsWith(`${base}/api/v1/recordings/clip?`)).toBe(true);
    // Путь экранируется целиком: двоеточие и слэши внутри значения.
    expect(url).toContain('path=local%3Acam1%2F2026-12-05_22-00-00.mp4');
    expect(url).toContain('from=12.480');
    expect(url).toContain('to=18.320');
    // Имя камеры русское — в ссылке оно должно быть в процентах.
    expect(url).toContain(`name=${encodeURIComponent('Камера двора_22-00-12_22-00-18.mp4')}`);
    expect(url).toContain('jwt=eyJhbGciOi.abc.def');
  });

  it('сохраняет доли секунды: кадр — это 1/25', () => {
    const url = buildClipUrl(base, {
      path: 'local:a.mp4',
      from: 5.04,
      to: 5.08,
      name: 'a.mp4',
      token: 't',
    });
    expect(url).toContain('from=5.040');
    expect(url).toContain('to=5.080');
  });

  it('не оставляет двойного слэша у адреса с завершающим слэшем', () => {
    const url = buildClipUrl('http://nvr.local:8080/', {
      path: 'local:a.mp4',
      from: 0,
      to: 1,
      name: 'a.mp4',
      token: 't',
    });
    expect(url).toContain('http://nvr.local:8080/api/v1/recordings/clip?');
  });
});

describe('clipFileName', () => {
  it('берёт время от начала записи, а не от начала суток', () => {
    // Запись началась в 23:59:58, фрагмент — с третьей по шестую секунду,
    // то есть уже после полуночи. В имени должны быть настоящие часы.
    const name = clipFileName(
      'Двор',
      new Date(2026, 11, 5, 23, 59, 58).toISOString(),
      2,
      5,
    );
    expect(name).toMatch(/^Двор_\d{2}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}\.mp4$/);
    const [, fromClock, toClock] = name.replace(/\.mp4$/, '').split('_');
    expect(fromClock.split('-').map(Number).slice(0, 2)).toEqual([0, 0]);
    expect(toClock.split('-').map(Number).slice(0, 2)).toEqual([0, 0]);
  });

  it('убирает из названия камеры символы, недопустимые в имени файла', () => {
    const name = clipFileName('Вход/Запад: 2', new Date().toISOString(), 0, 3);
    expect(name).not.toContain('/');
    expect(name).not.toContain(':');
    expect(name.startsWith('Вход Запад  2_')).toBe(true);
  });

  it('подставляет имя по умолчанию, если название камеры пустое', () => {
    const name = clipFileName('  ', new Date().toISOString(), 0, 3);
    expect(name.startsWith('clip_')).toBe(true);
  });
});
