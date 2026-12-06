import React, { useCallback, useRef, useState } from 'react';
import {
  ActivityIndicator,
  FlatList,
  Image,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import Video from 'react-native-video';
import { useTranslation } from 'react-i18next';

import { useApp } from '../state/AppContext';
import { describeNetworkError } from '../net/api';
import type { AssistantAnswer, AssistantMedia } from '../net/assistant';
import { mediaUrl, speechUrl } from '../net/assistant';
import { colors, radius, spacing } from '../theme';

/** Сообщение ленты. */
interface Message {
  id: string;
  mine: boolean;
  text: string;
  media?: AssistantMedia;
  /** Ошибка отправки: показываем в ленте, а не всплывающим окном. */
  failed?: boolean;
}

/**
 * Экран «Помощник»: разговор с системой.
 *
 * Тот же разговор, что в Telegram, но внутри приложения: вопрос, ответ,
 * озвучка ответа и файл с камеры. Логика ответа живёт на сервере — здесь
 * только ввод и показ, поэтому ответы в мессенджере и в приложении не
 * расходятся.
 *
 * История хранится в состоянии экрана: она нужна, чтобы видеть цепочку
 * «спросил — ответил», а не как архив переписки. Перезапуск приложения её
 * очищает — сервер переписку не ведёт намеренно.
 */
export default function AssistantScreen({ onBack }: { onBack: () => void }) {
  const { t } = useTranslation();
  const { client, baseUrl, token } = useApp();

  const [messages, setMessages] = useState<Message[]>([]);
  const [draft, setDraft] = useState('');
  const [sending, setSending] = useState(false);
  // Текст, который сейчас озвучивается: у каждого ответа своя кнопка.
  const [speaking, setSpeaking] = useState<string | null>(null);
  const listRef = useRef<FlatList<Message>>(null);

  const scrollToEnd = useCallback(() => {
    // Лента растёт вниз: после ответа прокручиваем, иначе человек не
    // увидит, что пришло.
    requestAnimationFrame(() => listRef.current?.scrollToEnd({ animated: true }));
  }, []);

  const send = useCallback(async () => {
    const text = draft.trim();
    if (!text || sending || !client) return;

    const mine: Message = { id: `u-${Date.now()}`, mine: true, text };
    setMessages((prev) => [...prev, mine]);
    setDraft('');
    setSending(true);
    scrollToEnd();

    try {
      const answer: AssistantAnswer = await client.askAssistant(text);
      setMessages((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          mine: false,
          text: answer.text,
          media: answer.media,
        },
      ]);
    } catch (e) {
      const reason = describeNetworkError(e);
      setMessages((prev) => [
        ...prev,
        { id: `e-${Date.now()}`, mine: false, text: reason, failed: true },
      ]);
    } finally {
      setSending(false);
      scrollToEnd();
    }
  }, [client, draft, scrollToEnd, sending]);

  const renderItem = ({ item }: { item: Message }) => (
    <View
      style={[
        styles.bubble,
        item.mine ? styles.bubbleMine : styles.bubbleOther,
        item.failed && styles.bubbleFailed,
      ]}
    >
      <Text style={styles.bubbleText}>{item.text}</Text>

      {item.media && (
        <MediaView
          baseUrl={baseUrl}
          token={token}
          media={item.media}
        />
      )}

      {!item.mine && !item.failed && item.text.length > 0 && (
        <Pressable
          style={styles.speakButton}
          onPress={() => setSpeaking(speechUrl(baseUrl, item.text))}
        >
          <Text style={styles.speakButtonText}>{t('assistant.listen')}</Text>
        </Pressable>
      )}
    </View>
  );

  return (
    <KeyboardAvoidingView
      style={styles.container}
      behavior={Platform.OS === 'ios' ? 'padding' : undefined}
    >
      <View style={styles.header}>
        <Pressable style={styles.back} onPress={onBack}>
          <Text style={styles.backText}>‹</Text>
        </Pressable>
        <View style={{ flex: 1 }}>
          <Text style={styles.title}>{t('assistant.title')}</Text>
          <Text style={styles.subtitle}>{t('assistant.subtitle')}</Text>
        </View>
      </View>

      {messages.length === 0 ? (
        <View style={styles.empty}>
          <Text style={styles.emptyTitle}>{t('assistant.emptyTitle')}</Text>
          {[
            t('assistant.example1'),
            t('assistant.example2'),
            t('assistant.example3'),
          ].map((example) => (
            <Pressable
              key={example}
              style={styles.example}
              onPress={() => setDraft(example)}
            >
              <Text style={styles.exampleText}>{example}</Text>
            </Pressable>
          ))}
        </View>
      ) : (
        <FlatList
          ref={listRef}
          data={messages}
          keyExtractor={(m) => m.id}
          renderItem={renderItem}
          contentContainerStyle={styles.list}
          onContentSizeChange={scrollToEnd}
        />
      )}

      <View style={styles.inputRow}>
        <TextInput
          style={styles.input}
          value={draft}
          onChangeText={setDraft}
          placeholder={t('assistant.placeholder')}
          placeholderTextColor={colors.textSecondary}
          multiline
          // Подсказки ввода: можно надиктовать вопрос клавиатурой, ничего
          // не нажимая в приложении.
          returnKeyType="send"
          onSubmitEditing={() => void send()}
        />
        <Pressable
          style={[styles.send, (!draft.trim() || sending) && styles.sendDisabled]}
          onPress={() => void send()}
          disabled={!draft.trim() || sending}
        >
          {sending ? (
            <ActivityIndicator color={colors.background} size="small" />
          ) : (
            <Text style={styles.sendText}>{t('assistant.send')}</Text>
          )}
        </Pressable>
      </View>

      {/* Озвучка ответа: один плеер на экран, источник меняется по нажатию. */}
      {speaking && (
        <Video
          source={{ uri: speaking, headers: { Authorization: `Bearer ${token}` } }}
          style={styles.hiddenAudio}
          onEnd={() => setSpeaking(null)}
          onError={() => setSpeaking(null)}
          playInBackground={false}
        />
      )}
    </KeyboardAvoidingView>
  );
}

/** Показ присланного файла: изображение или плеер. */
function MediaView({
  baseUrl,
  token,
  media,
}: {
  baseUrl: string;
  token: string | null;
  media: AssistantMedia;
}) {
  const uri = mediaUrl(baseUrl, media);
  if (!uri) return null;

  const source = { uri, headers: { Authorization: `Bearer ${token}` } };

  if (media.kind === 'photo') {
    return <Image source={source} style={styles.media} resizeMode="cover" />;
  }
  return (
    <Video
      source={source}
      style={styles.media}
      controls
      resizeMode="contain"
    />
  );
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: colors.background },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: spacing.md,
    paddingTop: spacing.md,
    paddingBottom: spacing.sm,
  },
  back: { paddingRight: spacing.md },
  backText: { color: colors.primary, fontSize: 22 },
  title: { color: colors.text, fontSize: 20, fontWeight: '600' },
  subtitle: { color: colors.textSecondary, fontSize: 12, marginTop: 2 },
  list: { padding: spacing.md, gap: spacing.sm },
  bubble: {
    maxWidth: '92%',
    padding: spacing.md,
    borderRadius: radius.md,
    marginBottom: spacing.sm,
  },
  bubbleMine: {
    alignSelf: 'flex-end',
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
  },
  bubbleOther: { alignSelf: 'flex-start', backgroundColor: colors.surface },
  bubbleFailed: { borderWidth: 1, borderColor: '#c0392b' },
  bubbleText: { color: colors.text, fontSize: 15, lineHeight: 21 },
  speakButton: { marginTop: spacing.sm, alignSelf: 'flex-start' },
  speakButtonText: { color: colors.primary, fontSize: 13 },
  media: {
    width: 240,
    height: 160,
    borderRadius: radius.md,
    marginTop: spacing.sm,
    backgroundColor: '#000',
  },
  empty: { flex: 1, padding: spacing.lg, justifyContent: 'center' },
  emptyTitle: {
    color: colors.text,
    fontSize: 16,
    fontWeight: '600',
    marginBottom: spacing.md,
  },
  example: {
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    padding: spacing.md,
    marginBottom: spacing.sm,
  },
  exampleText: { color: colors.text, fontSize: 14 },
  inputRow: {
    flexDirection: 'row',
    alignItems: 'flex-end',
    padding: spacing.md,
    gap: spacing.sm,
    borderTopWidth: 1,
    borderTopColor: colors.border,
  },
  input: {
    flex: 1,
    maxHeight: 120,
    color: colors.text,
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    fontSize: 15,
  },
  send: {
    backgroundColor: colors.primary,
    borderRadius: radius.md,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.md,
  },
  sendDisabled: { opacity: 0.5 },
  sendText: { color: colors.background, fontSize: 14, fontWeight: '600' },
  hiddenAudio: { width: 0, height: 0 },
});
