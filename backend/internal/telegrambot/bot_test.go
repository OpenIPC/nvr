package telegrambot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/notify"
)

// fakeSettings отдаёт настройки с заданным чатом.
type fakeSettings struct {
	settings *domain.ServerSettings
	err      error
}

func (f fakeSettings) GetServerSettings(context.Context) (*domain.ServerSettings, error) {
	return f.settings, f.err
}

// fakeStore отдаёт заранее заданные данные.
type fakeStore struct {
	cameras []Camera
	summary Summary
	events  []Event
}

func (f fakeStore) Cameras(context.Context) ([]Camera, error) { return f.cameras, nil }
func (f fakeStore) Summary(context.Context, time.Time) (Summary, error) {
	return f.summary, nil
}
func (f fakeStore) RecentEvents(context.Context, time.Time, int) ([]Event, error) {
	return f.events, nil
}

// fakeASR возвращает заданный текст.
type fakeASR struct {
	text string
	err  error
	saw  int
}

func (f *fakeASR) Transcribe(context.Context, []byte) (string, error) {
	f.saw++
	return f.text, f.err
}

// fakeLLM запоминает вопрос и отдаёт ответ.
type fakeLLM struct {
	question string
	context  string
	answer   string
	err      error
}

func (f *fakeLLM) Answer(_ context.Context, question, contextText string) (string, error) {
	f.question = question
	f.context = contextText
	return f.answer, f.err
}

func settingsWithChat(chatID string, enabled bool) *domain.ServerSettings {
	s := &domain.ServerSettings{}
	s.Notifications.Telegram.Enabled = enabled
	s.Notifications.Telegram.BotToken = "TOKEN"
	s.Notifications.Telegram.ChatID = chatID
	return s
}

// TestChatAllowed проверяет правило доступа: доверенным считается чат
// уведомлений и явно перечисленные.
func TestChatAllowed(t *testing.T) {
	bot := New(Config{AllowedChats: []string{"-100999"}}, fakeSettings{}, fakeStore{}, nil, nil)

	settings := settingsWithChat("123456", true)

	if !bot.chatAllowed(settings, 123456) {
		t.Error("чат уведомлений должен быть разрешён")
	}
	if !bot.chatAllowed(settings, -100999) {
		t.Error("чат из списка должен быть разрешён")
	}
	if bot.chatAllowed(settings, 555) {
		t.Error("посторонний чат не должен быть разрешён")
	}
	if bot.chatAllowed(nil, 123456) {
		t.Error("без настроек доступа быть не должно")
	}
}

// TestLocalReplyHelp: команда /help отвечает без модели и без базы.
func TestLocalReplyHelp(t *testing.T) {
	bot := New(Config{}, fakeSettings{}, fakeStore{}, nil, nil)

	reply, ok := bot.localReply(context.Background(), "/help")
	if !ok || !strings.Contains(reply, "Голосовое общение") {
		t.Fatalf("справка не сформирована: ok=%v, %q", ok, reply)
	}

	// В группе Telegram приписывает имя бота: /status@nvr_bot.
	if _, ok := bot.localReply(context.Background(), "/status@nvr_bot"); !ok {
		t.Error("команда с именем бота не распознана")
	}
}

// TestQuestionRejectsLongVoice: длинное голосовое не скачиваем вовсе.
func TestQuestionRejectsLongVoice(t *testing.T) {
	asr := &fakeASR{text: "привет"}
	bot := New(Config{MaxVoiceSeconds: 30}, fakeSettings{}, fakeStore{}, asr, nil)

	msg := &notify.Message{
		Chat:  notify.Chat{ID: 1},
		Voice: &notify.FileRef{FileID: "V", Duration: 300},
	}

	_, err := bot.question(context.Background(), nil, "TOKEN", msg)
	if err == nil {
		t.Fatal("ожидался отказ")
	}
	if !strings.Contains(err.Error(), "слишком длинное") {
		t.Errorf("непонятный отказ: %v", err)
	}
	if asr.saw != 0 {
		t.Error("распознавание не должно запускаться")
	}
}

// TestQuestionWithoutASR просит написать текстом, если модели речи нет.
func TestQuestionWithoutASR(t *testing.T) {
	bot := New(Config{}, fakeSettings{}, fakeStore{}, nil, nil)
	msg := &notify.Message{
		Chat:  notify.Chat{ID: 1},
		Voice: &notify.FileRef{FileID: "V", Duration: 3},
	}

	_, err := bot.question(context.Background(), nil, "TOKEN", msg)
	if err == nil || !strings.Contains(err.Error(), "текстом") {
		t.Fatalf("ожидалась подсказка написать текстом, получено: %v", err)
	}
}

// TestAnswerUsesLLM: вопрос уходит модели вместе со сводкой.
func TestAnswerUsesLLM(t *testing.T) {
	store := fakeStore{
		cameras: []Camera{{Name: "Двор", Status: "online", Enabled: true}},
		summary: Summary{
			Total:   12,
			ByClass: []ClassCount{{Class: "person", Count: 9}, {Class: "car", Count: 3}},
		},
	}
	llm := &fakeLLM{answer: "Во дворе было 9 человек."}
	bot := New(Config{}, fakeSettings{}, store, nil, llm)

	reply := bot.answer(context.Background(), "что было во дворе")

	if reply != "Во дворе было 9 человек." {
		t.Errorf("ответ = %q", reply)
	}
	if !strings.Contains(llm.context, "человек — 9") {
		t.Errorf("в сводке нет счётчиков: %q", llm.context)
	}
	if !strings.Contains(llm.context, "Камеры: 1 работают") {
		t.Errorf("в сводке нет камер: %q", llm.context)
	}
	if llm.question != "что было во дворе" {
		t.Errorf("вопрос искажён: %q", llm.question)
	}
}

// TestAnswerWithoutLLMFallsBackToSummary: без модели показываем сводку.
func TestAnswerWithoutLLMFallsBackToSummary(t *testing.T) {
	store := fakeStore{summary: Summary{Total: 5, ByClass: []ClassCount{{Class: "car", Count: 5}}}}
	bot := New(Config{}, fakeSettings{}, store, nil, nil)

	reply := bot.answer(context.Background(), "что там")
	if !strings.Contains(reply, "Модель не настроена") {
		t.Errorf("нет пояснения про модель: %q", reply)
	}
	if !strings.Contains(reply, "машина — 5") {
		t.Errorf("нет сводки: %q", reply)
	}
}

// TestAnswerOnLLMError показывает сводку вместо пустоты.
func TestAnswerOnLLMError(t *testing.T) {
	store := fakeStore{summary: Summary{Total: 1, ByClass: []ClassCount{{Class: "dog", Count: 1}}}}
	bot := New(Config{}, fakeSettings{}, store, nil, &fakeLLM{err: errors.New("нет связи")})

	reply := bot.answer(context.Background(), "кто во дворе")
	if !strings.Contains(reply, "недоступна") || !strings.Contains(reply, "собака — 1") {
		t.Errorf("ответ без сводки: %q", reply)
	}
}

// TestSplitMessage: длинный текст режется по строкам, ничего не теряя.
func TestSplitMessage(t *testing.T) {
	text := strings.Join([]string{
		strings.Repeat("а", 40),
		strings.Repeat("б", 40),
		strings.Repeat("в", 40),
	}, "\n")

	chunks := splitMessage(text, 90)
	if len(chunks) < 2 {
		t.Fatalf("текст не разбит: %v", chunks)
	}
	for _, c := range chunks {
		// Предел считается в символах: кириллица занимает два байта,
		// и проверка по len() ругалась бы на корректную часть.
		if len([]rune(c)) > 90 {
			t.Errorf("часть длиннее предела: %d символов", len([]rune(c)))
		}
	}
	joined := strings.Join(chunks, "\n")
	if joined != text {
		t.Errorf("текст искажён:\n%q\n%q", joined, text)
	}
}

// TestSplitMessageSingleLongLine: строка длиннее предела тоже режется.
func TestSplitMessageSingleLongLine(t *testing.T) {
	chunks := splitMessage(strings.Repeat("я", 250), 100)
	if len(chunks) != 3 {
		t.Fatalf("частей %d, ожидалось 3", len(chunks))
	}
	if len([]rune(strings.Join(chunks, ""))) != 250 {
		t.Error("символы потеряны")
	}
}

// TestEscapeKeepTags: пользовательские «<» не ломают разметку, а <b> живёт.
func TestEscapeKeepTags(t *testing.T) {
	got := escapeKeepTags("<b>Двор</b>: 5 < 10 и A&B")
	if !strings.Contains(got, "<b>Двор</b>") {
		t.Errorf("тег потерян: %q", got)
	}
	if strings.Contains(got, "< 10") {
		t.Errorf("неэкранированный «<»: %q", got)
	}
	if !strings.Contains(got, "&amp;") {
		t.Errorf("амперсанд не экранирован: %q", got)
	}
}

// TestSystemContextMentionsOffline: молчащие камеры попадают в сводку.
func TestSystemContextMentionsOffline(t *testing.T) {
	store := fakeStore{
		cameras: []Camera{
			{Name: "Двор", Status: "online", Enabled: true},
			{Name: "Калитка", Status: "offline", Enabled: true},
		},
		summary: Summary{Total: 2, ByClass: []ClassCount{{Class: "person", Count: 2}}},
	}
	bot := New(Config{}, fakeSettings{}, store, nil, nil)

	text := bot.systemContext(context.Background())
	if !strings.Contains(text, "1 работают, 1 не на связи") {
		t.Errorf("нет счёта камер: %q", text)
	}
	if !strings.Contains(text, "Калитка") {
		t.Errorf("нет имени пропавшей камеры: %q", text)
	}
}

// TestHumanAgo: давность читается человеком.
func TestHumanAgo(t *testing.T) {
	cases := map[time.Duration]string{
		10 * time.Second: "только что",
		5 * time.Minute:  "5 мин назад",
		3 * time.Hour:    "3 ч назад",
		50 * time.Hour:   "2 дн назад",
	}
	for d, want := range cases {
		if got := humanAgo(d); got != want {
			t.Errorf("humanAgo(%v) = %q, ожидалось %q", d, got, want)
		}
	}
}

// TestPeriodLabel: период называется словом, а не «24 ч 0 мин».
func TestPeriodLabel(t *testing.T) {
	if got := periodLabel(24 * time.Hour); got != "сутки" {
		t.Errorf("сутки названы как %q", got)
	}
	if got := periodLabel(2 * time.Hour); got != "2 ч" {
		t.Errorf("часы названы как %q", got)
	}
}
