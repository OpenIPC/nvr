package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/nvr/backend/internal/watcher"
)

// watchPrompt собирает задание для разбора фразы о задаче наблюдения.
//
// Списки классов и цветов те же, что в поиске по архиву: они записаны
// по-английски в базе. Имя человека и фрагмент номера НЕ приводим к
// справочникам здесь — это делает вызывающий, у которого есть база.
const watchPrompt = `Ты разбираешь просьбу создать задачу наблюдения видеонаблюдения.
Верни ТОЛЬКО JSON без пояснений и без markdown. Поля:
  "person" — имя человека, о котором просят сообщить (например "Катя"); пусто, если не назван;
  "plate" — номер или его фрагмент (например "132" или "А132ВС77"); пусто, если не назван;
  "plate_mode" — "contains", "exact" или "region"; по умолчанию "contains";
  "classes" — классы объектов из списка: person, car, truck, bus, motorcycle, bicycle, cat, dog, bird;
  "colors" — цвета из списка: red, orange, yellow, green, cyan, blue, purple, pink, brown, white, grey, black;
  "camera" — название камеры или место так, как сказал человек ("курятник", "калитка"); пусто, если не названо;
  "once" — true, если просят сообщить только один раз ("один раз", "первый раз").
Правила:
  - если признак не назван, оставь пустую строку или пустой массив;
  - «машина», «авто», «автомобиль» — это car, а если назван номер — только plate;
  - «человек», «мужчина», «женщина», «ребёнок» без имени — classes ["person"];
  - «незнакомец», «чужой» без имени — не выдумывай имя, оставь person пустым;
  - ничего не придумывай сверх списков.
Просьба: `

// ParseWatch разбирает фразу в намерение задачи наблюдения.
//
// Ошибка означает «модель недоступна или ответила не по формату». В этом
// случае вызывающий обязан перейти на разбор по словам, а не отказывать
// человеку: задача про номер или имя разбирается и без модели.
func (c *Client) ParseWatch(ctx context.Context, text string) (*watcher.Intent, error) {
	if c == nil {
		return nil, fmt.Errorf("модель не настроена")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return &watcher.Intent{}, nil
	}

	body, err := json.Marshal(chatRequest{
		Model: c.cfg.Model,
		Messages: []chatMessage{
			{Role: "user", Content: watchPrompt + strconvQuote(text)},
		},
		// Ноль — детерминированный разбор: творчество здесь только вредит.
		Temperature: 0,
		MaxTokens:   256,
	})
	if err != nil {
		return nil, err
	}

	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("модель ответила %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var reply chatResponse
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("некорректный ответ модели: %w", err)
	}
	if reply.Error != nil && reply.Error.Message != "" {
		return nil, fmt.Errorf("модель вернула ошибку: %s", reply.Error.Message)
	}
	if len(reply.Choices) == 0 {
		return nil, fmt.Errorf("модель не вернула ответ")
	}
	return parseWatchContent(reply.Choices[0].Message.Content)
}

// parseWatchContent вытаскивает JSON из ответа модели.
func parseWatchContent(content string) (*watcher.Intent, error) {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("в ответе модели нет JSON")
	}

	var raw struct {
		Person    string   `json:"person"`
		Plate     string   `json:"plate"`
		PlateMode string   `json:"plate_mode"`
		Classes   []string `json:"classes"`
		Colors    []string `json:"colors"`
		Camera    string   `json:"camera"`
		Once      bool     `json:"once"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("не удалось разобрать JSON модели: %w", err)
	}

	return &watcher.Intent{
		Person:        strings.TrimSpace(raw.Person),
		Plate:         strings.TrimSpace(raw.Plate),
		PlateMode:     strings.TrimSpace(raw.PlateMode),
		ObjectClasses: raw.Classes,
		Colors:        raw.Colors,
		Camera:        strings.TrimSpace(raw.Camera),
		Once:          raw.Once,
	}, nil
}
