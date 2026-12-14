package domain

// Типы событий детекции. Отдельная колонка event_kind, а не object_class:
// «person» — это класс объекта, а «line» и «plate» — тип события, и в одной
// колонке они путали фильтры и статистику.
const (
	// EventKindObject — обычная детекция объекта (человек, машина, животное).
	EventKindObject = "object"
	// EventKindLine — пересечение линии.
	EventKindLine = "line"
	// EventKindFace — распознавание лица.
	EventKindFace = "face"
	// EventKindPlate — чтение номера.
	EventKindPlate = "plate"
)

// EventKindFor определяет тип события по классу объекта и метаданным.
//
// Одно правило на всю систему: раньше это знание было размазано по запросам
// (в одном месте «линия — это metadata.crossing», в другом «face — это
// object_class»), и стоило добавить новый режим, как они начинали
// расходиться. Здесь же его применяет и запись события, и миграция старых
// строк — по тем же правилам.
//
// Приоритет у признаков типа, а не у класса: событие человека, пересёкшего
// линию, — это line, а не object, иначе фильтр «покажи пересечения» его не
// найдёт.
func EventKindFor(objectClass string, metadata map[string]any) string {
	switch objectClass {
	case "face":
		return EventKindFace
	case "plate":
		return EventKindPlate
	}
	if metadata != nil {
		if _, ok := metadata["crossing"]; ok {
			return EventKindLine
		}
	}
	return EventKindObject
}
