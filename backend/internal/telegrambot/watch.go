package telegrambot

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/watcher"
)

// pendingWatch — задача, ждущая подтверждения в чате.
type pendingWatch struct {
	input   watcher.Input
	summary string
	expires time.Time
}

// watchDraft — разобранная задача до записи.
type watchDraft struct {
	input   watcher.Input
	summary string
}

// watchPendingTTL — сколько ждём ответ «да/нет».
//
// Десяти минут хватает, чтобы человек прочитал карточку. Дольше держать
// предложение нельзя: за это время обстановка меняется, и подтверждение
// «да» могло бы создать задачу, которую человек уже не имел в виду.
const watchPendingTTL = 10 * time.Minute

// Номера: «номер 132», «машина А132ВС77», «авто № 123».
var watchPlateValueRe = regexp.MustCompile(`(?i)(?:номер|машин[аыуе]?|авто(?:мобил[ья])?)\s*(?:№\s*)?([a-zа-яё0-9][a-zа-яё0-9\s-]{0,14})`)

// numberRe — порядковый номер задачи в командах «отмени задачу 2».
var numberRe = regexp.MustCompile(`\d+`)

// handleWatchPending отвечает на «да/нет» после карточки задачи.
//
// Возвращает true, если сообщение было ответом на подтверждение. Любое
// другое сообщение снимает старое предложение и обрабатывается обычным
// путём: молча оставлять его нельзя — «да», сказанное через полчаса уже
// про другую задачу, создало бы не то.
func (b *Bot) handleWatchPending(ctx context.Context, chatID int64, text string) (string, bool) {
	p, ok := b.peekPending(chatID)
	if !ok {
		return "", false
	}
	if time.Now().After(p.expires) {
		b.clearPending(chatID)
		return "", false
	}

	if isNegativeReply(text) {
		b.clearPending(chatID)
		return "Хорошо, не создаю задачу.", true
	}
	if !isAffirmativeReply(text) {
		b.clearPending(chatID)
		return "", false
	}

	b.clearPending(chatID)
	if b.watch == nil {
		return "Наблюдение сейчас недоступно.", true
	}
	if _, err := b.watch.Create(ctx, p.input, uuid.Nil); err != nil {
		return "Не удалось создать задачу: " + err.Error(), true
	}
	return "Готово, задача создана. Посмотреть свои задачи: «мои задачи».", true
}

// watchReply обрабатывает команды и просьбы о задачах наблюдения в Telegram.
//
// Возвращает true, если сообщение относилось к задачам и ответ готов.
func (b *Bot) watchReply(ctx context.Context, chatID int64, text string) (string, bool) {
	if b.watch == nil {
		return "", false
	}
	target := strconv.FormatInt(chatID, 10)
	n := normalized(text)

	switch {
	case isWatchList(n):
		return b.listTasksText(ctx, "telegram", target), true
	case isWatchCancel(n):
		return b.changeTasksText(ctx, "telegram", target, text, taskActionDelete), true
	case isWatchPause(n):
		return b.changeTasksText(ctx, "telegram", target, text, taskActionPause), true
	case isWatchResume(n):
		return b.changeTasksText(ctx, "telegram", target, text, taskActionResume), true
	case isWatchCreate(n):
		draft, problem := b.planWatch(ctx, text, "telegram", target)
		if draft == nil {
			if problem != "" {
				return problem, true
			}
			return "", false
		}
		b.setPending(chatID, draft)
		return "Понял задачу так:\n" + draft.summary +
			"\n\nСоздать? Ответьте «да» или «нет».", true
	}
	return "", false
}

// watchProposal обрабатывает задачи наблюдения для мобильного приложения.
//
// Подтверждение здесь делает клиент: сервер возвращает разобранную задачу
// (proposal), приложение показывает карточку и отправляет её на
// POST /watch-tasks. В чат ничего не пишем — у приложения свой экран.
func (b *Bot) watchProposal(ctx context.Context, channel, target, text string) (*ClientProposal, string, bool) {
	if b.watch == nil || target == "" {
		return nil, "", false
	}
	n := normalized(text)

	switch {
	case isWatchList(n):
		return nil, b.listTasksText(ctx, channel, target), true
	case isWatchCancel(n):
		return nil, b.changeTasksText(ctx, channel, target, text, taskActionDelete), true
	case isWatchPause(n):
		return nil, b.changeTasksText(ctx, channel, target, text, taskActionPause), true
	case isWatchResume(n):
		return nil, b.changeTasksText(ctx, channel, target, text, taskActionResume), true
	case isWatchCreate(n):
		draft, problem := b.planWatch(ctx, text, channel, target)
		if draft == nil {
			if problem != "" {
				return nil, problem, true
			}
			return nil, "", false
		}
		return proposalFromInput(draft.input, draft.summary),
			"Проверьте задачу:\n" + draft.summary + "\n\nПодтвердите создание.",
			true
	}
	return nil, "", false
}

// planWatch разбирает фразу в готовую задачу.
//
// Сначала — разбор по словам: номер, имя из справочника, камера. Он работает
// без модели и покрывает частые фразы. Если словами ничего не вышло,
// спрашиваем модель; её ответ всё равно проверяем по справочникам, чтобы
// она не выдумала камеру или человека, которых нет.
func (b *Bot) planWatch(ctx context.Context, text, channel, target string) (*watchDraft, string) {
	if b.watch == nil {
		return nil, ""
	}

	cameras, _ := b.store.Cameras(ctx)

	var faces []FaceRef
	facesLoaded := false
	if b.faces != nil {
		if list, err := b.faces.KnownFaces(ctx); err == nil {
			faces = list
			facesLoaded = true
		}
	}

	in := watcher.Intent{
		Plate:     extractWatchPlate(text),
		PlateMode: watcher.PlateContains,
		Once:      wantsOnce(text),
	}

	personRef, personFound := matchPersonInText(text, faces)
	camRefs, camName := matchCamerasInText(text, cameras)

	unknownFace := wantsUnknownFace(text)

	// Модель спрашиваем, только если словами не вышло ничего определённого:
	// лишний вызов на простую фразу «номер 132» — это секунды ожидания.
	if in.Plate == "" && personRef == nil && len(camRefs) == 0 && !unknownFace && b.planner != nil {
		if planned, err := b.planner.ParseWatch(ctx, text); err == nil && planned != nil {
			if in.Plate == "" {
				in.Plate = strings.TrimSpace(planned.Plate)
				if planned.PlateMode != "" {
					in.PlateMode = planned.PlateMode
				}
			}
			if personRef == nil && planned.Person != "" {
				personRef, personFound = matchPersonByName(planned.Person, faces)
				if personRef == nil {
					in.Person = strings.TrimSpace(planned.Person)
				}
			}
			if len(camRefs) == 0 && planned.Camera != "" {
				camRefs, camName = matchCamerasByName(planned.Camera, cameras)
				if len(camRefs) == 0 {
					camName = planned.Camera
				}
			}
			in.ObjectClasses = cleanValues(planned.ObjectClasses)
			in.Colors = cleanValues(planned.Colors)
			in.Once = in.Once || planned.Once
			if planned.Person != "" {
				in.Person = strings.TrimSpace(planned.Person)
			}
		}
	}

	input := watcher.Input{
		SourceText:  strings.TrimSpace(text),
		Channel:     channel,
		Target:      target,
		PersonNames: []string{}, FaceIDs: []uuid.UUID{},
		DetectionKinds: []string{}, ObjectClasses: []string{},
		Colors: []string{}, CameraIDs: []uuid.UUID{}, MatchTypes: []string{},
		PlatePatterns: []watcher.PlatePattern{},
	}
	input.Once = boolPtr(in.Once)
	cooldown := 10
	input.Cooldown = &cooldown

	// Номер.
	if in.Plate != "" {
		mode := in.PlateMode
		switch mode {
		case watcher.PlateExact, watcher.PlateRegion:
		default:
			mode = watcher.PlateContains
		}
		input.PlatePatterns = append(input.PlatePatterns, watcher.PlatePattern{Mode: mode, Value: in.Plate})
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerPlate)
	}

	// Человек: сначала по справочнику, иначе — имя из модели.
	personName := ""
	if personRef != nil {
		personName = personRef.Name
		input.PersonNames = append(input.PersonNames, personRef.Name)
		input.FaceIDs = append(input.FaceIDs, personRef.ID)
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerFace)
	} else if in.Person != "" {
		if facesLoaded && !personFound {
			// Модель назвала человека, которого в справочнике нет. Задача по
			// имени никогда не сработает — честнее сказать это сразу.
			return nil, fmt.Sprintf("Не нашёл в справочнике лиц человека «%s». Добавьте его в базу лиц или назовите иначе.", in.Person)
		}
		personName = in.Person
		input.PersonNames = append(input.PersonNames, in.Person)
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerFace)
	}

	// Незнакомое лицо.
	if unknownFace {
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerFace)
		input.MatchTypes = append(input.MatchTypes, "unknown")
		if personName == "" {
			personName = "незнакомый человек"
		}
	}

	// Объекты и цвета.
	if len(in.ObjectClasses) > 0 {
		input.ObjectClasses = append(input.ObjectClasses, in.ObjectClasses...)
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerObject)
	}
	if len(in.Colors) > 0 {
		input.Colors = append(input.Colors, in.Colors...)
		input.DetectionKinds = append(input.DetectionKinds, watcher.TriggerObject)
	}

	// Камера названа, но не найдена — отказываем до любых подписок:
	// молча подписаться на все камеры было бы хуже, чем переспросить.
	if camName != "" && len(camRefs) == 0 {
		return nil, fmt.Sprintf("Не нашёл камеру «%s». Список камер: «какие камеры» или страница «Камеры».", camName)
	}
	if len(camRefs) > 0 {
		input.CameraIDs = append(input.CameraIDs, camRefs...)
	}

	// Если не набралось ни одного критерия, задача срабатывала бы на всё.
	if in.Plate == "" && personRef == nil && !unknownFace && len(in.ObjectClasses) == 0 &&
		len(in.Colors) == 0 && len(in.Person) == 0 && len(input.CameraIDs) == 0 {
		return nil, "Не понял, о ком или о чём сообщить. Скажите, например: «сообщи, когда увидишь номер 132» или «предупреди, если появится Катя»."
	}

	input.Title = draftTitle(in, personName, camName, len(input.CameraIDs) > 0)
	// Убираем возможные дубли: модель и слова могут назвать одно и то же.
	input.DetectionKinds = uniqueStrings(input.DetectionKinds)

	summary := draftSummary(input, personName, unknownFace, camName, cameras)

	// Срок действия: «на сегодня», «до вечера», «на неделю». Задача без
	// срока живёт, пока её не выключат, — это разумное умолчание.
	if expires, label := extractWatchExpiry(text, time.Now()); expires != nil {
		input.ExpiresAt = expires
		summary += "\n• Действует: " + label
	}

	return &watchDraft{input: input, summary: summary}, ""
}

// --- разбор текста ---

func extractWatchPlate(text string) string {
	m := watchPlateValueRe.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}

	fields := strings.Fields(m[1])
	parts := make([]string, 0, 3)
	for i, f := range fields {
		f = strings.Trim(f, " .,;:!?()\"'")
		if f == "" {
			continue
		}
		if strings.ContainsAny(f, "0123456789") {
			parts = append(parts, f)
			continue
		}
		// Предлог или союз — номер кончился: «номер 132 на камере».
		if isPlateStopWord(f) {
			break
		}
		// Короткие буквы — часть номера («А 132 ВС 77»), но только
		// вплотную к цифрам. Иначе в номер попадёт слово из фразы.
		short := len([]rune(f)) <= 2
		nextHasDigit := i+1 < len(fields) && strings.ContainsAny(fields[i+1], "0123456789")
		if short && (len(parts) > 0 || nextHasDigit) {
			parts = append(parts, f)
			continue
		}
		break
	}
	return strings.Join(parts, " ")
}

// isPlateStopWord — слова, после которых номер точно закончился.
func isPlateStopWord(word string) bool {
	switch strings.ToLower(word) {
	case "на", "у", "с", "в", "во", "от", "до", "за", "по", "из", "к", "ко", "и", "а", "или", "возле", "около":
		return true
	}
	return false
}

func wantsOnce(text string) bool {
	n := normalized(text)
	return hasAny(n, "один раз", "первый раз", "однократн", "только раз")
}

// extractWatchExpiry вытаскивает срок действия задачи.
//
// Время считаем в поясе сервера: человек говорит «до вечера» про свои
// местные часы, а не про UTC. Если срок не назван — задача бессрочная.
func extractWatchExpiry(text string, now time.Time) (*time.Time, string) {
	n := normalized(text)
	loc := now.Location()
	at := func(day time.Time, hour, minute int) time.Time {
		y, m, d := day.Date()
		return time.Date(y, m, d, hour, minute, 0, 0, loc)
	}

	switch {
	case hasAny(n, "на сегодня", "до конца дня"):
		e := at(now, 23, 59)
		return &e, "сегодня до 23:59"
	case hasAny(n, "до вечера"):
		e := at(now, 23, 0)
		if !e.After(now) {
			e = e.Add(24 * time.Hour)
		}
		return &e, "до вечера (23:00)"
	case hasAny(n, "до утра"):
		e := at(now.AddDate(0, 0, 1), 6, 0)
		return &e, "до утра (06:00)"
	case hasAny(n, "на неделю", "на 7 дней", "на семь дней"):
		e := now.Add(7 * 24 * time.Hour)
		return &e, "7 дней"
	case hasAny(n, "на сутки", "на день", "на 24 часа"):
		e := now.Add(24 * time.Hour)
		return &e, "сутки"
	case hasAny(n, "на час"):
		e := now.Add(time.Hour)
		return &e, "1 час"
	}
	return nil, ""
}

func wantsUnknownFace(text string) bool {
	n := normalized(text)
	if !hasAny(n, "лиц", "человек", "люд") {
		return false
	}
	return hasAny(n, "незнаком", "чуж", "неизвестн")
}

func isWatchCreate(n string) bool {
	intent := hasAny(n, "сообщи", "сообщай", "уведоми", "уведомляй", "предупреди", "предупреждай",
		"напомни", "следи", "отслеживай", "поставь задачу", "создай задачу")
	if !intent {
		return false
	}
	return hasAny(n, "когда", "если", "как только", "как увид", "при появлении", "задачу", "наблюден")
}

func isWatchList(n string) bool {
	return hasAny(n, "мои задачи", "задачи наблюдения", "список задач", "какие задачи", "tasks")
}

func isWatchCancel(n string) bool {
	return hasAny(n, "отмени", "удали", "убери", "отменить") && hasAny(n, "задач", "наблюден")
}

func isWatchPause(n string) bool {
	return hasAny(n, "выключи", "останови", "пауза", "приостанови") && hasAny(n, "задач", "наблюден")
}

func isWatchResume(n string) bool {
	return hasAny(n, "включи", "возобнови", "продолжи") && hasAny(n, "задач", "наблюден")
}

func isAffirmativeReply(text string) bool {
	n := strings.TrimSpace(normalized(text))
	if n == "" {
		return false
	}
	first := strings.Fields(n)[0]
	switch first {
	case "да", "ага", "ок", "ok", "yes", "подтверждаю", "верно", "создай", "давай", "конечно":
		return true
	}
	return false
}

func isNegativeReply(text string) bool {
	n := strings.TrimSpace(normalized(text))
	if n == "" {
		return false
	}
	first := strings.Fields(n)[0]
	switch first {
	case "нет", "не", "отмена", "отмени", "no", "cancel", "неа":
		return true
	}
	return false
}

// --- справочники ---

// matchPersonInText ищет в фразе имя из справочника лиц.
func matchPersonInText(text string, faces []FaceRef) (*FaceRef, bool) {
	if len(faces) == 0 {
		return nil, false
	}
	n := normalized(text)
	var best *FaceRef
	for i := range faces {
		name := normalized(faces[i].Name)
		if len(name) < 2 || !strings.Contains(n, name) {
			continue
		}
		if best == nil || len(name) > len(normalized(best.Name)) {
			best = &faces[i]
		}
	}
	return best, best != nil
}

// matchPersonByName находит человека по имени, которое назвала модель.
func matchPersonByName(name string, faces []FaceRef) (*FaceRef, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, false
	}
	for i := range faces {
		if strings.EqualFold(strings.TrimSpace(faces[i].Name), name) {
			return &faces[i], true
		}
	}
	// Модель могла вернуть часть имени — «Катя» вместо «Екатерина Иванова».
	want := normalized(name)
	for i := range faces {
		if strings.Contains(normalized(faces[i].Name), want) {
			return &faces[i], true
		}
	}
	return nil, false
}

// matchCamerasInText ищет в фразе название камеры.
func matchCamerasInText(text string, cameras []Camera) ([]uuid.UUID, string) {
	n := normalized(text)
	var ids []uuid.UUID
	name := ""
	for _, c := range cameras {
		cn := normalized(c.Name)
		if len(cn) < 3 {
			continue
		}
		if strings.Contains(n, cn) || (c.IP != "" && strings.Contains(text, c.IP)) {
			ids = append(ids, c.ID)
			if name == "" || len(cn) > len(normalized(name)) {
				name = c.Name
			}
		}
	}
	return ids, name
}

// matchCamerasByName находит камеры по названию от модели.
func matchCamerasByName(want string, cameras []Camera) ([]uuid.UUID, string) {
	want = strings.TrimSpace(want)
	if want == "" {
		return nil, ""
	}
	wn := normalized(want)
	var ids []uuid.UUID
	name := ""
	for _, c := range cameras {
		cn := normalized(c.Name)
		if strings.Contains(cn, wn) || strings.Contains(wn, cn) {
			ids = append(ids, c.ID)
			if name == "" {
				name = c.Name
			}
		}
	}
	return ids, name
}

// cameraNamedInText проверяет, упомянута ли камера словами «камера/камере».
func cameraNamedInText(text string, cameras []Camera) bool {
	n := normalized(text)
	if !hasAny(n, "камер") {
		return false
	}
	// Название известно только через перебор: если ни одно не совпало,
	// считаем, что человек назвал камеру, которой в системе нет.
	for _, c := range cameras {
		cn := normalized(c.Name)
		if len(cn) >= 3 && strings.Contains(n, cn) {
			return false
		}
	}
	return true
}

// --- текст ответов ---

func draftTitle(in watcher.Intent, personName, camName string, hasCameras bool) string {
	var title string
	switch {
	case in.Plate != "":
		title = fmt.Sprintf("Номер «%s»", in.Plate)
	case personName != "":
		title = "Человек: " + personName
	case len(in.ObjectClasses) > 0:
		title = "Объект: " + strings.Join(in.ObjectClasses, ", ")
	case len(in.Colors) > 0:
		title = "Объект: " + strings.Join(in.Colors, ", ")
	default:
		title = "Задача наблюдения"
	}
	if camName != "" && hasCameras {
		title += " · " + camName
	}
	return title
}

func draftSummary(input watcher.Input, personName string, unknownFace bool, camName string, cameras []Camera) string {
	lines := make([]string, 0, 6)

	for _, p := range input.PlatePatterns {
		mode := "содержит"
		switch p.Mode {
		case watcher.PlateExact:
			mode = "точно"
		case watcher.PlateRegion:
			mode = "заканчивается на"
		}
		lines = append(lines, fmt.Sprintf("• Номер: %s «%s»", mode, p.Value))
	}

	if unknownFace {
		lines = append(lines, "• Незнакомое лицо")
	} else if personName != "" {
		lines = append(lines, "• Человек: "+personName)
	}

	if len(input.ObjectClasses) > 0 {
		lines = append(lines, "• Объект: "+strings.Join(input.ObjectClasses, ", "))
	}
	if len(input.Colors) > 0 {
		lines = append(lines, "• Цвет: "+strings.Join(input.Colors, ", "))
	}

	if camName != "" {
		lines = append(lines, "• Камера: "+camName)
	} else {
		lines = append(lines, "• Камеры: все")
	}

	if input.Cooldown != nil && *input.Cooldown > 0 {
		lines = append(lines, fmt.Sprintf("• Не чаще раза в %d мин", *input.Cooldown))
	}
	if input.Once != nil && *input.Once {
		lines = append(lines, "• Сработает один раз")
	}

	return strings.Join(lines, "\n")
}

// --- список и изменение задач ---

type taskAction int

const (
	taskActionDelete taskAction = iota
	taskActionPause
	taskActionResume
)

func (b *Bot) listTasksText(ctx context.Context, channel, target string) string {
	tasks, err := b.watch.ListForTarget(ctx, channel, target)
	if err != nil {
		return "Не удалось прочитать задачи: база недоступна."
	}
	if len(tasks) == 0 {
		return "У вас пока нет задач наблюдения.\nСкажите, например: «сообщи, когда увидишь номер 132»."
	}

	var sb strings.Builder
	sb.WriteString("Ваши задачи наблюдения:\n")
	for i, t := range tasks {
		state := "включена"
		if !t.Active {
			state = "выключена"
		}
		fmt.Fprintf(&sb, "%d. %s — %s", i+1, t.Title, state)
		if t.TriggeredCount > 0 {
			fmt.Fprintf(&sb, ", срабатываний: %d", t.TriggeredCount)
		}
		sb.WriteString("\n")
	}
	sb.WriteString("\nОтменить: «отмени задачу 1». Выключить: «выключи задачу 1».")
	return sb.String()
}

func (b *Bot) changeTasksText(ctx context.Context, channel, target, text string, action taskAction) string {
	tasks, err := b.watch.ListForTarget(ctx, channel, target)
	if err != nil {
		return "Не удалось прочитать задачи: база недоступна."
	}
	if len(tasks) == 0 {
		return "У вас нет задач наблюдения."
	}

	task, ok := pickTask(tasks, text)
	if !ok {
		return "Не нашёл такую задачу.\n\n" + b.listTasksText(ctx, channel, target)
	}

	switch action {
	case taskActionDelete:
		if err := b.watch.Delete(ctx, task.ID); err != nil {
			return "Не удалось удалить задачу: " + err.Error()
		}
		return fmt.Sprintf("Задача «%s» удалена.", task.Title)
	case taskActionPause:
		active := false
		if err := b.watch.Update(ctx, task.ID, watcher.UpdateInput{Active: &active}); err != nil {
			return "Не удалось выключить задачу: " + err.Error()
		}
		return fmt.Sprintf("Задача «%s» выключена. Включить: «включи задачу %d».", task.Title, taskNumber(tasks, task.ID))
	case taskActionResume:
		active := true
		if err := b.watch.Update(ctx, task.ID, watcher.UpdateInput{Active: &active}); err != nil {
			return "Не удалось включить задачу: " + err.Error()
		}
		return fmt.Sprintf("Задача «%s» снова включена.", task.Title)
	}
	return "Готово."
}

// pickTask выбирает задачу по номеру в списке или по части названия.
func pickTask(tasks []watcher.Task, text string) (watcher.Task, bool) {
	if m := numberRe.FindString(text); m != "" {
		if n, err := strconv.Atoi(m); err == nil && n >= 1 && n <= len(tasks) {
			return tasks[n-1], true
		}
	}

	// Номер не назван — ищем по куску названия: «отмени задачу про 132».
	n := normalized(text)
	for _, t := range tasks {
		if title := normalized(t.Title); title != "" && strings.Contains(n, title) {
			return t, true
		}
		if src := normalized(t.SourceText); len(src) > 5 && strings.Contains(n, src) {
			return t, true
		}
	}

	// Совпадение по словам названия без учёта порядка: «задачу про номер 132».
	words := strings.Fields(normalized(strings.ReplaceAll(strings.ReplaceAll(text, "задачу", " "), "наблюдение", " ")))
	best := -1
	bestHits := 0
	for i, t := range tasks {
		title := normalized(t.Title)
		hits := 0
		for _, w := range words {
			if len(w) >= 3 && strings.Contains(title, w) {
				hits++
			}
		}
		if hits > bestHits {
			best, bestHits = i, hits
		}
	}
	if best >= 0 {
		return tasks[best], true
	}
	return watcher.Task{}, false
}

func taskNumber(tasks []watcher.Task, id uuid.UUID) int {
	for i, t := range tasks {
		if t.ID == id {
			return i + 1
		}
	}
	return 0
}

// --- подтверждение в памяти ---

func (b *Bot) setPending(chatID int64, draft *watchDraft) {
	b.pendingMu.Lock()
	defer b.pendingMu.Unlock()
	if b.pending == nil {
		b.pending = make(map[int64]pendingWatch)
	}
	b.pending[chatID] = pendingWatch{
		input:   draft.input,
		summary: draft.summary,
		expires: time.Now().Add(watchPendingTTL),
	}
}

func (b *Bot) peekPending(chatID int64) (pendingWatch, bool) {
	b.pendingMu.Lock()
	defer b.pendingMu.Unlock()
	p, ok := b.pending[chatID]
	return p, ok
}

func (b *Bot) clearPending(chatID int64) {
	b.pendingMu.Lock()
	defer b.pendingMu.Unlock()
	delete(b.pending, chatID)
}

// --- мелочи ---

func proposalFromInput(input watcher.Input, summary string) *ClientProposal {
	return &ClientProposal{
		Title:           input.Title,
		SourceText:      input.SourceText,
		Summary:         summary,
		DetectionKinds:  input.DetectionKinds,
		ObjectClasses:   input.ObjectClasses,
		Colors:          input.Colors,
		CameraIDs:       input.CameraIDs,
		PersonNames:     input.PersonNames,
		FaceIDs:         input.FaceIDs,
		MatchTypes:      input.MatchTypes,
		PlatePatterns:   input.PlatePatterns,
		CooldownMinutes: cooldownOr(input.Cooldown, 10),
		Once:            input.Once != nil && *input.Once,
		ExpiresAt:       input.ExpiresAt,
	}
}

func cooldownOr(v *int, fallback int) int {
	if v == nil {
		return fallback
	}
	return *v
}

func boolPtr(v bool) *bool { return &v }

func cleanValues(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(strings.ToLower(item))
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func uniqueStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
