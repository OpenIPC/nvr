package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestGetUpdatesParsesVoice проверяет разбор обновления с голосовым.
//
// Поля разметки JSON — единственное место, где ошибка не видна при
// компиляции: неверный тег превращается в пустой file_id, и бот молча
// не находит звук. Поэтому проверяем именно разбор ответа.
func TestGetUpdatesParsesVoice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getUpdates") {
			t.Errorf("неожиданный путь: %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.FormValue("offset") != "42" {
			t.Errorf("offset = %q, ожидался 42", r.FormValue("offset"))
		}
		if r.FormValue("timeout") != "7" {
			t.Errorf("timeout = %q, ожидался 7", r.FormValue("timeout"))
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[
			{"update_id":42,"message":{
				"message_id":5,"date":1767000000,
				"chat":{"id":-100123,"type":"group","title":"Смена"},
				"from":{"id":777,"is_bot":false,"first_name":"Иван"},
				"voice":{"file_id":"VOICE1","file_size":1234,"duration":4,"mime_type":"audio/ogg"}
			}},
			{"update_id":43}
		]}`))
	}))
	defer srv.Close()

	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	client, err := NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}

	updates, err := client.GetUpdates(context.Background(), "TOKEN", 42, 7)
	if err != nil {
		t.Fatalf("GetUpdates: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("обновлений %d, ожидалось 2", len(updates))
	}
	if updates[1].Message != nil {
		t.Error("второе обновление без сообщения должно остаться пустым")
	}

	msg := updates[0].Message
	if msg == nil {
		t.Fatal("сообщение не разобрано")
	}
	if msg.Chat.Title != "Смена" || msg.Chat.ID != -100123 {
		t.Errorf("чат разобран неверно: %+v", msg.Chat)
	}
	if msg.From == nil || msg.From.FirstName != "Иван" {
		t.Errorf("автор разобран неверно: %+v", msg.From)
	}
	if msg.Voice == nil || msg.Voice.FileID != "VOICE1" || msg.Voice.Duration != 4 {
		t.Errorf("голосовое разобрано неверно: %+v", msg.Voice)
	}
}

// TestGetFileReturnsPath проверяет, что путь к файлу читается из result.
func TestGetFileReturnsPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getFile") {
			t.Errorf("неожиданный путь: %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.FormValue("file_id") != "VOICE1" {
			t.Errorf("file_id = %q", r.FormValue("file_id"))
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"file_id":"VOICE1","file_path":"voice/file_1.oga"}}`))
	}))
	defer srv.Close()

	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	client, err := NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}

	path, err := client.GetFile(context.Background(), "TOKEN", "VOICE1")
	if err != nil {
		t.Fatalf("GetFile: %v", err)
	}
	if path != "voice/file_1.oga" {
		t.Errorf("путь = %q", path)
	}
}

// TestDownloadFile проверяет скачивание по пути из GetFile.
//
// Адрес файла отличается от адреса методов: там нет /bot<token>/ перед
// именем метода, а токен стоит в пути. Перепутать легко, и ошибка видна
// только на живом Telegram, поэтому проверяем путь в тесте.
func TestDownloadFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file/botTOKEN/voice/file_1.oga" {
			t.Errorf("путь скачивания: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("OggS-data"))
	}))
	defer srv.Close()

	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	client, err := NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}

	data, err := client.DownloadFile(context.Background(), "TOKEN", "voice/file_1.oga")
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	if string(data) != "OggS-data" {
		t.Errorf("содержимое = %q", data)
	}
}

// TestDownloadFileRejectsBadStatus: ошибка Telegram объясняется человеку.
func TestDownloadFileRejectsBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Bad Request: invalid file_id", http.StatusBadRequest)
	}))
	defer srv.Close()

	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	client, err := NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}

	if _, err := client.DownloadFile(context.Background(), "TOKEN", "bad"); err == nil {
		t.Fatal("ожидалась ошибка")
	} else if !strings.Contains(err.Error(), "invalid file_id") {
		t.Errorf("ошибка без причины: %v", err)
	}
}

// TestSendChatAction проверяет метод «печатает».
func TestSendChatAction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendChatAction") {
			t.Errorf("неожиданный путь: %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.FormValue("action") != "typing" {
			t.Errorf("action = %q", r.FormValue("action"))
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()

	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	client, err := NewTelegram("direct", "")
	if err != nil {
		t.Fatalf("клиент: %v", err)
	}
	if err := client.SendChatAction(context.Background(), "TOKEN", "1", ""); err != nil {
		t.Fatalf("SendChatAction: %v", err)
	}
}
