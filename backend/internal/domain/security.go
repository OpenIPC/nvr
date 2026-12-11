package domain

import (
	"time"

	"github.com/google/uuid"
)

// Охрана: зоны, режимы и текущее состояние.
//
// Почему код режима, а не только id. Режимы бывают системные (disarmed,
// perimeter, full) и пользовательские. Системные проверяются в подсистемах
// по коду — так код не зависит от того, какие строки оказались в базе, а
// переименование режима в интерфейсе не ломает проверки.

// Системные коды режимов.
const (
	// SecurityModeDisarmed — охрана выключена.
	SecurityModeDisarmed = "disarmed"
	// SecurityModePerimeter — охраняются только зоны с признаком perimeter.
	SecurityModePerimeter = "perimeter"
	// SecurityModeFull — охраняются все зоны режима.
	SecurityModeFull = "full"
)

// Уровни реакции режима.
const (
	// SecurityLevelSilent — событие пишется в архив, уведомлений нет.
	SecurityLevelSilent = "silent"
	// SecurityLevelNotify — плюс уведомления (push, Telegram, MQTT).
	SecurityLevelNotify = "notify"
	// SecurityLevelAlarm — плюс озвучка и требование подтверждения.
	SecurityLevelAlarm = "alarm"
)

// SecurityZone — именованный набор камер и дверей СКУД.
type SecurityZone struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Perimeter — зона считается периметром: в режиме perimeter охраняются
	// только такие зоны.
	Perimeter   bool        `json:"perimeter"`
	Description string      `json:"description"`
	CameraIDs   []uuid.UUID `json:"camera_ids"`
	// ControllerIDs — двери СКУД, входящие в зону.
	ControllerIDs []uuid.UUID `json:"controller_ids"`
	Active        bool        `json:"active"`
	CreatedAt     time.Time   `json:"created_at"`
}

// SecurityMode — режим охраны.
type SecurityMode struct {
	ID      uuid.UUID   `json:"id"`
	Code    string      `json:"code"`
	Name    string      `json:"name"`
	ZoneIDs []uuid.UUID `json:"zone_ids"`
	// Sources — какие источники событий относятся к этому режиму:
	// detection, acs, external.
	Sources []string `json:"sources"`
	Level   string   `json:"level"`
	// System — режим встроен: его нельзя удалить и нельзя поменять код.
	System    bool      `json:"system"`
	CreatedAt time.Time `json:"created_at"`
}

// SecurityState — текущее состояние охраны.
type SecurityState struct {
	ModeCode  string    `json:"mode_code"`
	ChangedAt time.Time `json:"changed_at"`
	// ChangedBy — кто переключил: user:<id>, schedule, mqtt, ha.
	ChangedBy string `json:"changed_by"`
	Reason    string `json:"reason"`
}

// SecurityModeLog — запись журнала переключений.
type SecurityModeLog struct {
	ID        int64     `json:"id"`
	ModeCode  string    `json:"mode_code"`
	Previous  string    `json:"previous"`
	ChangedBy string    `json:"changed_by"`
	Reason    string    `json:"reason"`
	ChangedAt time.Time `json:"changed_at"`
}

// SecurityOverview — всё, что нужно странице «Охрана».
type SecurityOverview struct {
	State SecurityState  `json:"state"`
	Modes []SecurityMode `json:"modes"`
	// Zones — только активные: выключенная зона не участвует в охране,
	// но остаётся в базе, чтобы её можно было вернуть.
	Zones []SecurityZone `json:"zones"`
	// ArmedCameraIDs — камеры, которые сейчас под охраной. Готовый список,
	// чтобы интерфейс не повторял ту же логику, что и сервер.
	ArmedCameraIDs []uuid.UUID `json:"armed_camera_ids"`
}

// SecurityZoneRequest — создание и правка зоны.
type SecurityZoneRequest struct {
	Name          string      `json:"name"`
	Perimeter     *bool       `json:"perimeter,omitempty"`
	Description   string      `json:"description"`
	CameraIDs     []uuid.UUID `json:"camera_ids"`
	ControllerIDs []uuid.UUID `json:"controller_ids"`
	Active        *bool       `json:"active,omitempty"`
}

// SecurityModeRequest — создание и правка пользовательского режима.
//
// Code не принимается: он генерируется на сервере из названия и не меняется —
// на него могут ссылаться правила и автоматизации.
type SecurityModeRequest struct {
	Name    string      `json:"name"`
	ZoneIDs []uuid.UUID `json:"zone_ids"`
	Sources []string    `json:"sources"`
	Level   string      `json:"level"`
}

// SecuritySwitchRequest — переключение режима.
type SecuritySwitchRequest struct {
	// Mode — код режима (disarmed, perimeter, full или код пресета).
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
}
