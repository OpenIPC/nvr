package main

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/nvr/backend/internal/repository/postgres"
)

// vehicleAttributePolicyAdapter сообщает подписчику, принимать ли атрибуты
// машины из событий о номерах.
//
// Отдельный адаптер, а не прямая зависимость от репозитория: пакет nats не
// должен знать про таблицу настроек, ему достаточно ответа «да/нет и с каким
// порогом».
//
// Значение кэшируется на минуту. Событие с номером приходит на каждую машину,
// проехавшую мимо камеры, и читать настройки из базы на каждое — лишняя
// нагрузка. Минута — компромисс: выключатель в интерфейсе начинает
// действовать достаточно быстро, а запросов почти нет.
type vehicleAttributePolicyAdapter struct {
	repo *postgres.RecognitionRepo

	mu            sync.Mutex
	at            time.Time
	enabled       bool
	minConfidence float64
}

// newVehicleAttributePolicyAdapter создаёт адаптер с состоянием «принимаем».
//
// Начальное значение именно такое: до первого чтения настроек сервер не
// знает ничего, и терять данные из-за собственного старта незачем.
func newVehicleAttributePolicyAdapter(repo *postgres.RecognitionRepo) *vehicleAttributePolicyAdapter {
	return &vehicleAttributePolicyAdapter{repo: repo, enabled: true}
}

// VehicleAttributes возвращает (принимать, минимальная уверенность).
func (a *vehicleAttributePolicyAdapter) VehicleAttributes(ctx context.Context) (bool, float64) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.at.IsZero() && time.Since(a.at) < time.Minute {
		return a.enabled, a.minConfidence
	}

	if a.repo == nil {
		return a.enabled, a.minConfidence
	}

	settings, err := a.repo.GetRecognitionSettings(ctx)
	if err != nil {
		// Сбой чтения не выключает приём: потерять атрибуты из-за того, что
		// база моргнула, хуже, чем показать их. Кэш не обновляем — следующее
		// событие попробует прочитать настройки снова.
		log.Warn().Err(err).Msg("не удалось прочитать настройки атрибутов машины")
		return a.enabled, a.minConfidence
	}

	a.enabled = settings.Plates.VehicleAttributes
	a.minConfidence = settings.Plates.VehicleMinConfidence
	a.at = time.Now()
	return a.enabled, a.minConfidence
}
