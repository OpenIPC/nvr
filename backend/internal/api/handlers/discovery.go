package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/nvr/backend/internal/discovery"
)

// DiscoveryHandler — объявление сервера в локальной сети.
//
// Отдаёт состояние объявления и умеет искать серверы в сети. Второе — не
// украшение: администратор, у которого клиент «не находит сервер», должен
// проверить, видно ли объявление хотя бы с самого сервера. Если сервер не
// видит себя, проблема в сети (multicast закрыт), а не в клиенте.
type DiscoveryHandler struct {
	svc *discovery.Service
}

func NewDiscoveryHandler(svc *discovery.Service) *DiscoveryHandler {
	return &DiscoveryHandler{svc: svc}
}

// Get — состояние объявления.
func (h *DiscoveryHandler) Get(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		writeJSON(w, http.StatusOK, discovery.Status{
			Enabled: false,
			Error:   "обнаружение в сети отключено на этом сервере",
		})
		return
	}
	writeJSON(w, http.StatusOK, h.svc.Status())
}

// probeTimeout — сколько слушать сеть при проверке.
//
// Три секунды: mDNS отвечает за доли секунды, но первый запрос после
// старта может подождать, пока поднимется сокет. Дольше держать
// администратора перед спиннером незачем.
const probeTimeout = 3 * time.Second

// Probe — поиск серверов в сети.
//
// Найденные адреса полезны и клиенту: если объявление поднялось, но
// клиент не ищет, адрес из ответа можно ввести руками.
func (h *DiscoveryHandler) Probe(w http.ResponseWriter, r *http.Request) {
	found, err := discovery.Probe(context.Background(), probeTimeout)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"servers": []discovery.Found{},
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"servers": found,
		"error":   nil,
	})
}
