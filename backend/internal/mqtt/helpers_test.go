package mqtt

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
)

var camID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// fakePublisher собирает опубликованное без брокера.
type fakePublisher struct {
	mu   sync.Mutex
	msgs []message
}

func (f *fakePublisher) Publish(topic string, payload []byte, retain bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, message{topic: topic, payload: payload, retain: retain})
}

func (f *fakePublisher) value(topic string) string {
	return string(f.lastPayload(topic))
}

func (f *fakePublisher) lastPayload(topic string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []byte
	for _, m := range f.msgs {
		if m.topic == topic {
			out = m.payload
		}
	}
	return out
}

// allValues возвращает все опубликованные значения темы по порядку.
func (f *fakePublisher) allValues(topic string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.msgs {
		if m.topic == topic {
			out = append(out, string(m.payload))
		}
	}
	return out
}

// events разбирает все сообщения nvr/events.
func (f *fakePublisher) events() []EventMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []EventMessage
	for _, m := range f.msgs {
		if m.topic != "nvr/events" {
			continue
		}
		var ev EventMessage
		if err := json.Unmarshal(m.payload, &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func (f *fakePublisher) types() []string {
	var out []string
	for _, ev := range f.events() {
		out = append(out, ev.Type)
	}
	return out
}

func (f *fakePublisher) last() EventMessage {
	evs := f.events()
	if len(evs) == 0 {
		return EventMessage{}
	}
	return evs[len(evs)-1]
}

// tracked разбирает последнее сообщение nvr/tracked_object_update.
func (f *fakePublisher) lastTracked() map[string]any {
	raw := f.lastPayload("nvr/tracked_object_update")
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// reviewTypes разбирает типы всех сообщений nvr/reviews.
func (f *fakePublisher) reviewTypes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.msgs {
		if m.topic != "nvr/reviews" {
			continue
		}
		var rev struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(m.payload, &rev); err == nil {
			out = append(out, rev.Type)
		}
	}
	return out
}

// lastAccess разбирает последнее сообщение nvr/access.
func (f *fakePublisher) lastAccess() map[string]any {
	raw := f.lastPayload("nvr/access")
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
