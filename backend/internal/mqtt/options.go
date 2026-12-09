// Package mqtt публикует события и состояния NVR во внешний MQTT-брокер
// в формате, совместимом с Frigate.
//
// Зачем свой пакет, а не готовый мост. Формат сообщений Frigate (поля
// before/after, счётчики объектов, snapshot-топики) — наш внешний контракт,
// и его надо собирать из наших же событий. Пакет держит это в одном месте:
// клиент к брокеру, имена тем, сборку сообщений и обработку команд.
package mqtt

import "time"

// Значения по умолчанию собраны здесь, а не в config: пустой адрес брокера
// выключает подсистему целиком, а остальные настройки имеют смысл только
// вместе с ним и не должны требовать заполнения в .env.
const (
	DefaultTopicPrefix = "nvr"
	defaultStatsPeriod = 60 * time.Second
	defaultAudioOff    = 30 * time.Second
	defaultEventTTL    = 600 * time.Second
	defaultQueueSize   = 1024
)

// Options — настройки MQTT-шины.
type Options struct {
	// URL брокера, например mqtt://192.168.22.111:1883. Пусто выключает
	// всю подсистему: установка без брокера работает как раньше.
	URL string
	// TopicPrefix — корень тем. Свой префикс (nvr) по умолчанию, чтобы
	// не перезаписывать retained-сообщения живого Frigate на том же
	// брокере; при отказе от Frigate префикс можно сменить на frigate.
	TopicPrefix string
	// ClientID пуст означает nvr-<hostname>.
	ClientID string
	// ControlEnabled разрешает set-топики. По умолчанию выключены:
	// доступ к брокеру не должен сам по себе давать право отключить
	// детекцию или запись.
	ControlEnabled bool
	// AccessEnabled разрешает публикацию событий СКУД (имена людей,
	// номера карт) в nvr/access. Отдельно от камерной шины: это данные
	// другого уровня доступа.
	AccessEnabled bool
	// StatsInterval, AudioOffDelay и EventTTL — периоды публикации
	// статистики, удержания звукового «ON» и закрытия события без клипа.
	StatsInterval time.Duration
	AudioOffDelay time.Duration
	EventTTL      time.Duration
}

// withDefaults подставляет рабочие значения: нулевой интервал означал бы
// «никогда», а не «по умолчанию», и тикеры молчали бы.
func (o Options) withDefaults() Options {
	if o.TopicPrefix == "" {
		o.TopicPrefix = DefaultTopicPrefix
	}
	if o.StatsInterval <= 0 {
		o.StatsInterval = defaultStatsPeriod
	}
	if o.AudioOffDelay <= 0 {
		o.AudioOffDelay = defaultAudioOff
	}
	if o.EventTTL <= 0 {
		o.EventTTL = defaultEventTTL
	}
	return o
}
