package telegrambot

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/nvr/backend/internal/domain"
)

// systemContext собирает сводку, по которой отвечает модель.
//
// Формат — обычный текст, а не JSON: модель читает его как описание
// обстановки, а человек видит ту же сводку, когда модель недоступна.
// Поэтому здесь нет служебных полей и всё названо по-русски.
func (b *Bot) systemContext(ctx context.Context, botCfg domain.TelegramBotSettings) string {
	now := time.Now()
	since := now.Add(-b.cfg.SummaryPeriod)

	cameras, camsErr := b.store.Cameras(ctx)
	summary, sumErr := b.store.Summary(ctx, since)
	historyLimit := botCfg.HistoryLimit
	if historyLimit <= 0 {
		historyLimit = b.cfg.HistoryLimit
	}
	events, evErr := b.store.RecentEvents(ctx, since, historyLimit)

	var sb strings.Builder
	sb.WriteString("<b>Состояние системы</b>\n")
	sb.WriteString("Сейчас: ")
	sb.WriteString(now.Format("02.01.2006 15:04"))
	sb.WriteString("\n")

	if camsErr == nil {
		online, offline := 0, 0
		var offlineNames []string
		for _, c := range cameras {
			if !c.Enabled {
				continue
			}
			if c.Status == "online" || c.Status == "recording" {
				online++
			} else {
				offline++
				offlineNames = append(offlineNames, c.Name)
			}
		}
		fmt.Fprintf(&sb, "Камеры: %d работают, %d не на связи", online, offline)
		if len(offlineNames) > 0 {
			sb.WriteString(" (")
			sb.WriteString(html.EscapeString(strings.Join(offlineNames, ", ")))
			sb.WriteString(")")
		}
		sb.WriteString("\n")
	}

	if sumErr == nil {
		fmt.Fprintf(&sb, "Событий за %s: %d", periodLabel(b.cfg.SummaryPeriod), summary.Total)
		if summary.Total > 0 {
			parts := make([]string, 0, len(summary.ByClass))
			for _, c := range summary.ByClass {
				parts = append(parts, fmt.Sprintf("%s — %d", classLabel(c.Class), c.Count))
			}
			sb.WriteString(" (")
			sb.WriteString(html.EscapeString(strings.Join(parts, ", ")))
			sb.WriteString(")")
		}
		sb.WriteString("\n")

		// Транспорт отдельной строкой: на вопрос «сколько машин» человек
		// ждёт одно число, а в счётчиках оно разложено по классам. Заодно
		// говорим прямо, что это события, а не уникальные машины: одна
		// машина за поездку даёт несколько событий, и без оговорки число
		// выглядит завышенным.
		if transport := transportLine(summary.ByClass); transport != "" {
			sb.WriteString(transport)
			sb.WriteString("\n")
		}

		if len(summary.LastSeen) > 0 {
			sb.WriteString("Последнее событие по камерам:\n")
			names := make([]string, 0, len(summary.LastSeen))
			for name := range summary.LastSeen {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				when := summary.LastSeen[name]
				fmt.Fprintf(&sb, "• %s — %s\n",
					html.EscapeString(name), humanAgo(now.Sub(when)))
			}
		}
	}

	if evErr == nil && len(events) > 0 {
		sb.WriteString("Последние события:\n")
		for _, e := range events {
			sb.WriteString("• ")
			sb.WriteString(e.Time.Format("15:04"))
			sb.WriteString(" ")
			sb.WriteString(html.EscapeString(e.Camera))
			sb.WriteString(": ")
			sb.WriteString(classLabel(e.Class))
			if e.Matched != "" {
				sb.WriteString(", ")
				sb.WriteString(html.EscapeString(e.Matched))
			}
			if e.Caption != "" {
				sb.WriteString(" — ")
				sb.WriteString(html.EscapeString(e.Caption))
			}
			if len(e.Triggers) > 0 {
				sb.WriteString(" [")
				sb.WriteString(html.EscapeString(strings.Join(e.Triggers, ", ")))
				sb.WriteString("]")
			}
			sb.WriteString("\n")
		}
	}

	text := strings.TrimRight(sb.String(), "\n")
	if camsErr != nil && sumErr != nil {
		return "Данные из базы прочитать не удалось: " + html.EscapeString(camsErr.Error())
	}
	return text
}

// transportLine собирает строку про транспорт из счётчиков по классам.
//
// Пустая строка означает, что транспорта за период не было: тогда лишняя
// строка «0 машин» только мешает читать сводку.
func transportLine(byClass []ClassCount) string {
	names := map[string]string{
		"car":        "машины",
		"truck":      "грузовики",
		"bus":        "автобусы",
		"motorcycle": "мотоциклы",
	}
	// Порядок важен для читаемости: легковые первыми, остальное по
	// убыванию — так строка выглядит одинаково от ответа к ответу.
	order := []string{"car", "truck", "bus", "motorcycle"}

	total := 0
	var parts []string
	for _, class := range order {
		for _, c := range byClass {
			if c.Class != class || c.Count == 0 {
				continue
			}
			total += c.Count
			parts = append(parts, fmt.Sprintf("%s %d", names[class], c.Count))
		}
	}
	if total == 0 {
		return ""
	}
	return fmt.Sprintf(
		"Транспорт: %d событий (%s); "+
			"это события, а не уникальные машины — одна машина за поездку даёт несколько",
		total, strings.Join(parts, ", "))
}

// periodLabel называет период словами: «за 24 ч 0 мин» человек не читает.
func periodLabel(d time.Duration) string {
	switch {
	case d >= 23*time.Hour && d <= 25*time.Hour:
		return "сутки"
	case d >= 6*24*time.Hour && d <= 8*24*time.Hour:
		return "неделю"
	case d >= time.Hour:
		return fmt.Sprintf("%d ч", int(d.Hours()))
	}
	return fmt.Sprintf("%d мин", int(d.Minutes()))
}

// humanAgo называет давность: «2 мин назад» понятнее отметки времени,
// когда речь о том, что происходит сейчас.
func humanAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "только что"
	case d < time.Hour:
		return fmt.Sprintf("%d мин назад", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d ч назад", int(d.Hours()))
	}
	return fmt.Sprintf("%d дн назад", int(d.Hours()/24))
}
