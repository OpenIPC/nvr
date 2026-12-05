/**
 * Сборка патча настроек камеры.
 *
 * Самое хрупкое место экрана: если патч окажется шире, чем нужно, правка
 * одного поля перезапустит кодировщик камеры и оборвёт запись в архиве;
 * если уже — настройка молча не сохранится, а человек будет уверен, что
 * сохранил. Тесты держат именно эти два случая.
 */

import {
  booleanPatch,
  isEmptyPatch,
  isValidSize,
  numberPatch,
  parseNumber,
  stringPatch,
} from '../src/net/cameraSettings';

describe('parseNumber', () => {
  it('разбирает число и запятую как разделитель', () => {
    expect(parseNumber('25')).toBe(25);
    expect(parseNumber('20,5')).toBe(20.5);
    expect(parseNumber(' 4096 ')).toBe(4096);
  });

  it('пустую строку и мусор считает «не задано»', () => {
    expect(parseNumber('')).toBeUndefined();
    expect(parseNumber('   ')).toBeUndefined();
    expect(parseNumber('много')).toBeUndefined();
    expect(parseNumber(true)).toBeUndefined();
  });

  it('ноль — это число, а не «пусто»', () => {
    // Ноль в битрейте или пороге осмыслен, и терять его нельзя.
    expect(parseNumber('0')).toBe(0);
  });
});

describe('numberPatch', () => {
  const original = { main_fps: 20, main_bitrate: 4096 };

  it('отправляет только изменённое поле', () => {
    const patch = numberPatch(original, { main_fps: '25', main_bitrate: '4096' }, [
      'main_fps',
      'main_bitrate',
    ]);
    expect(patch).toEqual({ main_fps: 25 });
  });

  it('стёртое поле не отправляет: это способ передумать, а не ноль', () => {
    const patch = numberPatch(original, { main_fps: '' }, ['main_fps']);
    expect(patch).toEqual({});
  });

  it('изменение на ноль отправляет, если в камере было другое', () => {
    const patch = numberPatch({ sub_bitrate: 512 }, { sub_bitrate: '0' }, ['sub_bitrate']);
    expect(patch).toEqual({ sub_bitrate: 0 });
  });

  it('ничего не изменилось — пустой патч', () => {
    expect(isEmptyPatch(numberPatch(original, { main_fps: '20' }, ['main_fps']))).toBe(true);
  });
});

describe('stringPatch', () => {
  it('отправляет изменённую строку и позволяет стереть шаблон', () => {
    const original = { osd_template: 'openIPC', main_codec: 'h264' };
    expect(stringPatch(original, { osd_template: 'NVR' }, ['osd_template'])).toEqual({
      osd_template: 'NVR',
    });
    expect(stringPatch(original, { osd_template: '' }, ['osd_template'])).toEqual({
      osd_template: '',
    });
  });

  it('не отправляет то же самое значение', () => {
    const original = { main_codec: 'h264' };
    expect(stringPatch(original, { main_codec: 'h264' }, ['main_codec'])).toEqual({});
  });

  it('отсутствующее в черновике поле пропускает', () => {
    expect(stringPatch({ main_codec: 'h264' }, {}, ['main_codec'])).toEqual({});
  });
});

describe('booleanPatch', () => {
  it('отправляет изменённый переключатель', () => {
    expect(booleanPatch({ mirror: false }, { mirror: true }, ['mirror'])).toEqual({ mirror: true });
  });

  it('undefined — это «переключателя нет», а не «выключено»', () => {
    // Иначе скрытый переключатель выключил бы настройку на камере.
    expect(booleanPatch({ mirror: true }, { mirror: undefined }, ['mirror'])).toEqual({});
  });

  it('явное false отличается от отсутствия значения', () => {
    expect(booleanPatch({ sub_enabled: true }, { sub_enabled: false }, ['sub_enabled'])).toEqual({
      sub_enabled: false,
    });
  });
});

describe('isValidSize', () => {
  it('принимает размер в виде 1920x1080', () => {
    expect(isValidSize('1920x1080')).toBe(true);
    expect(isValidSize('704x576')).toBe(true);
    expect(isValidSize('1280X720')).toBe(true);
  });

  it('не принимает мусор: прошивка отклонит его уже после перезапуска потока', () => {
    expect(isValidSize('1920*1080')).toBe(false);
    expect(isValidSize('HD')).toBe(false);
    expect(isValidSize('1920x')).toBe(false);
    expect(isValidSize('')).toBe(false);
  });
});
