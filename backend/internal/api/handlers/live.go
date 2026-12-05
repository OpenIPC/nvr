package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/jwtauth/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/domain"
	"github.com/nvr/backend/internal/live"
	"github.com/nvr/backend/internal/service"
	"github.com/rs/zerolog/log"
)

// liveKeepAlive — как часто в поток уходит пустая строка-комментарий.
//
// Двадцать секунд: прокси и межсетевые экраны рвут соединение после
// примерно минуты тишины, а тишина в системе с двумя камерами —
// обычное дело. Комментарий `: keep-alive` стандартен для SSE и
// разбирающими сторонами игнорируется.
const liveKeepAlive = 20 * time.Second

// LiveHandler отдаёт поток событий для клиентов.
//
// Поток (Server-Sent Events), а не WebSocket: канал нужен односторонний
// (сервер → клиент), и SSE — это обычный HTTP-ответ, который одинаково
// читают браузер (`EventSource`), настольный клиент (QNetworkReply) и
// мобильное приложение. WebSocket потребовал бы библиотеки на сервере и
// отдельного модуля Qt6WebSockets в поставке клиента — плата за
// двусторонность, которая тревогам не нужна.
//
// Маршрут вынесен вне группы JWT: `EventSource` в браузере не умеет
// передавать заголовок Authorization, поэтому токен приходит параметром
// запроса, и проверку выполняет обработчик. Того же требуют снимки камер
// и подложки планов.
type LiveHandler struct {
	hub       *live.Hub
	tokenAuth *jwtauth.JWTAuth
	users     *service.UserService
	// keys — проверка ключей доступа: поток событий для нативного
	// клиента открывается тем же ключом, что и остальные запросы.
	// Клиент на десктопе живёт неделями, токен входа за это время
	// истечёт.
	keys *service.APIKeyService
	// guard решает, чьи события пользователь имеет право видеть.
	//
	// Права events.view мало: она разрешает смотреть журнал, но не отменяет
	// разграничение доступа к камерам и контроллерам СКУД. Без этой проверки
	// поток отдавал тревоги со ВСЕХ камер любому, кому разрешён журнал —
	// и «скрытая» камера всплывала названием в событии.
	guard *AccessGuard
	// tracks — последние рамки кадра по камерам. nil допустим: тогда
	// поток рамок отвечает «недоступно», а просмотр живёт без наложения.
	tracks *live.TrackStore
}

// WithAPIKeys подключает проверку ключей доступа в потоке событий.
func (h *LiveHandler) WithAPIKeys(keys *service.APIKeyService) *LiveHandler {
	h.keys = keys
	return h
}

func NewLiveHandler(hub *live.Hub, tokenAuth *jwtauth.JWTAuth, users *service.UserService) *LiveHandler {
	return &LiveHandler{hub: hub, tokenAuth: tokenAuth, users: users}
}

// WithGuard подключает проверку доступа к камерам и контроллерам СКУД.
func (h *LiveHandler) WithGuard(guard *AccessGuard) *LiveHandler {
	h.guard = guard
	return h
}

// WithTracks подключает хранилище живых рамок кадра.
func (h *LiveHandler) WithTracks(store *live.TrackStore) *LiveHandler {
	h.tracks = store
	return h
}

// Stream отдаёт поток событий.
func (h *LiveHandler) Stream(w http.ResponseWriter, r *http.Request) {
	if h.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "поток событий недоступен",
		})
		return
	}

	user, ok := h.authorize(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "требуется авторизация"})
		return
	}
	// События — это тревоги и проходы: то же право, что и у журнала событий.
	// Проверяем на сервере, а не скрытием кнопки: поток отдаёт данные
	// о людях и объектах, и «нельзя посмотреть» должно означать отказ,
	// а не отсутствие кнопки.
	if !user.HasPermission(domain.PermEventsView) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "недостаточно прав: " + domain.PermEventsView,
		})
		return
	}

	// Данные выталкиваем через ResponseController, а не приведением типа
	// к http.Flusher: обёртки middleware (логгер запросов) скрывают
	// возможности настоящего ответа, и прямое приведение давало отказ
	// «сервер не умеет отдавать поток» на вполне обычном ответе.
	controller := http.NewResponseController(w)

	// Снимаем срок записи для этого ответа. У сервера WriteTimeout 30 секунд
	// — защита от зависших запросов, — но поток событий живёт часами и
	// обрывался бы каждые полминуты; в журнале клиента это выглядело как
	// постоянные «Соединение закрыто», а тревоги приходили только между
	// переподключениями.
	if err := controller.SetWriteDeadline(time.Time{}); err != nil {
		// Не отказ: если снять срок не удалось (старая обёртка без Unwrap),
		// поток всё равно работает — просто будет переподключаться.
		log.Warn().Err(err).Msg("поток событий: не удалось снять срок записи")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// nginx по умолчанию копит ответ в буфере: без этого заголовка
	// события пришли бы пачкой, когда буфер заполнится, а не сразу.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Первое событие — готовность канала. Клиент по нему отличает «поток
	// открылся» от «соединение установлено, но данных нет».
	fmt.Fprint(w, "event: ready\ndata: {}\n\n")
	if err := controller.Flush(); err != nil {
		// Сервер без поддержки выталкивания (или обёртка без Unwrap):
		// поток работал бы только закрытием соединения.
		log.Warn().Err(err).Msg("поток событий: ответ не поддерживает выталкивание")
		return
	}

	sub := h.hub.Subscribe()
	// Фильтр ставится до первого Publish для этого подписчика: подписка
	// только что создана и ещё не читалась.
	sub.WithFilter(h.eventVisible(r, user))
	defer func() {
		sub.Close()
		// Подписчик, у которого накопились пропуски, означает медленную
		// связь: по этой записи видно, чей канал не тянет поток.
		if dropped := sub.Dropped(); dropped > 0 {
			fmt.Fprintf(w, ": dropped %d\n\n", dropped)
		}
	}()

	ticker := time.NewTicker(liveKeepAlive)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			// Клиент закрыл окно или оборвал связь: выходим, иначе подписка
			// осталась бы в хабе и копила события в никуда.
			return
		case <-ticker.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			// Часы сервера: клиенты (стена) выравнивают по ним OSD даже в
			// тишине, когда событий нет. Двадцать секунд — та же частота,
			// что и у комментария: отдельный таймер не нужен.
			fmt.Fprintf(w, "event: clock\ndata: {\"time\":%q}\n\n",
				time.Now().In(localZone()).Format(time.RFC3339))
			controller.Flush()
		case ev, ok := <-sub.Events():
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				// Событие, которое не удалось сериализовать, не должно
				// рвать поток: остальные события полезнее.
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
			controller.Flush()
		}
	}
}

// authorize проверяет токен и загружает пользователя вместе с правами.
//
// Права берутся из базы (с тем же коротким кешем, что у middleware), а не
// из токена: поток живёт часами, и отзыв права должен прекращать поток,
// а не ждать истечения токена.
func (h *LiveHandler) authorize(r *http.Request) (*domain.User, bool) {
	tokenStr := r.URL.Query().Get("token")
	if tokenStr == "" {
		tokenStr = r.URL.Query().Get("jwt")
	}
	if tokenStr == "" {
		// Настольный клиент и мобильное приложение могут передать токен
		// заголовком: они, в отличие от браузера, это умеют.
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			tokenStr = strings.TrimPrefix(auth, "Bearer ")
		}
	}
	if tokenStr == "" {
		return nil, false
	}
	// Ключ доступа: владелец и права те же, что у токена сессии,
	// поэтому отдельной ветки в правилах доступа не нужно.
	if service.IsAPIKey(tokenStr) {
		return h.keys.UserByToken(r.Context(), tokenStr)
	}
	if h.tokenAuth == nil || h.users == nil {
		return nil, false
	}

	token, err := jwtauth.VerifyToken(h.tokenAuth, tokenStr)
	if err != nil || token == nil {
		return nil, false
	}

	rawID, _ := token.PrivateClaims()["user_id"].(string)
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, false
	}

	user, err := h.users.GetCachedByID(r.Context(), id)
	if err != nil {
		return nil, false
	}
	return user, true
}

// eventVisible возвращает фильтр событий для подписчика.
//
// Права берутся один раз на соединение: поток живёт часами, и запрос к
// базе на каждое событие был бы лишним. Отзыв доступа подействует при
// следующем переподключении (клиенты переподключаются сами), а отзыв
// права events.view прекращает поток проверкой в Stream при реконнекте.
//
// Событие без камеры (проход СКУД без камеры) фильтруется по контроллеру:
// иначе журнал СКУД протекал бы через поток в обход своего разграничения.
func (h *LiveHandler) eventVisible(r *http.Request, user *domain.User) func(live.Event) bool {
	// Администратор видит всё: у него полный доступ и к камерам, и к СКУД.
	if user != nil && user.Role == domain.RoleAdmin {
		return nil
	}

	camAll, camIDs := h.guard.AllowedCameraIDs(r)
	acamAll, acamIDs := h.guard.AllowedACSControllerIDs(r)

	allowedCameras := make(map[string]struct{}, len(camIDs))
	for _, id := range camIDs {
		allowedCameras[id.String()] = struct{}{}
	}
	allowedControllers := make(map[string]struct{}, len(acamIDs))
	for _, id := range acamIDs {
		allowedControllers[id.String()] = struct{}{}
	}

	return func(ev live.Event) bool {
		if ev.CameraID != "" {
			if camAll {
				return true
			}
			_, ok := allowedCameras[ev.CameraID]
			return ok
		}
		if ev.ControllerID != "" {
			if acamAll {
				return true
			}
			_, ok := allowedControllers[ev.ControllerID]
			return ok
		}
		// Событие без камеры и без контроллера (состояние сервера) не
		// относится к чужим данным — показываем.
		return true
	}
}

// Publish отправляет событие в поток.
//
// Метод у обработчика, а не отдельная зависимость у источников: части
// сервера, порождающие события (детекции, СКУД, состояние каналов),
// получают один интерфейс с одним методом, и им не нужно знать, как
// событие доставляется.
func (h *LiveHandler) Publish(ev live.Event) {
	if h.hub == nil {
		return
	}
	h.hub.Publish(ev)
}

// tracksPoll — как часто поток проверяет, не появились ли новые рамки.
//
// Сто пятьдесят миллисекунд: кадры детекции приходят реже (четыре раза в
// секунду), и опрос чаще просто будил бы горутину впустую. При этом
// задержка на экране остаётся незаметной — объект движется плавно за счёт
// самого видео, а рамка «догоняет» его в пределах одного кадра.
const tracksPoll = 150 * time.Millisecond

// tracksStale — через сколько набор рамок считается устаревшим.
//
// Кадры детекции идут непрерывно, пока в поле зрения кто-то есть. Если
// рамок нет полторы секунды, объект ушёл, и рамку надо погасить: держать
// её до следующего события значило бы показывать призрак.
const tracksStale = 1500 * time.Millisecond

// Tracks отдаёт поток живых рамок кадра.
//
// GET /api/v1/cameras/{id}/tracks?token=...
//
// Зачем отдельный поток, а не поля в событиях. События пишутся эпизодами:
// одно на появление объекта. Наложение поверх видео по событиям показывало
// рамку один раз за весь проход человека через кадр — то есть почти никогда,
// а если показывало, то с задержкой на сохранение события. Детектор знает
// рамки каждого кадра, и здесь они отдаются без записи в базу.
//
// Транспорт тот же SSE, что у потока событий: односторонний канал, обычный
// HTTP-ответ, читается браузером, клиентом и телефоном без библиотек.
func (h *LiveHandler) Tracks(w http.ResponseWriter, r *http.Request) {
	if h.tracks == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "поток рамок недоступен",
		})
		return
	}

	cameraID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera id"})
		return
	}

	if _, ok := h.authorize(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "требуется авторизация"})
		return
	}
	// Рамки — это картинка с камеры: тот же доступ, что и на просмотр.
	if !h.guard.Allows(r, cameraID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "нет доступа к камере"})
		return
	}

	controller := http.NewResponseController(w)
	// Поток живёт, пока открыт просмотр, — срок записи снимаем, иначе
	// соединение рвалось бы каждые полминуты.
	if err := controller.SetWriteDeadline(time.Time{}); err != nil {
		log.Warn().Err(err).Msg("поток рамок: не удалось снять срок записи")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// nginx копит ответ в буфере: без этого заголовка рамки пришли бы
	// пачкой через несколько секунд, то есть с той же задержкой, от которой
	// мы уходим.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flush := func() {
		if err := controller.Flush(); err != nil {
			log.Debug().Err(err).Msg("поток рамок: не удалось отправить")
		}
	}

	key := cameraID.String()
	lastVersion := uint64(0)
	cleared := true
	poll := time.NewTicker(tracksPoll)
	defer poll.Stop()
	keepAlive := time.NewTicker(liveKeepAlive)
	defer keepAlive.Stop()

	// Сразу отдаём то, что уже есть: иначе первый кадр пришёл бы через
	// полторы секунды молчания, и это выглядело бы как «рамки не работают».
	if snapshot, ok := h.tracks.Get(key); ok {
		if data, err := json.Marshal(snapshot); err == nil {
			fmt.Fprintf(w, "event: tracks\ndata: %s\n\n", data)
			lastVersion = snapshot.Version
			cleared = false
			flush()
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flush()
		case <-poll.C:
			snapshot, ok := h.tracks.Get(key)
			if !ok {
				continue
			}
			if snapshot.Version == lastVersion {
				// Новых рамок нет. Если последние устарели — гасим их один раз.
				if !cleared && time.Since(snapshot.Time) > tracksStale {
					stale := live.TracksSnapshot{
						CameraID: key, Time: time.Now(),
						FrameW: snapshot.FrameW, FrameH: snapshot.FrameH,
						Boxes: []live.TrackBox{},
					}
					if data, err := json.Marshal(stale); err == nil {
						fmt.Fprintf(w, "event: tracks\ndata: %s\n\n", data)
						cleared = true
						flush()
					}
				}
				continue
			}
			lastVersion = snapshot.Version
			cleared = false
			if data, err := json.Marshal(snapshot); err == nil {
				fmt.Fprintf(w, "event: tracks\ndata: %s\n\n", data)
				flush()
			}
		}
	}
}
