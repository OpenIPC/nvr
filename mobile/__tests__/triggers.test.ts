import { describeTriggers, eventOffsetSec } from '../src/events';
import type { DetectionEvent } from '../src/events';

/**
 * Заглушка перевода: describeTriggers не должен зависеть от настоящего
 * i18next, иначе тест потянет за собой инициализацию локалей.
 */
const t = ((key: string) =>
  ({
    'events.triggerLine': 'линия',
    'events.triggerFace': 'лицо',
    'events.triggerPlate': 'номер',
    'events.triggerAudio': 'звук',
    'events.triggerObject': 'объект',
  })[key] ?? key) as any;

function event(partial: Partial<DetectionEvent>): DetectionEvent {
  return {
    id: 'e1',
    camera_id: 'c1',
    timestamp: '2026-12-06T10:00:00Z',
    object_class: 'car',
    confidence: 0.8,
    ...partial,
  };
}

describe('describeTriggers', () => {
  it('перечисляет лицо и номер, не повторяя класс объекта', () => {
    const text = describeTriggers(
      event({
        triggers: [
          { type: 'plate', detail: 'А123ВС45' },
          { type: 'face', detail: 'Иван' },
          { type: 'object', detail: 'car' },
        ],
      }),
      t,
    );
    expect(text).toBe('номер: А123ВС45, лицо: Иван');
  });

  it('возвращает прежнее описание, если массив пуст', () => {
    // Сервер прежней версии: triggers нет вовсе.
    expect(describeTriggers(event({ trigger_type: 'plate' }), t)).toBe('номер');
  });

  it('не повторяет одинаковые причины дважды', () => {
    const text = describeTriggers(
      event({
        triggers: [
          { type: 'face', detail: 'Иван' },
          { type: 'face', detail: 'Иван' },
        ],
      }),
      t,
    );
    expect(text).toBe('лицо: Иван');
  });
});

describe('eventOffsetSec', () => {
  it('считает секунду внутри клипа', () => {
    expect(
      eventOffsetSec('2026-12-07T00:20:43+03:00', '2026-12-07T00:20:26+03:00'),
    ).toBe(17);
  });

  it('событие раньше клипа не даёт отрицательную перемотку', () => {
    // Расхождение часов камеры и сервера — обычное дело; начинаем с нуля.
    expect(
      eventOffsetSec('2026-12-07T00:20:20+03:00', '2026-12-07T00:20:26+03:00'),
    ).toBe(0);
  });

  it('неразборчивые даты дают начало клипа', () => {
    expect(eventOffsetSec('', '2026-12-07T00:20:26+03:00')).toBe(0);
    expect(eventOffsetSec('2026-12-07T00:20:43+03:00', '')).toBe(0);
  });
});
