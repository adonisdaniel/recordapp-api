package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

func sampleOccurrence() *domain.Occurrence {
	return &domain.Occurrence{
		ID:               "occ-123",
		PlanID:           "plan-1",
		PlanTitle:        "Tomar <pastilla>",
		PlanDescription:  "Con comida & agua",
		PlanTimezone:     "America/Caracas",
		PlanDurationDays: 5,
		MaxNudges:        3,
		Category:         domain.CategoryRef{ID: "cat", Name: "Salud"},
		LocalDate:        "2026-12-17",
		LocalTime:        "09:00",
		ScheduledAt:      "2026-12-17T13:00:00Z",
		Status:           domain.OccurrencePending,
	}
}

func TestTelegramChannelSendsReminderWithButton(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTEST_TOKEN/sendMessage" {
			t.Errorf("ruta inesperada: %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("payload inválido: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42,"chat":{"id":900000001,"type":"private"}}}`))
	}))
	defer server.Close()

	channel := NewTelegramChannel(telegram.NewClient("TEST_TOKEN", server.URL), "https://app.example.com")
	messageID, err := channel.SendReminder(context.Background(), "900000001", Reminder{
		Occurrence: sampleOccurrence(),
		AttemptNo:  1,
		AppURL:     "https://app.example.com",
	})
	if err != nil {
		t.Fatalf("envío inesperado: %v", err)
	}
	if messageID != "42" {
		t.Fatalf("message id inesperado: %s", messageID)
	}
	if received["chat_id"].(float64) != 900000001 {
		t.Fatalf("chat_id inesperado: %v", received["chat_id"])
	}
	text, _ := received["text"].(string)
	for _, part := range []string{"Tomar &lt;pastilla&gt;", "Con comida &amp; agua", "Reaviso 1 de 3", "17 dic 2026, 09:00"} {
		if !strings.Contains(text, part) {
			t.Fatalf("el texto no contiene %q:\n%s", part, text)
		}
	}
	markup, ok := received["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("falta reply_markup: %v", received)
	}
	rows := markup["inline_keyboard"].([]any)
	firstRow := rows[0].([]any)
	button := firstRow[0].(map[string]any)
	if button["callback_data"] != "done:occ-123" {
		t.Fatalf("callback_data inesperado: %v", button)
	}
	if len(rows) != 2 {
		t.Fatalf("se esperaban dos filas de botones, got %d", len(rows))
	}
}

func TestTelegramChannelClassifiesErrors(t *testing.T) {
	occurrence := sampleOccurrence()
	chatID := "900000001"

	t.Run("429", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":7}}`))
		}))
		defer server.Close()
		channel := NewTelegramChannel(telegram.NewClient("TEST_TOKEN", server.URL), "")
		_, err := channel.SendReminder(context.Background(), chatID, Reminder{Occurrence: occurrence})
		var sendErr *SendError
		if !errors.As(err, &sendErr) || sendErr.Permanent || sendErr.RetryAfter != 7*time.Second {
			t.Fatalf("clasificación inesperada: %#v", err)
		}
	})

	t.Run("403", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`))
		}))
		defer server.Close()
		channel := NewTelegramChannel(telegram.NewClient("TEST_TOKEN", server.URL), "")
		_, err := channel.SendReminder(context.Background(), chatID, Reminder{Occurrence: occurrence})
		var sendErr *SendError
		if !errors.As(err, &sendErr) || !sendErr.Permanent || !sendErr.Disconnect {
			t.Fatalf("clasificación inesperada: %#v", err)
		}
	})

	t.Run("500", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":500,"description":"Internal Server Error"}`))
		}))
		defer server.Close()
		channel := NewTelegramChannel(telegram.NewClient("TEST_TOKEN", server.URL), "")
		_, err := channel.SendReminder(context.Background(), chatID, Reminder{Occurrence: occurrence})
		var sendErr *SendError
		if !errors.As(err, &sendErr) || sendErr.Permanent {
			t.Fatalf("clasificación inesperada: %#v", err)
		}
	})
}
