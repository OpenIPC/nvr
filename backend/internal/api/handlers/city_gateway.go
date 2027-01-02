package handlers

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nvr/backend/internal/api/middleware"
	"github.com/nvr/backend/internal/service"
	"github.com/rs/zerolog/log"
)

// CityGatewayHandler — раздача потоков камер в городские системы (ЕЦХД
// Москвы, ГМЦ Санкт-Петербурга).
//
// Права: состояние читается по праву просмотра камер (cameras.view), правка
// шлюза и состава камер — по праву управления камерами (cameras.manage).
// Доступ к самой камере проверяется guard'ом, как и в остальных её разделах.
type CityGatewayHandler struct {
	svc    *service.CityGatewayService
	access *service.CameraAccessService
}

func NewCityGatewayHandler(svc *service.CityGatewayService) *CityGatewayHandler {
	return &CityGatewayHandler{svc: svc}
}

func (h *CityGatewayHandler) WithAccess(access *service.CameraAccessService) *CityGatewayHandler {
	h.access = access
	return h
}

// State отдаёт настройки шлюза, участвующие камеры и журнал подключений.
//
// GET /api/v1/city-gateway
func (h *CityGatewayHandler) State(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.State(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// Save сохраняет общие настройки шлюза (включён, адрес, белый список, учётка).
//
// PUT /api/v1/city-gateway
func (h *CityGatewayHandler) Save(w http.ResponseWriter, r *http.Request) {
	var req service.CityGatewaySettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректное тело запроса"})
		return
	}
	st, err := h.svc.SaveSettings(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// CameraGet отдаёт состояние участия камеры в городской раздаче.
//
// GET /api/v1/cameras/{id}/city
func (h *CityGatewayHandler) CameraGet(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	st, err := h.svc.CameraState(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// CameraStart включает камеру в городскую раздачу.
//
// POST /api/v1/cameras/{id}/city/start
func (h *CityGatewayHandler) CameraStart(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	var req service.CityCameraRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректное тело запроса"})
		return
	}
	st, err := h.svc.StartCamera(r.Context(), id, req)
	if err != nil {
		// Состояние вместе с причиной: интерфейсу нужно и то, и другое, иначе
		// после отказа в карточке нечего показать.
		if st != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// CameraStop выключает камеру из городской раздачи.
//
// POST /api/v1/cameras/{id}/city/stop
func (h *CityGatewayHandler) CameraStop(w http.ResponseWriter, r *http.Request) {
	id, ok := h.cameraID(w, r)
	if !ok {
		return
	}
	if !h.allows(r, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	st, err := h.svc.StopCamera(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// Authorize — вебхук авторизации шлюза mediaMTX (authHTTPAddress).
//
// Маршрут вне группы входа: шлюз не умеет JWT, он спрашивает разрешение на
// каждое подключение (публикацию и чтение) HTTP-запросом на петлю. Чужой
// запрос сюда не должен выдавать себя за шлюз, поэтому пускаем только с
// петлевого адреса и только без заголовка X-Forwarded-For: за прокси петли
// нет, а middleware.RealIP доверяет этому заголовку.
//
// POST /api/v1/city-gateway/auth
func (h *CityGatewayHandler) Authorize(w http.ResponseWriter, r *http.Request) {
	if !fromLoopback(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	var req service.CityAuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if !h.svc.Authorize(r.Context(), req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "denied"})
		return
	}
	w.WriteHeader(http.StatusOK)
}

// fromLoopback — пришёл ли запрос изнутри самого сервера.
func fromLoopback(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" {
		return false
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (h *CityGatewayHandler) cameraID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return uuid.Nil, false
	}
	return id, true
}

// allows проверяет доступ к камере: раздача в город показывает живой кадр, и
// правило доступа к камерам действует так же, как для просмотра.
func (h *CityGatewayHandler) allows(r *http.Request, id uuid.UUID) bool {
	if h.access == nil {
		log.Error().Msg("проверка доступа к камерам не настроена")
		return false
	}
	return h.access.Allows(r.Context(), middleware.UserFromContext(r.Context()), id)
}
