package service

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
)

// speechRule — сценарий «услышали стоп-слово на этой камере».
func speechRule(camera uuid.UUID, patterns ...string) domain.SecurityRule {
	return domain.SecurityRule{
		ID:             uuid.New(),
		Name:           "караул",
		Source:         "speech",
		SpeechPatterns: patterns,
		CameraIDs:      []uuid.UUID{camera},
	}
}

func TestSpeechRuleMatchesPhrase(t *testing.T) {
	e := NewSecurityRuleEngine(nil, nil)
	camera := uuid.New()
	rule := speechRule(camera, "караул", "помог*")

	match := ruleEvent{
		CameraID:    camera,
		CameraName:  "домофон",
		ObjectClass: domain.ObjectClassSpeech,
		SpeechText:  "Караул! Помогите, пожалуйста!",
		Confidence:  0.9,
	}
	if fails := e.ruleMatchesEvent(rule, match); len(fails) != 0 {
		t.Fatalf("фраза должна подходить сценарию, отказы: %+v", fails)
	}
}

func TestSpeechRuleRejectsOtherPhrase(t *testing.T) {
	e := NewSecurityRuleEngine(nil, nil)
	camera := uuid.New()
	rule := speechRule(camera, "караул")

	// Обычный разговор у двери: слово другое.
	ev := ruleEvent{
		CameraID:    camera,
		CameraName:  "домофон",
		ObjectClass: domain.ObjectClassSpeech,
		SpeechText:  "здравствуйте, это доставка",
	}
	fails := e.ruleMatchesEvent(rule, ev)
	if len(fails) != 1 || fails[0].key != "speech" {
		t.Fatalf("ожидался отказ по словам, получено: %+v", fails)
	}
	// Отказ обязан называть фразу: по нему видно, что слышал сервер.
	if !strings.Contains(fails[0].detail, "доставка") {
		t.Errorf("в причине нет фразы: %q", fails[0].detail)
	}

	// И он попадает в журнал пропусков: «своя камера, но не те слова».
	e.noteReject(rule, ev, fails)
	got := e.Rejects(rule.ID, 10)
	if len(got) != 1 || got[0].MatchedName != "" {
		t.Fatalf("пропуск по словам не записан: %+v", got)
	}
	if !strings.Contains(got[0].Detail, "доставка") {
		t.Errorf("в журнале пропусков нет фразы: %q", got[0].Detail)
	}
}

func TestSpeechRuleNeedsSpeechSource(t *testing.T) {
	e := NewSecurityRuleEngine(nil, nil)
	camera := uuid.New()
	rule := speechRule(camera, "караул")

	// Событие детекции (человек в кадре) к сценарию по речи отношения не имеет.
	ev := ruleEvent{
		CameraID:    camera,
		ObjectClass: "person",
	}
	fails := e.ruleMatchesEvent(rule, ev)
	if len(fails) == 0 {
		t.Fatal("событие детекции не должно подходить сценарию по речи")
	}
	found := false
	for _, f := range fails {
		if f.key == "source" {
			found = true
		}
	}
	if !found {
		t.Fatalf("в отказах нет причины по источнику: %+v", fails)
	}
}

func TestSpeechRuleWithoutPatternsMatchesAnySpeech(t *testing.T) {
	e := NewSecurityRuleEngine(nil, nil)
	camera := uuid.New()
	rule := speechRule(camera) // шаблонов нет — любая фраза

	ev := ruleEvent{
		CameraID:    camera,
		ObjectClass: domain.ObjectClassSpeech,
		SpeechText:  "что угодно",
	}
	if fails := e.ruleMatchesEvent(rule, ev); len(fails) != 0 {
		t.Fatalf("сценарий без шаблонов должен срабатывать на любую фразу: %+v", fails)
	}
}
