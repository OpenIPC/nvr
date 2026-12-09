package mqtt

import (
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nvr/backend/internal/nats"
)

// trackStaleAfter — сколько секунд без новых рамок считается «треков нет».
//
// TrackStore хранит последний кадр вечно, и без срока давности счётчик
// в Home Assistant застыл бы на последнем значении после пропажи камеры.
// Детектор присылает рамки несколько раз в секунду, так что 10 секунд
// тишины означают, что поток действительно встал.
const trackStaleAfter = 10 * time.Second

// cameraCounters — опубликованные значения счётчиков одной камеры.
type cameraCounters struct {
	classes map[string]int
}

// updateCounts пересчитывает объекты по камерам и публикует изменения.
//
// Считаются уникальные track_id последнего кадра: одна и та же машина
// приходит десятки раз в секунду, и считать рамки значило бы показывать
// десятки вместо одной. Рамки без track_id (лица, номера) не считаются:
// это не объекты, а признаки объекта.
func (b *Bridge) updateCounts(now time.Time) {
	if b.deps.Tracks == nil {
		return
	}
	b.mu.Lock()
	slugs := make(map[uuid.UUID]string, len(b.slugs))
	for id, slug := range b.slugs {
		slugs[id] = slug
	}
	b.mu.Unlock()

	for id, slug := range slugs {
		snap, ok := b.deps.Tracks.Get(id.String())
		counts := make(map[string]int)
		if ok && now.Sub(snap.Time) <= trackStaleAfter {
			tracks := make(map[int]string)
			for _, box := range snap.Boxes {
				if box.TrackID == 0 {
					continue
				}
				tracks[box.TrackID] = box.Class
			}
			for _, class := range tracks {
				counts[class]++
			}
		}

		b.mu.Lock()
		cc := b.counts[slug]
		if cc == nil {
			cc = &cameraCounters{classes: make(map[string]int)}
			b.counts[slug] = cc
		}
		changed := make(map[string]int)
		for class, prev := range cc.classes {
			if _, ok := counts[class]; !ok && prev != 0 {
				changed[class] = 0
			}
		}
		total := 0
		for class, n := range counts {
			total += n
			if cc.classes[class] != n {
				changed[class] = n
			}
		}
		if cc.classes["all"] != total {
			changed["all"] = total
		}
		for class, n := range changed {
			cc.classes[class] = n
		}
		b.mu.Unlock()

		for class, n := range changed {
			payload := []byte(strconv.Itoa(n))
			b.publishRetained(b.topics.Object(slug, class), payload)
			b.publishRetained(b.topics.ObjectActive(slug, class), payload)
		}
	}
}

// publishSnapshot публикует JPEG события в топик объекта.
//
// Frigate держит там последний снимок объекта; у нас снимок приходит вместе
// с событием, и retained-значение переживает перезапуск, пока объект снова
// не попадёт в кадр.
func (b *Bridge) publishSnapshot(ev nats.MQTTDetectionEvent, slug string) {
	if len(ev.Snapshot) == 0 {
		return
	}
	b.publishRetained(b.topics.ObjectSnapshot(slug, ev.ObjectClass), ev.Snapshot)
}

// motionOffDelay повторяет задержку Frigate по умолчанию: индикатор
// движения держится 30 секунд после последнего события.
const motionOffDelay = 30 * time.Second

// publishMotion зажигает индикатор движения камеры.
func (b *Bridge) publishMotion(slug string) {
	b.motionMu.Lock()
	defer b.motionMu.Unlock()
	if timer := b.motion[slug]; timer != nil {
		timer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(motionOffDelay, func() { b.motionOff(slug, timer) })
	b.motion[slug] = timer
	b.publishRetained(b.topics.Motion(slug), []byte("ON"))
}

// motionOff гасит индикатор, если его не переставило новое событие.
func (b *Bridge) motionOff(slug string, timer *time.Timer) {
	b.motionMu.Lock()
	defer b.motionMu.Unlock()
	if b.motion[slug] != timer {
		return
	}
	delete(b.motion, slug)
	b.publishRetained(b.topics.Motion(slug), []byte("OFF"))
}
