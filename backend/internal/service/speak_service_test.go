package service

import (
	"testing"

	"github.com/google/uuid"
)

func TestRenderSpeakText(t *testing.T) {
	cases := []struct {
		name string
		tpl  string
		vars map[string]string
		want string
	}{
		{
			name: "подставляет название камеры",
			tpl:  "Внимание, камера {camera}",
			vars: map[string]string{"camera": "Кухня"},
			want: "Внимание, камера Кухня",
		},
		{
			name: "неизвестная подстановка убирается, а не остаётся в речи",
			tpl:  "Прошёл {object} у {camera}",
			vars: map[string]string{"camera": "Ворота"},
			want: "Прошёл у Ворота",
		},
		{
			name: "пустая подстановка не оставляет двойных пробелов",
			tpl:  "Внимание,  камера  {camera}",
			vars: map[string]string{"camera": ""},
			want: "Внимание, камера",
		},
		{
			name: "пустой шаблон — пустая фраза",
			tpl:  "",
			vars: map[string]string{"camera": "Кухня"},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RenderSpeakText(tc.tpl, tc.vars); got != tc.want {
				t.Fatalf("RenderSpeakText(%q) = %q, ожидалось %q", tc.tpl, got, tc.want)
			}
		})
	}
}

func TestSpeakQueueLimits(t *testing.T) {
	// Сервис без синтеза и без звука: проверяем только отказы, которые
	// должен вернуть HTTP до постановки в очередь. Ошибка «нет динамика»
	// здесь важнее прочих: по ней интерфейс прячет кнопку.
	svc := NewSpeakService(nil, nil)
	if svc.Available() {
		t.Fatal("без синтеза озвучка не должна считаться доступной")
	}
	if _, err := svc.Speak(t.Context(), uuid.Nil, "проверка", ""); err == nil {
		t.Fatal("ожидалась ошибка: синтез не настроен")
	}
}
