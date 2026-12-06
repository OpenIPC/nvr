package telegrambot

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/nvr/backend/internal/notify"
)

// maxVideoBytes — предел размера клипа для отправки в Telegram.
//
// Bot API принимает до 50 МБ; 45 даём запасом. Клипы по событию обычно
// 5–20 МБ, но старый клип с длинным постбуфером видели и на 113 МБ —
// отправка такого всё равно оборвалась бы, и лучше честно сказать, что
// запись велика, и прислать снимок.
const maxVideoBytes = 45 << 20

// clipRef — последняя запись камеры.
type clipRef struct {
	Path     string
	Start    time.Time
	Duration float64
	Size     int64
	Trigger  string
}

// snapshotRef — последний снимок события камеры.
type snapshotRef struct {
	Path    string
	Time    time.Time
	Class   string
	Caption string
}

// LatestClip возвращает последнюю запись камеры после указанного времени.
func (s *PGStore) LatestClip(ctx context.Context, cameraID uuid.UUID, since time.Time) (*clipRef, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("база недоступна")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var c clipRef
	// Длительность считается из границ записи: отдельной колонки нет, а
	// end_time - start_time — это и есть длина клипа.
	err := s.db.QueryRow(ctx,
		`SELECT file_path,
		        start_time,
		        EXTRACT(EPOCH FROM (end_time - start_time)),
		        COALESCE(file_size, 0),
		        COALESCE(trigger_detail, '')
		   FROM recordings
		  WHERE camera_id = $1 AND start_time >= $2 AND COALESCE(file_path, '') <> ''
		  ORDER BY start_time DESC
		  LIMIT 1`, cameraID, since).
		Scan(&c.Path, &c.Start, &c.Duration, &c.Size, &c.Trigger)
	if err != nil {
		// pgx.ErrNoRows — записей нет, это не ошибка.
		if strings.Contains(err.Error(), "no rows") {
			return nil, nil
		}
		return nil, err
	}
	return &c, nil
}

// LatestSnapshot возвращает последний снимок события камеры.
func (s *PGStore) LatestSnapshot(ctx context.Context, cameraID uuid.UUID, since time.Time) (*snapshotRef, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("база недоступна")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var snap snapshotRef
	// Подпись события лежит в отдельной таблице event_captions: у события
	// её может не быть (модель ещё не описала кадр или подписи выключены).
	err := s.db.QueryRow(ctx,
		`SELECT e.snapshot_path,
		        e.timestamp,
		        e.object_class,
		        COALESCE(c.text, '')
		   FROM detection_events e
		   LEFT JOIN event_captions c ON c.event_id = e.id
		  WHERE e.camera_id = $1 AND e.timestamp >= $2
		    AND COALESCE(e.snapshot_path, '') <> ''
		  ORDER BY e.timestamp DESC
		  LIMIT 1`, cameraID, since).
		Scan(&snap.Path, &snap.Time, &snap.Class, &snap.Caption)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return nil, nil
		}
		return nil, err
	}
	return &snap, nil
}

// mediaIntent — что человек просит прислать.
type mediaIntent struct {
	// Video — просит видео, иначе снимок.
	Video bool
	// Seconds — сколько секунд записи интересует.
	Seconds int
	// Camera — камера из запроса. nil означает «не указана».
	Camera *Camera
}

var (
	ipPattern   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	secPattern  = regexp.MustCompile(`(\d{1,3})\s*(?:сек|с\b|секунд)`)
	dashSeconds = regexp.MustCompile(`(\d{1,3})-?секунд`)
)

// parseMediaIntent разбирает просьбу прислать запись или снимок.
//
// Разбор намеренно простой и предсказуемый: «пришли/покажи/отправь» плюс
// слово про медиа. Модель здесь не нужна — ошибка в разборе запроса на
// видео заметна сразу (бот пришлёт не то), а лишний вызов модели добавил
// бы секунды к ответу.
func parseMediaIntent(question string, cameras []Camera) (mediaIntent, bool) {
	q := normalized(question)

	// «Видео или фото» — считаем, что просят видео: в нём видно больше.
	video := hasAny(q, "видео", "клип", "запис", "ролик", "видеозапис")
	photo := hasAny(q, "фото", "снимок", "кадр", "фотк", "картинк")
	if !video && !photo {
		return mediaIntent{}, false
	}

	// Длительность: «10 секунд», «10-секундное».
	intent := mediaIntent{Video: video, Seconds: 10}
	for _, re := range []*regexp.Regexp{dashSeconds, secPattern} {
		if m := re.FindStringSubmatch(q); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= 3 && n <= 60 {
				intent.Seconds = n
			}
			break
		}
	}

	// Камера: сначала по IP — его человек помнит точнее названия.
	if ip := ipPattern.FindString(question); ip != "" {
		for i := range cameras {
			if cameras[i].IP == ip {
				intent.Camera = &cameras[i]
				return intent, true
			}
		}
		// Адрес назван, но такой камеры нет: возвращаем запрос без
		// камеры, чтобы ответ подсказал, какие есть.
		return intent, true
	}

	// Затем по имени: берём самое длинное совпадение, иначе «двор» нашёлся
	// бы в «дворовая кухня» и в «двор».
	var best *Camera
	for i := range cameras {
		name := normalized(cameras[i].Name)
		if len([]rune(name)) < 3 {
			continue
		}
		if strings.Contains(q, name) {
			if best == nil || len([]rune(name)) > len([]rune(normalized(best.Name))) {
				best = &cameras[i]
			}
		}
	}
	if best == nil {
		// Имени нет — пробуем по значимому слову из названия камеры.
		//
		// Сравниваем по основе, а не по целому слову: человек говорит
		// «с курятника», а камера называется «Курятник-1». Отрезаем у
		// слова окончание — этого достаточно для русских падежей и не
		// требует морфологии.
		for i := range cameras {
			for _, word := range strings.Fields(normalized(cameras[i].Name)) {
				root := stem(word)
				if root != "" && strings.Contains(q, root) {
					best = &cameras[i]
					break
				}
			}
			if best != nil {
				break
			}
		}
	}
	intent.Camera = best
	return intent, true
}

// stem отрезает у слова окончание: «курятника» и «курятник» должны
// совпасть. Короткие слова возвращаем как есть — иначе от «двор» осталось
// бы «дв» и нашлось бы в любом тексте.
func stem(word string) string {
	runes := []rune(word)
	switch {
	case len(runes) >= 6:
		return string(runes[:len(runes)-2])
	case len(runes) >= 4:
		return word
	}
	return ""
}

// mediaReply отвечает на просьбу прислать запись или снимок.
//
// handled=false означает, что это не просьба про медиа — пусть отвечает
// обычный путь. Ошибки внутри уже отправлены человеку: возвращать их
// наружу незачем, иначе он получит две подписи к одному вопросу.
func (b *Bot) mediaReply(ctx context.Context, tg *notify.Telegram, token string, chatID int64, question string) bool {
	if b.files == nil {
		return false
	}

	cameras, err := b.store.Cameras(ctx)
	if err != nil {
		return false
	}

	intent, ok := parseMediaIntent(question, cameras)
	if !ok {
		return false
	}

	id := formatChatID(chatID)
	if intent.Camera == nil {
		b.send(ctx, tg, token, chatID, b.cameraListHint(cameras))
		return true
	}

	cam := intent.Camera
	since := time.Now().Add(-b.cfg.SummaryPeriod)

	_ = tg.SendChatAction(ctx, token, id, "upload_video")

	// Снимок нужен в любом случае: он и запасной вариант, и источник
	// описания для видео.
	snap, snapErr := b.store.LatestSnapshot(ctx, cam.ID, since)
	if snapErr != nil {
		log.Warn().Err(snapErr).Msg("Telegram-бот: не удалось прочитать снимок")
	}

	clip, clipErr := b.store.LatestClip(ctx, cam.ID, since)
	if clipErr != nil {
		log.Warn().Err(clipErr).Msg("Telegram-бот: не удалось прочитать запись")
	}

	if intent.Video && clip != nil {
		data, size, readErr := b.files.ReadStoredFile(ctx, clip.Path)
		if readErr == nil && len(data) > 0 {
			if size <= maxVideoBytes {
				caption := b.mediaCaption(ctx, cam, clip.Start, clip.Duration, clip.Trigger, snap)
				if err := tg.SendVideo(ctx, token, id, data, caption); err == nil {
					log.Info().Str("camera", cam.Name).
						Float64("seconds", clip.Duration).
						Int64("bytes", size).
						Msg("Telegram-бот: отправлено видео с камеры")
					return true
				} else {
					log.Warn().Err(err).Msg("Telegram-бот: видео не отправилось")
				}
			} else {
				b.send(ctx, tg, token, chatID, fmt.Sprintf(
					"Запись с камеры «%s» весит %d МБ — Telegram столько не примет. Присылаю снимок.",
					cam.Name, size>>20))
			}
		}
	}

	// Снимок: и когда видео не просили, и когда записи нет.
	if snap != nil {
		data, _, readErr := b.files.ReadStoredFile(ctx, snap.Path)
		if readErr == nil && len(data) > 0 {
			note := ""
			if intent.Video {
				// Просили видео, но записи нет. Без пояснения человек
				// решит, что бот не понял, и будет просить снова.
				note = "Записи за " + periodLabel(b.cfg.SummaryPeriod) +
					" нет — это снимок последнего события."
			}
			caption := b.snapshotCaption(ctx, cam, snap, note)
			if err := tg.SendPhoto(ctx, token, id, data, caption); err == nil {
				log.Info().Str("camera", cam.Name).Msg("Telegram-бот: отправлен снимок")
				return true
			} else {
				log.Warn().Err(err).Msg("Telegram-бот: снимок не отправился")
			}
		}
	}

	b.send(ctx, tg, token, chatID, fmt.Sprintf(
		"За %s с камеры «%s» записей и снимков нет.",
		periodLabel(b.cfg.SummaryPeriod), cam.Name))
	return true
}

// mediaCaption собирает подпись к видео.
func (b *Bot) mediaCaption(ctx context.Context, cam *Camera, start time.Time, seconds float64, trigger string, snap *snapshotRef) string {
	parts := []string{fmt.Sprintf("<b>%s</b> · %s · %d с",
		escapeKeepTags(cam.Name),
		start.Format("02.01 15:04"),
		int(seconds+0.5),
	)}
	if desc := b.description(ctx, snap, trigger); desc != "" {
		parts = append(parts, escapeKeepTags(desc))
	}
	return trimCaption(strings.Join(parts, "\n"))
}

// snapshotCaption собирает подпись к снимку.
func (b *Bot) snapshotCaption(ctx context.Context, cam *Camera, snap *snapshotRef, note string) string {
	parts := []string{fmt.Sprintf("<b>%s</b> · %s · %s",
		escapeKeepTags(cam.Name),
		snap.Time.Format("02.01 15:04"),
		classLabel(snap.Class),
	)}
	if note != "" {
		parts = append(parts, escapeKeepTags(note))
	}
	if desc := b.description(ctx, snap, ""); desc != "" {
		parts = append(parts, escapeKeepTags(desc))
	}
	return trimCaption(strings.Join(parts, "\n"))
}

// description берёт описание из события, а если его нет — просит модель.
//
// Подпись события уже содержит то, что увидела зрячая модель в момент
// тревоги, и это точнее любого пересказа задним числом. Модель нужна
// только там, где подписи нет (она выключена или событие старое).
func (b *Bot) description(ctx context.Context, snap *snapshotRef, trigger string) string {
	if snap != nil && strings.TrimSpace(snap.Caption) != "" {
		return strings.TrimSpace(snap.Caption)
	}
	if snap != nil && b.captioner != nil {
		if data, _, err := b.files.ReadStoredFile(ctx, snap.Path); err == nil && len(data) > 0 {
			caption, err := b.captioner.CaptionImage(ctx, data, b.captionModel)
			if err == nil && strings.TrimSpace(caption) != "" {
				return strings.TrimSpace(caption)
			}
			if err != nil {
				log.Debug().Err(err).Msg("Telegram-бот: описание кадра не удалось")
			}
		}
	}
	if trigger != "" {
		return "Событие: " + trigger
	}
	return ""
}

// cameraListHint перечисляет камеры, если человек не назвал ни одну.
func (b *Bot) cameraListHint(cameras []Camera) string {
	var names []string
	for _, c := range cameras {
		if c.Enabled {
			names = append(names, escapeKeepTags(c.Name))
		}
		if len(names) >= 15 {
			break
		}
	}
	if len(names) == 0 {
		return "Камеры ещё не заведены."
	}
	return "Не понял, с какой камеры. Есть такие:\n• " + strings.Join(names, "\n• ")
}

// trimCaption обрезает подпись до предела Telegram (1024 символа).
func trimCaption(text string) string {
	const limit = 1000
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
