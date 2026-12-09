package mqtt

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRaw — транспорт без сети: записывает опубликованное и позволяет
// проверять очередь и поведение при отказе брокера.
type fakeRaw struct {
	mu        sync.Mutex
	published []message
	onConnect func()
	subs      map[string]func(Message)
	fail      bool
}

func (f *fakeRaw) Connect() error {
	if f.onConnect != nil {
		f.onConnect()
	}
	return nil
}

func (f *fakeRaw) Disconnect() {}

func (f *fakeRaw) Publish(topic string, payload []byte, retain bool) error {
	if f.fail {
		return fmt.Errorf("broker down")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.published = append(f.published, message{topic: topic, payload: payload, retain: retain})
	return nil
}

func (f *fakeRaw) Subscribe(topic string, handler func(Message)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = map[string]func(Message){}
	}
	f.subs[topic] = handler
	return nil
}

// hasSub читает карту подписок под тем же мьютексом, с которым её пишет
// Subscribe: иначе тест ловит гонку данных.
func (f *fakeRaw) hasSub(topic string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.subs[topic] != nil
}

func (f *fakeRaw) SetOnConnect(cb func()) { f.onConnect = cb }

func (f *fakeRaw) values(topic string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.published {
		if m.topic == topic {
			out = append(out, string(m.payload))
		}
	}
	return out
}

func TestPublishDoesNotBlockWhenQueueFull(t *testing.T) {
	raw := &fakeRaw{}
	c := newClientWithRaw(Options{TopicPrefix: "nvr"}, raw, 1)
	c.Publish("nvr/a", []byte("1"), false)

	done := make(chan struct{})
	go func() {
		c.Publish("nvr/b", []byte("2"), false)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("Publish заблокировался на полной очереди")
	}
	if c.Dropped() != 1 {
		t.Fatalf("Dropped() = %d, want 1", c.Dropped())
	}
}

func TestRunPublishesAvailabilityAndDrainsQueue(t *testing.T) {
	raw := &fakeRaw{}
	c := newClientWithRaw(Options{TopicPrefix: "nvr"}, raw, 4)
	c.Publish("nvr/a", []byte("1"), false)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	deadline := time.Now().Add(time.Second)
	for len(raw.values("nvr/a")) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := raw.values("nvr/a"); len(got) != 1 || got[0] != "1" {
		t.Fatalf("nvr/a = %v, want [1]", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() = %v", err)
	}
	avail := raw.values("nvr/available")
	if len(avail) == 0 || avail[0] != "online" || avail[len(avail)-1] != "stopped" {
		t.Fatalf("available = %v, want online ... stopped", avail)
	}
}

func TestRunSubscribesRegisteredHandlers(t *testing.T) {
	raw := &fakeRaw{}
	c := newClientWithRaw(Options{TopicPrefix: "nvr"}, raw, 1)
	c.Subscribe("nvr/cmd", func(Message) {})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	deadline := time.Now().Add(time.Second)
	for !raw.hasSub("nvr/cmd") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !raw.hasSub("nvr/cmd") {
		t.Fatal("подписка не применена после подключения")
	}
	cancel()
	<-done
}

// Подписка, зарегистрированная уже после подключения, должна уйти брокеру
// без реконнекта: Bridge регистрирует обработчики позже первого connect.
func TestSubscribeAfterConnectSendsToBroker(t *testing.T) {
	raw := &fakeRaw{}
	c := newClientWithRaw(Options{TopicPrefix: "nvr"}, raw, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	deadline := time.Now().Add(time.Second)
	for len(raw.values("nvr/available")) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	c.Subscribe("nvr/late", func(Message) {})
	deadline = time.Now().Add(time.Second)
	for !raw.hasSub("nvr/late") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !raw.hasSub("nvr/late") {
		t.Fatal("подписка после подключения не ушла брокеру")
	}
	cancel()
	<-done
}

func TestBrokerAddress(t *testing.T) {
	cases := map[string]string{
		"mqtt://host:1883":  "tcp://host:1883",
		"mqtts://host:8883": "ssl://host:8883",
		"tcp://host:1883":   "tcp://host:1883",
	}
	for in, want := range cases {
		if got := brokerAddress(in); got != want {
			t.Errorf("brokerAddress(%q) = %q, want %q", in, got, want)
		}
	}
	if strings.Contains(brokerAddress("mqtt://user:pass@host:1883"), "mqtt://") {
		t.Error("схема mqtt:// не переведена")
	}
}
