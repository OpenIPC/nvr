package telegrambot

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/notify"
)

// fakeTelegram — минимальный Bot API: скачивание голосового и отправка
// ответа. Нужен, чтобы проверить весь путь сообщения без живого Telegram.
type fakeTelegram struct {
	mu       sync.Mutex
	sent     []string
	actions  []string
	audio    []byte
	gotFiles int
	// voices — голосовые ответы: тело файла и подпись.
	voices []struct {
		Caption string
		Bytes   int
	}
}

func (f *fakeTelegram) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"voice/q.oga"}}`))
		case strings.HasPrefix(path, "/file/bot"):
			f.mu.Lock()
			f.gotFiles++
			f.mu.Unlock()
			_, _ = w.Write(f.audio)
		case strings.HasSuffix(path, "/sendChatAction"):
			_ = r.ParseForm()
			f.mu.Lock()
			f.actions = append(f.actions, r.FormValue("action"))
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(path, "/sendMessage"):
			_ = r.ParseForm()
			f.mu.Lock()
			f.sent = append(f.sent, r.FormValue("text"))
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
		case strings.HasSuffix(path, "/sendVoice"):
			if err := r.ParseMultipartForm(8 << 20); err != nil {
				t.Errorf("голосовое пришло не multipart: %v", err)
				return
			}
			var size int
			if fh, _, err := r.FormFile("voice"); err == nil {
				buf := make([]byte, 1024)
				n, _ := fh.Read(buf)
				size = n
				fh.Close()
			}
			f.mu.Lock()
			f.voices = append(f.voices, struct {
				Caption string
				Bytes   int
			}{Caption: r.FormValue("caption"), Bytes: size})
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":2}}`))
		default:
			t.Errorf("неожиданный запрос к Bot API: %s", path)
		}
	}
}

// TestVoiceMessageFullPath проверяет весь путь: голосовое → скачивание →
// распознавание → вопрос модели → ответ в чат.
//
// Тест держит именно стыки: разбор ссылки на файл, передачу звука в
// распознавание и то, что ответ уходит в тот же чат. Каждый из этих шагов
// по отдельности проверен, но вместе они ломаются тихо — бот просто молчит.
func TestVoiceMessageFullPath(t *testing.T) {
	asr := &fakeASR{text: "что было во дворе"}
	llm := &fakeLLM{answer: "Во дворе был один человек."}
	store := fakeStore{summary: Summary{Total: 3, ByClass: []ClassCount{{Class: "person", Count: 3}}}}

	tg := &fakeTelegram{audio: []byte("OggS-not-really")}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{}, fakeSettings{settings: settingsWithChat("42", true)}, store, asr, nil, llm)

	msg := &notify.Message{
		MessageID: 1,
		Chat:      notify.Chat{ID: 42, Type: "private", FirstName: "Иван"},
		Voice:     &notify.FileRef{FileID: "VOICE", Duration: 4},
	}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if tg.gotFiles != 1 {
		t.Fatalf("файл скачан %d раз, ожидался 1", tg.gotFiles)
	}
	if asr.saw != 1 {
		t.Fatalf("распознавание вызвано %d раз, ожидался 1", asr.saw)
	}
	if llm.question != "что было во дворе" {
		t.Errorf("модель получила вопрос %q", llm.question)
	}
	if len(tg.sent) != 1 {
		t.Fatalf("отправлено %d сообщений, ожидалось 1: %v", len(tg.sent), tg.sent)
	}
	if tg.sent[0] != "Во дворе был один человек." {
		t.Errorf("ответ = %q", tg.sent[0])
	}
	// Индикатор «печатает» должен появиться: распознавание занимает
	// секунды, и без него человек думает, что бот не отвечает.
	if len(tg.actions) == 0 {
		t.Error("бот не показал, что печатает")
	}
}

// fakeSpeaker возвращает готовый «звук» и запоминает текст.
type fakeSpeaker struct {
	voice string
	text  string
	err   error
	calls int
}

func (f *fakeSpeaker) Speak(_ context.Context, text, voice string) ([]byte, error) {
	f.calls++
	f.text = text
	f.voice = voice
	if f.err != nil {
		return nil, f.err
	}
	return []byte("OggS-opus"), nil
}

// TestVoiceReply: при включённом голосовом ответе бот отправляет голосовое
// с текстом в подписи.
func TestVoiceReply(t *testing.T) {
	botCfg := domain.DefaultTelegramBotSettings()
	botCfg.VoiceReply = true
	botCfg.Voice = "baya"

	llm := &fakeLLM{answer: "Во дворе один человек."}
	speaker := &fakeSpeaker{}
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{},
		fakeSettings{settings: settingsWithChat("42", true), bot: &botCfg},
		fakeStore{}, nil, speaker, llm)

	msg := &notify.Message{Chat: notify.Chat{ID: 42}, Text: "что во дворе"}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if speaker.calls != 1 {
		t.Fatalf("синтез вызван %d раз, ожидался 1", speaker.calls)
	}
	if speaker.voice != "baya" {
		t.Errorf("голос = %q, ожидался baya", speaker.voice)
	}
	if speaker.text != "Во дворе один человек." {
		t.Errorf("озвучен текст %q", speaker.text)
	}
	if len(tg.voices) != 1 {
		t.Fatalf("голосовых ответов %d, ожидался 1; текстовых: %v", len(tg.voices), tg.sent)
	}
	if tg.voices[0].Caption != "Во дворе один человек." {
		t.Errorf("подпись = %q", tg.voices[0].Caption)
	}
	if len(tg.sent) != 0 {
		t.Errorf("текст отправлен дважды: %v", tg.sent)
	}
}

// TestVoiceReplyFallbackOnTTSError: если синтез не удался, ответ уходит
// текстом, а не пропадает.
func TestVoiceReplyFallbackOnTTSError(t *testing.T) {
	botCfg := domain.DefaultTelegramBotSettings()
	botCfg.VoiceReply = true

	speaker := &fakeSpeaker{err: errors.New("синтез недоступен")}
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{},
		fakeSettings{settings: settingsWithChat("42", true), bot: &botCfg},
		fakeStore{}, nil, speaker, &fakeLLM{answer: "Тихо."})

	msg := &notify.Message{Chat: notify.Chat{ID: 42}, Text: "что там"}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if len(tg.voices) != 0 {
		t.Error("голосовое не должно отправляться при ошибке синтеза")
	}
	if len(tg.sent) != 1 || tg.sent[0] != "Тихо." {
		t.Errorf("текстовый ответ: %v", tg.sent)
	}
}

// TestHelpStaysText: справку не читаем голосом.
func TestHelpStaysText(t *testing.T) {
	botCfg := domain.DefaultTelegramBotSettings()
	botCfg.VoiceReply = true

	speaker := &fakeSpeaker{}
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{},
		fakeSettings{settings: settingsWithChat("42", true), bot: &botCfg},
		fakeStore{}, nil, speaker, nil)

	bot.handleMessage(context.Background(), mustClient(t), "TOKEN",
		&notify.Message{Chat: notify.Chat{ID: 42}, Text: "/help"})

	if speaker.calls != 0 {
		t.Error("справку не нужно озвучивать")
	}
	if len(tg.sent) != 1 {
		t.Errorf("справка не отправлена: %v", tg.sent)
	}
}

// TestDisabledBotIgnoresMessages: выключенный бот не разбирает вопросы.
func TestDisabledBotIgnoresMessages(t *testing.T) {
	botCfg := domain.DefaultTelegramBotSettings()
	botCfg.Enabled = false

	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{},
		fakeSettings{settings: settingsWithChat("42", true), bot: &botCfg},
		fakeStore{}, nil, nil, &fakeLLM{answer: "не должно дойти"})

	// handleMessage вызывается только из Run, который выключенного бота не
	// опрашивает; проверяем сам признак.
	if bot.loadBotSettings(context.Background()).Enabled {
		t.Error("настройка «выключен» не прочиталась")
	}
}

// TestVoiceFromForeignChatRejected: чужому чату бот не отвечает по делу.
func TestVoiceFromForeignChatRejected(t *testing.T) {
	asr := &fakeASR{text: "секрет"}
	tg := &fakeTelegram{audio: []byte("x")}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{}, fakeSettings{settings: settingsWithChat("42", true)}, fakeStore{}, asr, nil, nil)

	msg := &notify.Message{
		Chat:  notify.Chat{ID: 777},
		Voice: &notify.FileRef{FileID: "V", Duration: 3},
	}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if asr.saw != 0 {
		t.Error("звук из чужого чата не должен уходить на распознавание")
	}
	if tg.gotFiles != 0 {
		t.Error("файл из чужого чата не должен скачиваться")
	}
	if len(tg.sent) != 1 || !strings.Contains(tg.sent[0], "не подключён") {
		t.Errorf("ожидался отказ, получено: %v", tg.sent)
	}
}

// TestTextQuestionAnswered: текстовая команда не требует ни звука, ни файла.
func TestTextQuestionAnswered(t *testing.T) {
	asr := &fakeASR{}
	llm := &fakeLLM{answer: "Пока всё спокойно."}
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{}, fakeSettings{settings: settingsWithChat("42", true)}, fakeStore{}, asr, nil, llm)

	msg := &notify.Message{Chat: notify.Chat{ID: 42}, Text: "как дела"}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if asr.saw != 0 {
		t.Error("для текста распознавание не нужно")
	}
	if len(tg.sent) != 1 || tg.sent[0] != "Пока всё спокойно." {
		t.Errorf("ответ: %v", tg.sent)
	}
}

// TestHelpCommandDoesNotUseModel: справка отвечает даже без модели.
func TestHelpCommandDoesNotUseModel(t *testing.T) {
	llm := &fakeLLM{answer: "модель ответила"}
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{}, fakeSettings{settings: settingsWithChat("42", true)}, fakeStore{}, nil, nil, llm)

	msg := &notify.Message{Chat: notify.Chat{ID: 42}, Text: "/help"}
	bot.handleMessage(context.Background(), mustClient(t), "TOKEN", msg)

	if llm.question != "" {
		t.Error("справка не должна ходить в модель")
	}
	if len(tg.sent) != 1 || !strings.Contains(tg.sent[0], "Голосовое общение") {
		t.Errorf("ответ: %v", tg.sent)
	}
}

// mustClient собирает клиент Telegram для теста.
func mustClient(t *testing.T) *notify.Telegram {
	t.Helper()
	client, err := notify.NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}
	return client
}

// TestRunSkipsWithoutToken: без токена бот не обращается к Telegram.
func TestRunSkipsWithoutToken(t *testing.T) {
	settings := &domain.ServerSettings{}
	settings.Notifications.Telegram.Enabled = true
	// Токен пуст — как на установке, где Telegram ещё не настроен.
	bot := New(Config{}, fakeSettings{settings: settings}, fakeStore{}, nil, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go bot.Run(ctx)

	// Ждём, пока цикл отметит состояние: обращений к сети быть не должно,
	// иначе тест упал бы на попытке соединения.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		bot.mu.Lock()
		state := bot.lastErr
		bot.mu.Unlock()
		if strings.Contains(state, "ждёт токен") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("бот не отметил отсутствие токена")
}

// TestSplitLongAnswer: длинный ответ модели режется, а не отклоняется.
func TestSplitLongAnswer(t *testing.T) {
	tg := &fakeTelegram{}
	srv := httptest.NewServer(tg.handler(t))
	defer srv.Close()

	restore := notify.UseAPIBase(srv.URL)
	defer restore()

	bot := New(Config{ReplyLimit: 50}, fakeSettings{settings: settingsWithChat("42", true)}, fakeStore{}, nil, nil, nil)
	bot.send(context.Background(), mustClient(t), "TOKEN", 42, strings.Repeat("слово ", 40))

	if len(tg.sent) < 2 {
		t.Fatalf("длинный текст ушёл одним сообщением: %d", len(tg.sent))
	}
	for _, part := range tg.sent {
		if len([]rune(part)) > 50 {
			t.Errorf("часть длиннее предела: %d", len([]rune(part)))
		}
	}
}
