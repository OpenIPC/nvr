package mqtt

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// CameraInfo — минимум сведений о камере, который нужен шине.
type CameraInfo struct {
	ID     uuid.UUID
	Name   string
	Status string
}

// cyrillicToLatin — транслитерация для сегмента темы.
//
// Имена камер в NVR задаёт человек, и они часто русские. Оставить кириллицу
// в теме технически можно (MQTT кодирует UTF-8), но такие темы неудобно
// набирать в автоматизациях, а часть потребителей их не поддерживает.
// Таблица простая и предсказуемая: менять её после выпуска нельзя, иначе
// у существующих автоматизаций поменяются адреса.
var cyrillicToLatin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e",
	'ж': "zh", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m",
	'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
	'ф': "f", 'х': "h", 'ц': "c", 'ч': "ch", 'ш': "sh", 'щ': "sch",
	'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

// CameraSlug делает читаемый сегмент темы из имени камеры.
//
// Пустое имя (или имя только из символов, которые не пережили чистку) даёт
// cam_<первые 8 символов UUID>: тема должна существовать всегда, даже у
// камеры, которую ещё не успели назвать.
func CameraSlug(name string, id uuid.UUID) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if tr, ok := cyrillicToLatin[r]; ok {
			b.WriteString(tr)
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		b.WriteRune('_')
	}
	slug := strings.Trim(collapseUnderscores(b.String()), "_")
	if slug == "" {
		return "cam_" + shortID(id)
	}
	return slug
}

// CameraSlugs присваивает камерам уникальные сегменты тем.
//
// Одинаковые имена двух камер дали бы один и тот же топик, и счётчики одной
// камеры молча перезаписывались бы другой. Суффикс добавляется всем, кроме
// первого в детерминированном порядке (по UUID): результат не должен
// зависеть от порядка списка из базы.
func CameraSlugs(cams []CameraInfo) map[uuid.UUID]string {
	sorted := make([]CameraInfo, len(cams))
	copy(sorted, cams)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID.String() < sorted[j].ID.String() })

	used := make(map[string]bool, len(sorted))
	out := make(map[uuid.UUID]string, len(sorted))
	for _, cam := range sorted {
		slug := uniqueSlug(cam.Name, cam.ID, used)
		used[slug] = true
		out[cam.ID] = slug
	}
	return out
}

// uniqueSlug подбирает свободный сегмент темы.
//
// Одного суффикса мало: имя камеры может само совпасть с чужим суффиксом
// («cam 12345678» и вторая «cam» с UUID 12345678...). Поэтому перебор, а
// не одна попытка.
func uniqueSlug(name string, id uuid.UUID, used map[string]bool) string {
	base := CameraSlug(name, id)
	slug := base
	for i := 1; used[slug]; i++ {
		if i == 1 {
			slug = base + "_" + shortID(id)
		} else {
			slug = fmt.Sprintf("%s_%d", base, i)
		}
	}
	return slug
}

func collapseUnderscores(s string) string {
	var b strings.Builder
	prev := false
	for _, r := range s {
		if r == '_' {
			if prev {
				continue
			}
			prev = true
		} else {
			prev = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func shortID(id uuid.UUID) string {
	s := strings.ReplaceAll(id.String(), "-", "")
	if len(s) < 8 {
		return s
	}
	return s[:8]
}
