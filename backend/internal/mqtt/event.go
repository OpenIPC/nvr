package mqtt

import (
	"time"

	"github.com/nvr/backend/internal/nats"
)

// SnapshotInfo повторяет вложенный объект snapshot из сообщения Frigate.
// Поля заполняются тем, что у нас есть: рамка, площадь и уверенность.
type SnapshotInfo struct {
	FrameTime  float64   `json:"frame_time"`
	Box        []float64 `json:"box"`
	Area       float64   `json:"area"`
	Region     []float64 `json:"region"`
	Score      float64   `json:"score"`
	Attributes []any     `json:"attributes"`
}

// EventState — состояние события в формате Frigate.
//
// Поля названы так же, как у Frigate, даже когда NVR их не заполняет:
// потребитель, написанный под Frigate, обращается к ключам, а не к нашему
// набору данных, и отсутствующий ключ ломал бы его. Незаполненные поля
// честно пустые (null/0/[]), а не выдуманные.
type EventState struct {
	ID        string        `json:"id"`
	Camera    string        `json:"camera"`
	CameraID  string        `json:"camera_id"`
	FrameTime float64       `json:"frame_time"`
	Snapshot  *SnapshotInfo `json:"snapshot"`
	Label     string        `json:"label"`
	// SubLabel у Frigate — либо строка, либо [имя, оценка]. У нашего
	// справочника оценки нет, поэтому строка: [имя, 0] потребитель
	// отфильтровал бы по порогу.
	SubLabel                    any            `json:"sub_label"`
	TopScore                    float64        `json:"top_score"`
	FalsePositive               bool           `json:"false_positive"`
	StartTime                   float64        `json:"start_time"`
	EndTime                     *float64       `json:"end_time"`
	Score                       float64        `json:"score"`
	Box                         []float64      `json:"box"`
	Area                        float64        `json:"area"`
	Ratio                       float64        `json:"ratio"`
	Region                      []float64      `json:"region"`
	CurrentZones                []string       `json:"current_zones"`
	EnteredZones                []string       `json:"entered_zones"`
	Thumbnail                   *string        `json:"thumbnail"`
	HasSnapshot                 bool           `json:"has_snapshot"`
	HasClip                     bool           `json:"has_clip"`
	Active                      bool           `json:"active"`
	Stationary                  bool           `json:"stationary"`
	MotionlessCount             int            `json:"motionless_count"`
	PositionChanges             int            `json:"position_changes"`
	Attributes                  map[string]any `json:"attributes"`
	CurrentAttributes           []any          `json:"current_attributes"`
	RecognizedLicensePlate      *string        `json:"recognized_license_plate"`
	RecognizedLicensePlateScore *float64       `json:"recognized_license_plate_score"`
}

// EventMessage — конверт сообщения nvr/events, как у Frigate.
type EventMessage struct {
	Type   string     `json:"type"` // new, update, end
	Before EventState `json:"before"`
	After  EventState `json:"after"`
}

// NewEventMessage собирает конверт события.
//
// Для new before повторяет after: у Frigate первое сообщение тоже содержит
// оба объекта, и потребители читают after, не проверяя тип. Для остальных
// before — предыдущее опубликованное состояние.
func NewEventMessage(kind string, prev, next EventState) EventMessage {
	before := prev
	if kind == "new" {
		before = next
	}
	return EventMessage{Type: kind, Before: before, After: next}
}

// EventFromDetection переводит сохранённое событие NVR в состояние Frigate.
func EventFromDetection(ev nats.MQTTDetectionEvent, slug string) EventState {
	box, area := eventBox(ev.BBox)
	ratio := 0.0
	if box[2]-box[0] > 0 && box[3]-box[1] > 0 {
		ratio = (box[2] - box[0]) / (box[3] - box[1])
	}
	ts := unixSeconds(ev.Time)

	var subLabel any
	// Источник совпадения виден по главному триггеру: MatchType говорит
	// только «известный/заблокированный», а не «лицо это или номер».
	if ev.TriggerType == "face" && ev.MatchedName != "" {
		subLabel = ev.MatchedName
	}
	var plate *string
	if ev.PlateText != "" {
		p := ev.PlateText
		plate = &p
	}

	return EventState{
		ID:        ev.ID.String(),
		Camera:    slug,
		CameraID:  ev.CameraID.String(),
		FrameTime: ts,
		Snapshot: &SnapshotInfo{
			FrameTime: ts, Box: box, Area: area, Region: box,
			Score: ev.Confidence, Attributes: []any{},
		},
		Label:                       ev.ObjectClass,
		SubLabel:                    subLabel,
		TopScore:                    ev.Confidence,
		StartTime:                   ts,
		Score:                       ev.Confidence,
		Box:                         box,
		Area:                        area,
		Ratio:                       ratio,
		Region:                      box,
		CurrentZones:                []string{},
		EnteredZones:                []string{},
		HasSnapshot:                 len(ev.Snapshot) > 0,
		Active:                      true,
		Attributes:                  map[string]any{},
		CurrentAttributes:           []any{},
		RecognizedLicensePlate:      plate,
		RecognizedLicensePlateScore: nil,
	}
}

// eventBox переводит нашу рамку {x,y,w,h} в формат Frigate [x1,y1,x2,y2].
//
// Формат проверен по их документации: area = (x2-x1)*(y2-y1) для их же
// примера, то есть box у Frigate именно углы, а не ширина с высотой.
func eventBox(bbox map[string]float64) ([]float64, float64) {
	x, y := bbox["x"], bbox["y"]
	w, h := bbox["w"], bbox["h"]
	box := []float64{x, y, x + w, y + h}
	return box, w * h
}

// unixSeconds повторяет формат времени Frigate: секунды с долями.
func unixSeconds(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}
