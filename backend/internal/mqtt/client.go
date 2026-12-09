package mqtt

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/rs/zerolog/log"
)

// Message — входящее MQTT-сообщение.
//
// Retained важен: брокер повторяет retained-сообщение при каждой подписке, и
// старая команда «включить запись» иначе применилась бы снова после
// перезапуска NVR.
type Message struct {
	Topic    string
	Payload  []byte
	Retained bool
}

// rawClient — минимум, который нужен клиенту от библиотеки.
//
// Интерфейс, а не прямое использование paho: очередь и поведение при
// недоступном брокере проверяются тестами без сети и без брокера.
type rawClient interface {
	Connect() error
	Disconnect()
	Publish(topic string, payload []byte, retain bool) error
	Subscribe(topic string, handler func(Message)) error
	// SetOnConnect вызывается при каждом успешном подключении, включая
	// переподключение: после разрыва брокер мог перезапуститься и забыть
	// retained-состояние, поэтому его надо опубликовать заново.
	SetOnConnect(func())
}

// message — сообщение в очереди публикации.
type message struct {
	topic   string
	payload []byte
	retain  bool
}

// Client — MQTT-клиент с неблокирующей публикацией.
type Client struct {
	opts   Options
	topics Topics
	raw    rawClient
	queue  chan message
	// dropped считает отброшенные сообщения: молчаливая потеря хуже
	// задержки, и счётчик виден в статистике.
	dropped atomic.Uint64

	mu          sync.Mutex
	handlers    map[string]func(Message)
	onConn      func()
	isConnected bool
	lastDropLog atomic.Int64
}

// NewClient создаёт клиент к брокеру из opts.
func NewClient(opts Options) *Client {
	opts = opts.withDefaults()
	c := &Client{
		opts:     opts,
		topics:   NewTopics(opts.TopicPrefix),
		queue:    make(chan message, defaultQueueSize),
		handlers: make(map[string]func(Message)),
	}
	c.raw = newPahoRaw(opts)
	c.raw.SetOnConnect(c.connected)
	return c
}

// newClientWithRaw собирает клиент поверх подставного транспорта: так тесты
// проверяют очередь и переподключение без брокера.
func newClientWithRaw(opts Options, raw rawClient, queueSize int) *Client {
	opts = opts.withDefaults()
	c := &Client{
		opts:     opts,
		topics:   NewTopics(opts.TopicPrefix),
		raw:      raw,
		queue:    make(chan message, queueSize),
		handlers: make(map[string]func(Message)),
	}
	raw.SetOnConnect(c.connected)
	return c
}

// Prefix возвращает корень тем — его использует Bridge для имён топиков.
func (c *Client) Prefix() string { return c.opts.TopicPrefix }

// Dropped возвращает число отброшенных сообщений.
func (c *Client) Dropped() uint64 { return c.dropped.Load() }

// OnConnect задаёт обработчик, который вызывается после каждого успешного
// подключения: Bridge перепубликует state-топики, которые брокер мог забыть.
func (c *Client) OnConnect(f func()) {
	c.mu.Lock()
	c.onConn = f
	c.mu.Unlock()
}

// Publish ставит сообщение в очередь.
//
// Не блокирует вызывающего: детекция не должна ждать брокера. При полной
// очереди сообщение отбрасывается — потеря MQTT-копии события дешевле
// задержки обработки кадра, а само событие уже в базе.
func (c *Client) Publish(topic string, payload []byte, retain bool) {
	m := message{topic: topic, payload: payload, retain: retain}
	select {
	case c.queue <- m:
	default:
		c.dropped.Add(1)
		// Не чаще раза в 10 секунд: при лежащем брокере очередь
		// переполняется каждый кадр, и журнал превратился бы в спам.
		now := time.Now().Unix()
		if last := c.lastDropLog.Load(); now-last >= 10 && c.lastDropLog.CompareAndSwap(last, now) {
			log.Warn().Uint64("dropped", c.Dropped()).
				Msg("mqtt: очередь переполнена, сообщения отбрасываются")
		}
	}
}

// Subscribe подписывается на тему. Обработчик получает сообщение целиком:
// по теме разбираются команды вида <prefix>/<камера>/<функция>/set, а
// retained-флаг отсекает повтор старых команд.
//
// Если соединение уже установлено, подписка уходит брокеру сразу: Bridge
// регистрирует обработчики позже первого подключения (он сначала читает
// камеры и историю), и без этого set-топики не работали бы до реконнекта.
func (c *Client) Subscribe(topic string, handler func(Message)) {
	c.mu.Lock()
	c.handlers[topic] = handler
	connected := c.isConnected
	c.mu.Unlock()
	if connected {
		go func() {
			if err := c.raw.Subscribe(topic, handler); err != nil {
				log.Warn().Err(err).Str("topic", topic).Msg("mqtt: подписка не удалась")
			}
		}()
	}
}

// Run подключается и обслуживает очередь до отмены ctx.
func (c *Client) Run(ctx context.Context) error {
	if err := c.raw.Connect(); err != nil {
		// Не выходим: брокер может вернуться позже, а очередь обязана
		// жить. Paho продолжает попытки в фоне (connect retry), и после
		// успешного подключения OnConnect опубликует available и
		// восстановит подписки.
		log.Warn().Err(err).Msg("mqtt: подключение не удалось, повторяем в фоне")
	}

	// online публикуется и здесь, и в OnConnect: в тестовой заглушке
	// OnConnect может не вызываться, а повторная retained-публикация
	// того же значения безвредна.
	c.publishNow(c.topics.Available(), []byte("online"), true)

	for {
		select {
		case <-ctx.Done():
			c.mu.Lock()
			c.isConnected = false
			c.mu.Unlock()
			// Штатная остановка отличается от обрыва: подписчик должен
			// увидеть stopped, а не offline из Will-сообщения.
			c.publishNow(c.topics.Available(), []byte("stopped"), true)
			c.raw.Disconnect()
			return nil
		case m := <-c.queue:
			if err := c.raw.Publish(m.topic, m.payload, m.retain); err != nil {
				log.Debug().Err(err).Str("topic", m.topic).Msg("mqtt: публикация не удалась")
			}
		}
	}
}

// connected вызывается при каждом успешном подключении.
func (c *Client) connected() {
	c.mu.Lock()
	c.isConnected = true
	c.mu.Unlock()
	c.publishNow(c.topics.Available(), []byte("online"), true)
	// Подписки восстанавливаются здесь, а не только при первом запуске:
	// после перезапуска брокера сессия может пропасть, и без повторной
	// подписки set-топики молча перестанут принимать команды.
	// Отдельная горутина: ожидание SUBACK внутри обработчика подключения
	// paho задерживало бы его сетевой цикл.
	go c.resubscribe()
	c.mu.Lock()
	cb := c.onConn
	c.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// resubscribe повторяет все зарегистрированные подписки.
func (c *Client) resubscribe() {
	c.mu.Lock()
	handlers := make(map[string]func(Message), len(c.handlers))
	for topic, h := range c.handlers {
		handlers[topic] = h
	}
	c.mu.Unlock()
	for topic, h := range handlers {
		if err := c.raw.Subscribe(topic, h); err != nil {
			log.Warn().Err(err).Str("topic", topic).Msg("mqtt: подписка не удалась")
		}
	}
}

// publishNow публикует вне очереди: сообщение о доступности должно уйти
// до событий, а не после сотни накопившихся.
func (c *Client) publishNow(topic string, payload []byte, retain bool) {
	if err := c.raw.Publish(topic, payload, retain); err != nil {
		log.Debug().Err(err).Str("topic", topic).Msg("mqtt: публикация не удалась")
	}
}

// pahoRaw — транспорт paho.
type pahoRaw struct {
	client paho.Client

	mu        sync.Mutex
	onConnect func()
}

func newPahoRaw(opts Options) *pahoRaw {
	p := &pahoRaw{}
	o := paho.NewClientOptions().
		AddBroker(brokerAddress(opts.URL)).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		// Clean session выключен: брокер помнит наши подписки между
		// переподключениями, и после обрыва не нужно подписываться заново.
		SetCleanSession(false).
		SetWill(NewTopics(opts.TopicPrefix).Available(), "offline", 0, true)
	if opts.ClientID != "" {
		o.SetClientID(opts.ClientID)
	} else if host, err := os.Hostname(); err == nil && host != "" {
		o.SetClientID("nvr-" + host)
	} else {
		o.SetClientID("nvr")
	}
	o.SetOnConnectHandler(func(paho.Client) {
		p.mu.Lock()
		cb := p.onConnect
		p.mu.Unlock()
		if cb != nil {
			cb()
		}
	})
	p.client = paho.NewClient(o)
	return p
}

func (p *pahoRaw) Connect() error {
	token := p.client.Connect()
	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("mqtt: таймаут подключения")
	}
	return token.Error()
}

func (p *pahoRaw) Disconnect() { p.client.Disconnect(250) }

func (p *pahoRaw) Publish(topic string, payload []byte, retain bool) error {
	if !p.client.IsConnectionOpen() {
		return fmt.Errorf("mqtt: нет соединения")
	}
	// QoS 0: ждать подтверждения нечего, вызов не блокирует обработку.
	p.client.Publish(topic, 0, retain, payload)
	return nil
}

func (p *pahoRaw) Subscribe(topic string, handler func(Message)) error {
	token := p.client.Subscribe(topic, 0, func(_ paho.Client, msg paho.Message) {
		handler(Message{Topic: msg.Topic(), Payload: msg.Payload(), Retained: msg.Retained()})
	})
	if !token.WaitTimeout(5 * time.Second) {
		return fmt.Errorf("mqtt: таймаут подписки")
	}
	return token.Error()
}

func (p *pahoRaw) SetOnConnect(f func()) {
	p.mu.Lock()
	p.onConnect = f
	p.mu.Unlock()
}

// brokerAddress переводит привычную схему URL в схему paho.
//
// Paho не понимает mqtt:// и mqtts://: у него tcp:// и ssl://. Перевод
// здесь, чтобы в .env и документации остался обычный mqtt://.
func brokerAddress(raw string) string {
	switch {
	case strings.HasPrefix(raw, "mqtt://"):
		return "tcp://" + strings.TrimPrefix(raw, "mqtt://")
	case strings.HasPrefix(raw, "mqtts://"):
		return "ssl://" + strings.TrimPrefix(raw, "mqtts://")
	default:
		return raw
	}
}
