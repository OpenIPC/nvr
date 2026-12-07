package watcher

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPlatePatternMatch проверяет три режима сравнения номеров.
//
// Для человека «номер 132» — фрагмент, а не полный знак, поэтому
// вхождение должно работать по умолчанию, а точное сравнение — только
// когда его явно выбрали.
func TestPlatePatternMatch(t *testing.T) {
	cases := []struct {
		name  string
		rule  PlatePattern
		plate string
		want  bool
	}{
		{name: "вхождение по умолчанию", rule: PlatePattern{Value: "132"}, plate: "А132ВС77", want: true},
		{name: "вхождение не совпало", rule: PlatePattern{Value: "132"}, plate: "А123ВС77", want: false},
		{name: "точное совпадение с пробелами и регистром", rule: PlatePattern{Mode: PlateExact, Value: "а 132 вс 77"}, plate: "А132ВС77", want: true},
		{name: "точное не совпало с фрагментом", rule: PlatePattern{Mode: PlateExact, Value: "132"}, plate: "А132ВС77", want: false},
		{name: "регион — суффикс", rule: PlatePattern{Mode: PlateRegion, Value: "77"}, plate: "А132ВС77", want: true},
		{name: "регион не совпал", rule: PlatePattern{Mode: PlateRegion, Value: "77"}, plate: "А132ВС50", want: false},
		{name: "пустое правило", rule: PlatePattern{Value: "  "}, plate: "А132ВС77", want: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := platePatternMatch(c.rule, c.plate); got != c.want {
				t.Fatalf("platePatternMatch(%+v, %q) = %v, want %v", c.rule, c.plate, got, c.want)
			}
		})
	}
}

// TestPersonAndPlateFromTriggers проверяет, что задача находит человека и
// номер, даже когда главным триггером события оказался объект.
func TestPersonAndPlateFromTriggers(t *testing.T) {
	task := Task{
		PersonNames:   []string{"Катя"},
		PlatePatterns: []PlatePattern{{Mode: PlateContains, Value: "132"}},
	}
	features := Features{
		CameraID:    uuid.New(),
		ObjectClass: "car",
		Kind:        TriggerObject,
		TriggerType: TriggerPlate,
		// В триггере номер подписан — сравнивать нужно сам знак.
		TriggerDetail: "неизвестный: А132ВС77",
		MatchedName:   "Катя",
		Triggers: []Trigger{
			{Type: TriggerObject, Detail: "car"},
			{Type: TriggerPlate, Detail: "неизвестный: А132ВС77"},
			{Type: TriggerFace, Detail: "Катя"},
		},
	}

	if !task.matchesCriteria(features) {
		t.Fatal("задача должна совпасть: в событии есть и Катя, и номер 132")
	}
	if got := task.identity(features); got != "катя" {
		t.Fatalf("identity = %q, want %q", got, "катя")
	}
}

// TestPersonOnlyRequiresIdentity проверяет, что задача на человека не
// срабатывает на чужое лицо.
func TestPersonOnlyRequiresIdentity(t *testing.T) {
	task := Task{PersonNames: []string{"Катя"}, DetectionKinds: []string{TriggerFace}}
	other := Features{
		Kind:        TriggerFace,
		TriggerType: TriggerFace,
		MatchedName: "Маша",
		Triggers:    []Trigger{{Type: TriggerFace, Detail: "Маша"}},
	}
	if task.matchesCriteria(other) {
		t.Fatal("задача про Катю не должна срабатывать на Машу")
	}

	known := Features{
		Kind:        TriggerFace,
		TriggerType: TriggerFace,
		MatchedName: "катя",
		Triggers:    []Trigger{{Type: TriggerFace, Detail: "катя"}},
	}
	if !task.matchesCriteria(known) {
		t.Fatal("имя должно сравниваться без учёта регистра")
	}
}

// TestCameraAndKindFilters проверяет ограничения по камере и типу.
func TestCameraAndKindFilters(t *testing.T) {
	cam := uuid.New()
	task := Task{CameraIDs: []uuid.UUID{cam}, DetectionKinds: []string{TriggerPlate}}

	if task.matchesCriteria(Features{CameraID: uuid.New(), Kind: TriggerPlate}) {
		t.Fatal("чужая камера не должна совпадать")
	}
	if task.matchesCriteria(Features{CameraID: cam, Kind: TriggerObject}) {
		t.Fatal("чужой тип события не должен совпадать")
	}
	if !task.matchesCriteria(Features{CameraID: cam, Kind: TriggerObject, TriggerType: TriggerPlate}) {
		t.Fatal("тип из массива триггеров должен учитываться")
	}
}

// TestEventKindsCollectsAllTriggers напоминает, почему смотрим не только
// на главный триггер.
func TestEventKindsCollectsAllTriggers(t *testing.T) {
	kinds := eventKinds(Features{
		Kind:     TriggerObject,
		Triggers: []Trigger{{Type: TriggerPlate}, {Type: TriggerFace}},
	})
	want := map[string]bool{TriggerObject: true, TriggerPlate: true, TriggerFace: true}
	if len(kinds) != len(want) {
		t.Fatalf("eventKinds = %v, want %d значения", kinds, len(want))
	}
	for _, k := range kinds {
		if !want[k] {
			t.Fatalf("лишний тип %q", k)
		}
	}
}

// TestCooldownKeyDiffersByIdentity проверяет, что разные номера на одной
// камере дают разные сообщения, а серия кадров одного номера — одно.
func TestCooldownKeyDiffersByIdentity(t *testing.T) {
	task := Task{ID: uuid.New()}
	cam := uuid.New()

	a := task.identity(Features{CameraID: cam, PlateText: "А132ВС77"})
	b := task.identity(Features{CameraID: cam, PlateText: "А999ВС77"})
	if a == b {
		t.Fatalf("разные номера не должны склеиваться: %q", a)
	}

	same := task.identity(Features{CameraID: cam, PlateText: "а 132 вс 77"})
	if a != same {
		t.Fatalf("один номер в разной записи должен давать один ключ: %q != %q", a, same)
	}

	key1 := cooldownKey(task, Features{CameraID: cam, PlateText: "А132ВС77"})
	key2 := cooldownKey(Task{ID: uuid.New()}, Features{CameraID: cam, PlateText: "А132ВС77"})
	if key1 == key2 {
		t.Fatal("ключ должен включать задачу: иначе задачи глушили бы друг друга")
	}
}

// TestCooldownAllows проверяет задержку повторов.
func TestCooldownAllows(t *testing.T) {
	s := &Service{cooldowns: make(map[string]time.Time)}
	now := time.Now()

	// Нулевая задержка — сообщать каждый раз.
	if !s.cooldownAllows(Task{CooldownMinutes: 0}, "k", now) {
		t.Fatal("нулевая задержка должна пропускать всё")
	}

	task := Task{CooldownMinutes: 10}
	if !s.cooldownAllows(task, "k", now) {
		t.Fatal("первое событие должно проходить")
	}
	s.markCooldown("k", now)
	if s.cooldownAllows(task, "k", now.Add(5*time.Minute)) {
		t.Fatal("внутри окна повтор должен быть подавлен")
	}
	if !s.cooldownAllows(task, "k", now.Add(11*time.Minute)) {
		t.Fatal("после окна повтор должен проходить")
	}
}
