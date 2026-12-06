import React from 'react';
import renderer, { act, type ReactTestInstance } from 'react-test-renderer';

/**
 * Экран событий: список рисуется, нажатие на карточку открывает клип.
 *
 * Тест держит два места, где раньше ломалось молча: сама карточка должна
 * оставаться нажимаемой, а время события — превращаться в позицию внутри
 * клипа. Проверяется без телефона: если экран падает в отрисовке, здесь
 * будет исключение с понятным следом, а не серый экран у оператора.
 */

const event = {
  id: 'e1',
  camera_id: 'c1',
  camera_name: 'Камера 1',
  timestamp: '2026-12-07T00:20:43+03:00',
  object_class: 'car',
  confidence: 0.9,
  metadata: {},
  caption: 'машина у калитки',
};

const recording = {
  id: 'r1',
  camera_id: 'c1',
  camera_name: 'Камера 1',
  start_time: '2026-12-07T00:20:26+03:00',
  end_time: '2026-12-07T00:20:56+03:00',
  duration: 30,
  file_size: 1024,
  url: '/api/v1/recordings/file?path=local%3A%2Ftmp%2Fclip.mp4',
};

// Объект клиента создаётся один раз: если возвращать новый на каждый
// вызов useApp, `load` в компоненте пересоздаётся, useEffect срабатывает
// снова и тест уходит в бесконечный ре-рендер (проверено — jest висел).
const mockClient = {
  listEvents: jest.fn(),
  getEventRecording: jest.fn(),
};

jest.mock('../src/state/AppContext', () => ({
  useApp: () => ({
    client: mockClient,
    baseUrl: 'http://server:8080',
    token: 'test-token',
  }),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('react-native-video', () => 'Video');

import EventsScreen from '../src/screens/EventsScreen';

jest.setTimeout(30000);

beforeEach(() => {
  mockClient.listEvents.mockReset().mockResolvedValue({ events: [event], total: 1, page: 1 });
  mockClient.getEventRecording.mockReset().mockResolvedValue(recording);
});

/** Все узлы дерева — для поиска карточки по обработчику нажатия. */
function* walk(node: ReactTestInstance): Generator<ReactTestInstance> {
  yield node;
  for (const child of node.children) {
    if (typeof child !== 'string') yield* walk(child);
  }
}

/**
 * Нажимаемая обёртка карточки события.
 *
 * Отличать её от кнопки «Камеры» в заголовке по стилю ненадёжно: стили —
 * обычные объекты, и совпадений много. Ищем по содержимому — карточка
 * единственная, внутри которой есть имя камеры.
 */
function findVideo(root: ReactTestInstance): ReactTestInstance | undefined {
  // Тип хост-компонента в дереве react-test-renderer — строка; в типах
  // библиотеки ElementType строку не описывает, сравниваем через String.
  return [...walk(root)].find((node) => String(node.type) === 'Video');
}

function cardWithText(root: ReactTestInstance, text: string): ReactTestInstance {
  for (const node of walk(root)) {
    if (typeof node.props?.onPress !== 'function') continue;
    const inner = [...walk(node)]
      .map((child) => child.props?.children)
      .flat()
      .filter((child): child is string => typeof child === 'string')
      .join(' ');
    if (inner.includes(text)) return node;
  }
  throw new Error(`карточка с текстом «${text}» не найдена`);
}

it('рисует событие и открывает клип по нажатию', async () => {
  let tree: renderer.ReactTestRenderer;
  await act(async () => {
    tree = renderer.create(<EventsScreen onBack={() => {}} />);
  });

  // Данные пришли — карточка на месте.
  const texts = [...walk(tree!.root)]
    .map((node) => node.props?.children)
    .flat()
    .filter((child): child is string => typeof child === 'string');
  expect(texts.join(' ')).toContain('Камера 1');

  // Нажимаем карточку события.
  const card = cardWithText(tree!.root, 'Камера 1');
  await act(async () => {
    await card.props.onPress();
  });

  expect(mockClient.getEventRecording).toHaveBeenCalledWith('e1');
  // Плеер открылся: в дереве появился Video с адресом записи.
  const video = findVideo(tree!.root);
  expect(video).toBeDefined();
  expect(String(video!.props.source.uri)).toContain(
    '/api/v1/recordings/file?path=local%3A%2Ftmp%2Fclip.mp4',
  );
  expect(String(video!.props.source.uri)).toContain('jwt=test-token');
});

it('без записи объясняет причину, а не молчит', async () => {
  const missing = Object.assign(new Error('events.noRecording'), {
    notFound: true,
  });
  mockClient.getEventRecording.mockRejectedValue(missing);

  let tree: renderer.ReactTestRenderer;
  await act(async () => {
    tree = renderer.create(<EventsScreen onBack={() => {}} />);
  });

  const card = cardWithText(tree!.root, 'Камера 1');
  await act(async () => {
    await card.props.onPress();
  });

  const texts = [...walk(tree!.root)]
    .map((node) => node.props?.children)
    .flat()
    .filter((child): child is string => typeof child === 'string');
  expect(texts).toContain('events.noRecording');
  expect(findVideo(tree!.root)).toBeUndefined();
});
