// Package discovery объявляет сервер в локальной сети через mDNS.
//
// Зачем это нужно. Клиент (настольное приложение, мобильный клиент,
// интеграция) при первом запуске просит ввести адрес сервера. Адрес знает
// администратор, а не пользователь: в типовой сети это 192.168.x.y, и
// ошибка в одной цифре выглядит как «сервер не отвечает». С mDNS клиент
// находит сервер сам и предлагает список найденных — как это делают
// принтеры и камеры.
//
// Публикуется служба _nvr._tcp с параметрами в TXT-записи: путь к API и
// название установки. Пароль и токены в объявлении не участвуют — вход
// остаётся обязательным, обнаружение лишь избавляет от набора адреса.
package discovery

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
	"github.com/rs/zerolog/log"
)

// ServiceType — тип службы mDNS. Клиенты ищут именно его.
//
// `_nvr` — короткое имя продукта; `_tcp`, потому что API работает по HTTP
// поверх TCP. Имя не должно меняться: по нему клиенты и находят сервер.
const ServiceType = "_nvr._tcp"

// Domain — домен mDNS. `local.` — единственный, который положено
// использовать в локальной сети.
const Domain = "local."

// APIPath — путь, с которого начинается REST API. Попадает в TXT, чтобы
// клиент не собирал его из догадок.
const APIPath = "/api/v1"

// Config — параметры объявления.
type Config struct {
	// Instance — имя установки, как его увидит пользователь в списке.
	// Пусто — берётся имя хоста.
	Instance string
	// Port — порт HTTP API сервера (не порт панели: клиенту нужен API).
	Port int
	// Version — версия сервера для TXT-записи. Может быть пустой: поле
	// необязательное, и клиент не должен на него рассчитывать.
	Version string
	// Enabled — выключатель. На сервере без multicast (или с несколькими
	// сетевыми картами, где объявление мешает) его гасят переменной
	// окружения.
	Enabled bool
}

// Status — состояние объявления для интерфейса и проверки.
type Status struct {
	Enabled bool `json:"enabled"`
	// Running — объявление действительно опубликовано. Отличается от
	// Enabled: включённое объявление может не подняться, если в сети нет
	// multicast.
	Running  bool   `json:"running"`
	Instance string `json:"instance"`
	Service  string `json:"service"`
	Port     int    `json:"port"`
	APIPath  string `json:"api_path"`
	// Host — имя, по которому сервер доступен как `<host>.local`.
	Host string `json:"host"`
	// Error — почему объявление не поднялось. Пусто, если всё хорошо.
	Error string `json:"error,omitempty"`
}

// Service публикует сервер в локальной сети.
type Service struct {
	cfg Config

	mu     sync.Mutex
	server *zeroconf.Server
	// instance — итоговое имя: из настроек или из имени хоста. Хранится,
	// потому что нужно и в объявлении, и в ответе о состоянии.
	instance string
	host     string
	lastErr  error
	// started и stopped разводят «объявление уже начато» и «сервер
	// останавливается»: регистрация идёт в фоне и может завершиться
	// позже остановки.
	started bool
	stopped bool
}

// New создаёт службу объявления. Публикация начинается в Start.
func New(cfg Config) *Service {
	instance := strings.TrimSpace(cfg.Instance)
	if instance == "" {
		// Имя хоста — разумное умолчание: в сети с несколькими серверами
		// они различимы без настройки, а «nvr» у всех одинаковый.
		if host, err := os.Hostname(); err == nil {
			instance = host
		}
	}
	if instance == "" {
		instance = "nvr"
	}
	// Точка в конце имени хоста ломает и объявление, и поиск: mDNS
	// добавляет домен сам.
	instance = strings.TrimSuffix(instance, ".")
	return &Service{cfg: cfg, instance: instance, host: instance}
}

// Start публикует объявление и сразу возвращается.
//
// Регистрация идёт в фоне намеренно: zeroconf собирает список сетевых
// интерфейсов и рассылает первое объявление, и на сервере с несколькими
// картами это занимает десятки секунд. Держать на этом запуск HTTP-сервера
// нельзя — панель и камеры должны подниматься сразу.
//
// Ошибка не роняет сервер: обнаружение — удобство, а не условие работы.
// Если multicast в сети запрещён (частая настройка гостевых сетей и
// VLAN), сервер продолжает работать, а в состоянии остаётся причина.
func (s *Service) Start() {
	s.mu.Lock()
	if !s.cfg.Enabled || s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	go s.register()
}

// register публикует объявление в фоне.
func (s *Service) register() {
	txt := []string{
		"path=/",
		"api=" + APIPath,
		"name=" + s.instance,
		// Признак «нужен вход»: клиент не должен пытаться открыть
		// интерфейс без авторизации и показывать пустой экран.
		"auth=required",
	}
	if s.cfg.Version != "" {
		txt = append(txt, "version="+s.cfg.Version)
	}

	server, err := zeroconf.Register(s.instance, ServiceType, Domain, s.cfg.Port, txt, selectIfaces())

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.lastErr = err
		log.Warn().Err(err).Str("instance", s.instance).
			Msg("обнаружение в сети не поднялось: сервер работает, но клиенты не найдут его сами")
		return
	}
	if s.stopped {
		// Сервер остановили, пока шла регистрация: снимаем объявление,
		// иначе имя останется в кеше клиентов уже выключенного сервера.
		server.Shutdown()
		return
	}
	s.server = server
	s.lastErr = nil
	log.Info().Str("instance", s.instance).Str("service", ServiceType).
		Int("port", s.cfg.Port).Msg("сервер объявлен в локальной сети")
}

// Stop снимает объявление.
//
// Нужно при остановке: без этого имя остаётся в кеше клиентов до
// истечения срока записи, и они предлагают сервер, который уже выключен.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.server != nil {
		s.server.Shutdown()
		s.server = nil
	}
}

// Status возвращает состояние объявления.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()

	st := Status{
		Enabled:  s.cfg.Enabled,
		Running:  s.server != nil,
		Instance: s.instance,
		Service:  ServiceType,
		Port:     s.cfg.Port,
		APIPath:  APIPath,
		Host:     s.host + ".local",
	}
	if s.lastErr != nil {
		st.Error = s.lastErr.Error()
	}
	return st
}

// Found — найденный в сети сервер.
type Found struct {
	Instance  string            `json:"instance"`
	Host      string            `json:"host"`
	Addresses []string          `json:"addresses"`
	Port      int               `json:"port"`
	TXT       map[string]string `json:"txt,omitempty"`
}

// selectIfaces выбирает сетевые интерфейсы для объявления.
//
// Без выбора zeroconf объявляет сервер на всех интерфейсах, и в выдаче
// клиента рядом с адресом в локальной сети оказываются адреса
// docker-мостов (172.17.0.1, 172.18.0.1) и veth-пар. Клиент пробует их,
// получает отказ и показывает «сервер не отвечает», хотя сеть в порядке.
//
// Пустой результат означает «не смогли решить» — тогда объявляем на всех:
// лучше лишний адрес, чем пропавшее объявление.
func selectIfaces() []net.Interface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	chosen := make([]net.Interface, 0, len(ifaces))
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if ifc.Flags&net.FlagMulticast == 0 {
			// На таком интерфейсе mDNS физически не работает.
			continue
		}
		name := ifc.Name
		isBridge := strings.HasPrefix(name, "docker") ||
			strings.HasPrefix(name, "br-") ||
			strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") ||
			strings.HasPrefix(name, "cni") ||
			strings.HasPrefix(name, "flannel")
		if isBridge {
			continue
		}
		chosen = append(chosen, ifc)
	}
	return chosen
}

// Probe ищет серверы в сети и возвращает найденные.
//
// Нужен для самопроверки: администратор нажимает «Проверить видимость» и
// видит, объявлен ли сервер так, как его увидят клиенты. Заодно это
// единственный способ проверить обнаружение на стенде без сторонних
// утилит вроде avahi-browse.
//
// Себя из выдачи не исключаем: если сервер не видит собственного
// объявления, значит multicast не доходит даже до него, и клиенты тем
// более ничего не найдут.
func Probe(ctx context.Context, timeout time.Duration) ([]Found, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, fmt.Errorf("поиск в сети недоступен: %w", err)
	}

	entries := make(chan *zeroconf.ServiceEntry, 16)
	browseCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := resolver.Browse(browseCtx, ServiceType, Domain, entries); err != nil {
		return nil, fmt.Errorf("поиск в сети не начался: %w", err)
	}

	found := make([]Found, 0, 4)
	seen := make(map[string]bool, 4)
	for {
		select {
		case <-browseCtx.Done():
			return found, nil
		case entry, ok := <-entries:
			if !ok {
				return found, nil
			}
			if entry == nil {
				continue
			}
			// Одна и та же служба приходит несколько раз (по каждому
			// интерфейсу и адресу) — оставляем первый ответ.
			key := entry.Instance + "|" + entry.HostName
			if seen[key] {
				continue
			}
			seen[key] = true

			txt := make(map[string]string, len(entry.Text))
			for _, t := range entry.Text {
				if k, v, ok := strings.Cut(t, "="); ok {
					txt[k] = v
				}
			}
			addrs := make([]string, 0, len(entry.AddrIPv4)+len(entry.AddrIPv6))
			for _, ip := range entry.AddrIPv4 {
				addrs = append(addrs, ip.String())
			}
			for _, ip := range entry.AddrIPv6 {
				// Служебные адреса (link-local) клиенту бесполезны.
				if ip.IsLinkLocalUnicast() {
					continue
				}
				addrs = append(addrs, ip.String())
			}
			found = append(found, Found{
				Instance:  entry.Instance,
				Host:      strings.TrimSuffix(entry.HostName, "."),
				Addresses: addrs,
				Port:      entry.Port,
				TXT:       txt,
			})
		}
	}
}
