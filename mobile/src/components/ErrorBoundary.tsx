import React from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';

import { colors, radius, spacing } from '../theme';

type Props = {
  children: React.ReactNode;
  /** Что показать вместо упавшего содержимого, кроме текста ошибки. */
  onReset?: () => void;
  /** Подпись кнопки возврата. */
  resetLabel?: string;
};

type State = { error: Error | null };

/**
 * Ловит ошибки отрисовки и показывает их вместо пустого экрана.
 *
 * Зачем: React Native при ошибке в дереве компонентов размонтирует его
 * целиком, и человек видит серый экран без единого слова — по нему нельзя
 * ни понять, что случилось, ни вернуться назад. Особенно обидно, когда
 * падает один тяжёлый экран (плеер, карта), а всё остальное приложение
 * работает.
 *
 * Текст ошибки показываем как есть: это не «красивое сообщение для
 * пользователя», а данные для того, кто будет разбираться. Кнопка
 * возврата обязательна — иначе из упавшего экрана не выбраться.
 */
export default class ErrorBoundary extends React.Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error): void {
    // В logcat это видно через `adb logcat -s ReactNativeJS`; без записи
    // причина осталась бы только на экране телефона.
    console.error('Экран упал:', error);
  }

  render(): React.ReactNode {
    const { error } = this.state;
    if (!error) return this.props.children;

    return (
      <View style={styles.container}>
        <Text style={styles.title}>Экран не открылся</Text>
        <Text style={styles.details}>{error.message}</Text>
        <Pressable
          style={styles.button}
          onPress={() => {
            this.setState({ error: null });
            this.props.onReset?.();
          }}
        >
          <Text style={styles.buttonText}>{this.props.resetLabel ?? 'Назад'}</Text>
        </Pressable>
      </View>
    );
  }
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    padding: spacing.lg,
    gap: spacing.md,
    backgroundColor: colors.background,
  },
  title: { fontSize: 18, fontWeight: '700', color: colors.text },
  details: {
    fontSize: 13,
    color: colors.textSecondary,
    textAlign: 'center',
  },
  button: {
    paddingHorizontal: spacing.lg,
    paddingVertical: spacing.sm,
    borderRadius: radius.sm,
    backgroundColor: colors.surface,
  },
  buttonText: { color: colors.primary, fontWeight: '600' },
});
