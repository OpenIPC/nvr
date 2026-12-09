package mqtt

import (
	"encoding/json"

	"github.com/rs/zerolog/log"
)

// ReviewData повторяет вложенный объект data из сообщения reviews Frigate.
type ReviewData struct {
	Detections []string `json:"detections"`
	Objects    []string `json:"objects"`
	SubLabels  []string `json:"sub_labels"`
	Zones      []string `json:"zones"`
	Audio      []string `json:"audio"`
}

// ReviewState — review-элемент в формате Frigate.
//
// У NVR нет отдельной сущности «review»: это понятие Frigate вокруг
// события для центра уведомлений. Один review на событие даёт потребителю
// привычный поток new/update/end, не заводя новую модель в NVR.
type ReviewState struct {
	ID        string     `json:"id"`
	Camera    string     `json:"camera"`
	StartTime float64    `json:"start_time"`
	EndTime   *float64   `json:"end_time"`
	Severity  string     `json:"severity"`
	ThumbPath *string    `json:"thumb_path"`
	Data      ReviewData `json:"data"`
}

// ReviewMessage — конверт nvr/reviews.
type ReviewMessage struct {
	Type   string      `json:"type"`
	Before ReviewState `json:"before"`
	After  ReviewState `json:"after"`
}

// newReviewState собирает review по событию.
//
// Тревогой (alert) считается то, что заслуживает внимания человека: объект,
// узнанный по лицу или номеру, и пересечение линии. Остальное — detection,
// как и в Frigate.
func newReviewState(rec *activeEvent, matchedName string) ReviewState {
	severity := "detection"
	switch rec.trigger {
	case "face", "plate", "line":
		severity = "alert"
	}
	if matchedName != "" {
		severity = "alert"
	}
	data := ReviewData{
		Detections: []string{rec.state.ID},
		Objects:    []string{rec.state.Label},
		SubLabels:  []string{},
		Zones:      []string{},
		Audio:      []string{},
	}
	if matchedName != "" {
		data.SubLabels = []string{matchedName}
	}
	return ReviewState{
		ID:        "review-" + rec.state.ID,
		Camera:    rec.state.Camera,
		StartTime: rec.state.StartTime,
		Severity:  severity,
		Data:      data,
	}
}

// publishReview отправляет конверт nvr/reviews.
func (b *Bridge) publishReview(kind string, before, after ReviewState) {
	if kind == "new" {
		before = after
	}
	payload, err := json.Marshal(ReviewMessage{Type: kind, Before: before, After: after})
	if err != nil {
		log.Warn().Err(err).Msg("mqtt: review не собран")
		return
	}
	b.pub.Publish(b.topics.Reviews(), payload, false)
}
