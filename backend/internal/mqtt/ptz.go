package mqtt

import (
	"context"
	"strings"

	"github.com/rs/zerolog/log"
)

// ptzSpeed — скорость непрерывного движения. 0.8 из диапазона -1..1:
// максимальная скорость у части камер даёт рывок, а нужна управляемость.
const ptzSpeed = 0.8

// ptzMoveSafetyMs — предел непрерывного движения без STOP.
//
// Ноль сервис камер трактует как минимальный шаг в 100 мс и сам останавливает
// камеру. Поэтому движению задаётся заведомо большое время: STOP обычно
// приходит раньше, а страховка не даст камере крутиться вечно, если команду
// остановки потеряли.
const ptzMoveSafetyMs = 30000

// handlePTZ выполняет команду поворотной камеры.
//
// Формат команд повторяет Frigate: preset_<имя>, MOVE_<направление>,
// ZOOM_<направление>, STOP. Имя пресета переводится в токен через список
// камеры: токены у ONVIF произвольные, и угадывать их нельзя.
func (b *Bridge) handlePTZ(slug string, payload []byte) {
	if !b.opts.ControlEnabled || b.deps.Control == nil {
		return
	}
	cameraID, ok := b.cameraBySlug(slug)
	if !ok {
		return
	}
	cmd := strings.TrimSpace(string(payload))
	ctx := context.Background()

	switch {
	case strings.HasPrefix(cmd, "preset_"):
		name := strings.TrimPrefix(cmd, "preset_")
		presets, err := b.deps.Control.PTZPresets(ctx, cameraID)
		if err != nil {
			log.Warn().Err(err).Str("camera", slug).Msg("mqtt: пресеты PTZ недоступны")
			return
		}
		for _, p := range presets {
			if p.Name == name {
				if err := b.deps.Control.PTZGotoPreset(ctx, cameraID, p.Token); err != nil {
					log.Warn().Err(err).Msg("mqtt: переход к пресету не удался")
				}
				return
			}
		}
		log.Warn().Str("preset", name).Msg("mqtt: пресет PTZ не найден")
	case cmd == "STOP":
		if err := b.deps.Control.PTZStop(ctx, cameraID); err != nil {
			log.Warn().Err(err).Msg("mqtt: остановка PTZ не удалась")
		}
	case strings.HasPrefix(cmd, "MOVE_"):
		pan, tilt, ok := ptzDirection(cmd)
		if !ok {
			log.Warn().Str("command", cmd).Msg("mqtt: неизвестная команда движения PTZ")
			return
		}
		if err := b.deps.Control.PTZMove(ctx, cameraID, pan, tilt, 0, ptzMoveSafetyMs); err != nil {
			log.Warn().Err(err).Msg("mqtt: движение PTZ не удалось")
		}
	case strings.HasPrefix(cmd, "ZOOM_"):
		var zoom float64
		switch cmd {
		case "ZOOM_IN":
			zoom = ptzSpeed
		case "ZOOM_OUT":
			zoom = -ptzSpeed
		default:
			log.Warn().Str("command", cmd).Msg("mqtt: неизвестная команда зума PTZ")
			return
		}
		if err := b.deps.Control.PTZMove(ctx, cameraID, 0, 0, zoom, ptzMoveSafetyMs); err != nil {
			log.Warn().Err(err).Msg("mqtt: зум PTZ не удался")
		}
	}
}

// ptzDirection переводит MOVE_<dir> в скорости по осям.
//
// Только точные значения: незнакомая строка не должна превращаться
// в движение нулевой скорости или зум наугад.
func ptzDirection(cmd string) (pan, tilt float64, ok bool) {
	switch cmd {
	case "MOVE_LEFT":
		return -ptzSpeed, 0, true
	case "MOVE_RIGHT":
		return ptzSpeed, 0, true
	case "MOVE_UP":
		return 0, ptzSpeed, true
	case "MOVE_DOWN":
		return 0, -ptzSpeed, true
	}
	return 0, 0, false
}
