package notify

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

type Reminder struct {
	Occurrence *domain.Occurrence
	AttemptNo  int
	AppURL     string
}

// Channel is the boundary between the scheduler and a delivery provider. New
// channels (for example WhatsApp) only need to implement this interface and be
// registered by the dispatcher.
type Channel interface {
	Name() string
	SendReminder(ctx context.Context, destination string, reminder Reminder) (providerMessageID string, err error)
}

// SendError classifies delivery errors so the scheduler can decide between
// retrying, failing, or marking a connection for re-linking.
type SendError struct {
	RetryAfter time.Duration
	Permanent  bool
	Disconnect bool
	Err        error
}

func (e *SendError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return "error de envío"
}

func (e *SendError) Unwrap() error { return e.Err }

type TelegramChannel struct {
	client *telegram.Client
	appURL string
}

func NewTelegramChannel(client *telegram.Client, appURL string) *TelegramChannel {
	return &TelegramChannel{client: client, appURL: strings.TrimRight(appURL, "/")}
}

func (c *TelegramChannel) Name() string { return domain.ChannelTelegram }

func (c *TelegramChannel) SendReminder(ctx context.Context, destination string, reminder Reminder) (string, error) {
	if reminder.Occurrence == nil {
		return "", &SendError{Permanent: true, Err: errors.New("ocurrencia vacía")}
	}
	chatID, err := strconv.ParseInt(destination, 10, 64)
	if err != nil {
		return "", &SendError{Permanent: true, Disconnect: true, Err: fmt.Errorf("chat de Telegram inválido: %w", err)}
	}
	if reminder.Occurrence.Status != domain.OccurrencePending {
		return "", &SendError{Permanent: true, Err: errors.New("la actividad ya no está pendiente")}
	}

	text := telegram.ReminderText(reminder.Occurrence, reminder.AttemptNo)
	markup := telegram.ReminderMarkup(reminder.Occurrence.ID, c.appURL)
	msg, err := c.client.SendMessage(ctx, chatID, text, markup)
	if err != nil {
		return "", classifyTelegramError(err)
	}
	return strconv.FormatInt(msg.MessageID, 10), nil
}

func classifyTelegramError(err error) error {
	var apiErr *telegram.APIError
	if errors.As(err, &apiErr) {
		sendErr := &SendError{Err: err}
		description := strings.ToLower(apiErr.Description)
		switch {
		case apiErr.Code == 429:
			seconds := apiErr.RetryAfter
			if seconds <= 0 {
				seconds = 5
			}
			sendErr.RetryAfter = time.Duration(seconds) * time.Second
		case apiErr.Code == 400 || apiErr.Code == 401 || apiErr.Code == 403 || apiErr.Code == 404:
			sendErr.Permanent = true
			if apiErr.Code == 403 ||
				strings.Contains(description, "bot was blocked") ||
				strings.Contains(description, "chat not found") ||
				strings.Contains(description, "user is deactivated") ||
				strings.Contains(description, "bot can't initiate conversation") {
				sendErr.Disconnect = true
			}
		case apiErr.Code >= 500:
			// transient
		default:
			sendErr.Permanent = true
		}
		return sendErr
	}
	return &SendError{Err: err}
}
