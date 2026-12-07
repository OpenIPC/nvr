package telegrambot

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/watcher"
)

// TestExtractWatchPlate проверяет вытаскивание номера из живой фразы.
func TestExtractWatchPlate(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{text: "сообщи, когда увидишь номер 132", want: "132"},
		{text: "предупреди, если проедет машина А132ВС77", want: "А132ВС77"},
		{text: "сообщи когда будет авто № 123", want: "123"},
		{text: "сообщи, если появится Катя", want: ""},
		{text: "номер 132 на камере курятник", want: "132"},
	}

	for _, c := range cases {
		if got := extractWatchPlate(c.text); got != c.want {
			t.Fatalf("extractWatchPlate(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

// TestWatchIntentDetection проверяет, что просьба о сводке не превращается
// в задачу наблюдения.
func TestWatchIntentDetection(t *testing.T) {
	mustCreate := []string{
		"сообщи, когда увидишь номер 132",
		"предупреди, если появится Катя",
		"уведоми, когда на камере будет человек",
		"следи, как только увидишь машину 132",
	}
	for _, text := range mustCreate {
		if !isWatchCreate(normalized(text)) {
			t.Fatalf("%q должно распознаваться как создание задачи", text)
		}
	}

	mustNot := []string{
		"сообщи сводку",
		"что было у калитки за час",
		"сколько машин сегодня",
		"пришли видео с курятника",
	}
	for _, text := range mustNot {
		if isWatchCreate(normalized(text)) {
			t.Fatalf("%q не должно распознаваться как создание задачи", text)
		}
	}
}

// TestAffirmativeAndNegative проверяет ответы на карточку подтверждения.
func TestAffirmativeAndNegative(t *testing.T) {
	for _, text := range []string{"да", "Да!", "ага", "подтверждаю", "создай", "ок"} {
		if !isAffirmativeReply(text) {
			t.Fatalf("%q должно считаться подтверждением", text)
		}
	}
	for _, text := range []string{"нет", "Нет.", "отмена", "не надо"} {
		if !isNegativeReply(text) {
			t.Fatalf("%q должно считаться отказом", text)
		}
	}
	// «не надо» начинается с «не» — отказ; «да нет» начинается с «да» —
	// считаем подтверждением и не пытаемся угадать двойное значение.
	if isAffirmativeReply("нет") {
		t.Fatal("«нет» не должно считаться подтверждением")
	}
}

// TestPickTask проверяет выбор задачи по номеру и по названию.
func TestPickTask(t *testing.T) {
	id1, id2 := uuid.New(), uuid.New()
	tasks := []watcher.Task{
		{ID: id1, Title: "Номер «132»", CreatedAt: time.Now()},
		{ID: id2, Title: "Человек: Катя", CreatedAt: time.Now()},
	}

	if got, ok := pickTask(tasks, "отмени задачу 2"); !ok || got.ID != id2 {
		t.Fatalf("по номеру выбрана не та задача: %+v", got)
	}
	if got, ok := pickTask(tasks, "отмени задачу про 132"); !ok || got.ID != id1 {
		t.Fatalf("по названию выбрана не та задача: %+v", got)
	}
	if _, ok := pickTask(tasks, "отмени задачу 9"); ok {
		t.Fatal("номер вне списка не должен ничего выбирать")
	}
}

// TestMatchPersonByName проверяет разрешение имени из ответа модели.
func TestMatchPersonByName(t *testing.T) {
	faces := []FaceRef{
		{ID: uuid.New(), Name: "Екатерина Иванова"},
		{ID: uuid.New(), Name: "Мария Петрова"},
	}

	ref, ok := matchPersonByName("Екатерина Иванова", faces)
	if !ok || ref.Name != "Екатерина Иванова" {
		t.Fatalf("точное имя не найдено: %+v", ref)
	}

	ref, ok = matchPersonByName("екатерина", faces)
	if !ok || !strings.Contains(ref.Name, "Екатерина") {
		t.Fatalf("часть имени не найдена: %+v", ref)
	}

	if _, ok := matchPersonByName("Ольга", faces); ok {
		t.Fatal("неизвестное имя не должно находиться")
	}
}

// TestExtractWatchExpiry проверяет срок действия словами.
func TestExtractWatchExpiry(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)

	cases := []struct {
		text      string
		wantLabel string
		wantHour  int
		wantDay   int
	}{
		{text: "сообщи когда увидишь номер 132 на сегодня", wantLabel: "сегодня до 23:59", wantHour: 23, wantDay: 7},
		{text: "предупреди если появится катя до вечера", wantLabel: "до вечера (23:00)", wantHour: 23, wantDay: 7},
		{text: "сообщи когда увидишь машину на неделю", wantLabel: "7 дней", wantDay: 14},
		{text: "следи за номером на час", wantLabel: "1 час"},
	}

	for _, c := range cases {
		expires, label := extractWatchExpiry(c.text, now)
		if expires == nil {
			t.Fatalf("%q: срок не разобран", c.text)
		}
		if label != c.wantLabel {
			t.Fatalf("%q: метка %q, want %q", c.text, label, c.wantLabel)
		}
		if c.wantHour != 0 && expires.Hour() != c.wantHour {
			t.Fatalf("%q: час %d, want %d", c.text, expires.Hour(), c.wantHour)
		}
		if c.wantDay != 0 && expires.Day() != c.wantDay {
			t.Fatalf("%q: день %d, want %d", c.text, expires.Day(), c.wantDay)
		}
	}

	if expires, _ := extractWatchExpiry("сообщи когда увидишь номер 132", now); expires != nil {
		t.Fatal("без срока задача должна быть бессрочной")
	}
}

// TestDraftSummary читается человеком: в карточке должны быть и критерий,
// и камера, и правило повторов.
func TestDraftSummary(t *testing.T) {
	cooldown := 10
	once := true
	input := watcher.Input{
		PlatePatterns: []watcher.PlatePattern{{Mode: watcher.PlateContains, Value: "132"}},
		CameraIDs:     []uuid.UUID{uuid.New()},
		Cooldown:      &cooldown,
		Once:          &once,
	}

	summary := draftSummary(input, "", false, "Курятник", nil)
	for _, want := range []string{"132", "Курятник", "10 мин", "один раз"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("в карточке нет %q:\n%s", want, summary)
		}
	}
}
