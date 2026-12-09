package mqtt

import (
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/nats"
)

// slugFor возвращает сегмент темы камеры, запоминая его при первом обращении.
//
// Кэш-промах тоже проходит через общий распределитель: иначе событие от
// только что добавленной камеры заняло бы чужой сегмент и перезаписало
// счётчики соседней.
func (b *Bridge) slugFor(cameraID uuid.UUID, name string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if slug, ok := b.slugs[cameraID]; ok {
		return slug
	}
	used := make(map[string]bool, len(b.slugs))
	for _, s := range b.slugs {
		used[s] = true
	}
	slug := uniqueSlug(name, cameraID, used)
	b.slugs[cameraID] = slug
	return slug
}

// PublishAudio принимает сохранённое звуковое событие.
//
// Классы публикуются как есть (gunshot, scream, ...): переводить их
// в таксономию Frigate значило бы угадывать соответствие, а потребитель
// лучше знает, какие звуки ему важны.
func (b *Bridge) PublishAudio(ev nats.MQTTAudioEvent) {
	slug := b.slugFor(ev.CameraID, ev.CameraName)

	b.audioMu.Lock()
	defer b.audioMu.Unlock()

	types := b.audio[slug]
	if types == nil {
		types = make(map[string]*time.Timer)
		b.audio[slug] = types
	}
	if timer := types[ev.Class]; timer != nil {
		timer.Stop()
	}
	class := ev.Class
	// Таймер передаётся в колбэк, чтобы отличить «мой» таймер от нового,
	// поставленного более поздним событием того же класса.
	var timer *time.Timer
	timer = time.AfterFunc(b.opts.AudioOffDelay, func() { b.audioOff(slug, class, timer) })
	types[class] = timer

	b.publishRetained(b.topics.AudioType(slug, class), []byte("ON"))
	b.publishRetained(b.topics.AudioType(slug, "all"), []byte("ON"))
	b.publishRetained(b.topics.AudioDBFS(slug),
		[]byte(strconv.FormatFloat(ev.LoudnessDB, 'f', -1, 64)))
}

// audioOff гасит класс после задержки. «all» гаснет только когда не осталось
// ни одного активного класса, иначе одно событие гасило бы индикатор
// другого.
//
// timer сверяется с картой: пока этот таймер ждал мьютекса, могло прийти
// новое событие того же класса и поставить свой. Тогда старый не вправе
// ничего гасить.
func (b *Bridge) audioOff(slug, class string, timer *time.Timer) {
	b.audioMu.Lock()
	defer b.audioMu.Unlock()

	types := b.audio[slug]
	if types == nil || types[class] != timer {
		return
	}
	delete(types, class)
	b.publishRetained(b.topics.AudioType(slug, class), []byte("OFF"))
	if len(types) == 0 {
		b.publishRetained(b.topics.AudioType(slug, "all"), []byte("OFF"))
	}
}
