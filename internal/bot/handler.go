package bot

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/store"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

type Handler struct {
	Service   *service.Service
	Client    *telegram.Client
	WebAppURL string
	Logger    *slog.Logger
}

func NewHandler(svc *service.Service, client *telegram.Client, webAppURL string, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{Service: svc, Client: client, WebAppURL: strings.TrimRight(webAppURL, "/"), Logger: logger}
}

func (h *Handler) HandleUpdate(ctx context.Context, update telegram.Update) error {
	if update.Message != nil {
		return h.handleMessage(ctx, update.Message)
	}
	if update.CallbackQuery != nil {
		return h.handleCallback(ctx, update.CallbackQuery)
	}
	return nil
}

func (h *Handler) handleMessage(ctx context.Context, msg *telegram.Message) error {
	if msg == nil || msg.From == nil {
		return nil
	}
	text := strings.TrimSpace(msg.Text)
	if !strings.HasPrefix(text, "/") {
		return nil
	}
	command, payload, _ := strings.Cut(text, " ")
	command = strings.ToLower(strings.Split(command, "@")[0])
	payload = strings.TrimSpace(payload)

	switch command {
	case "/start":
		return h.handleStart(ctx, msg, payload)
	case "/app":
		_, err := h.Client.SendMessage(ctx, msg.Chat.ID, telegram.AppCommandText(h.WebAppURL), telegram.AppMarkup(h.WebAppURL))
		return err
	default:
		return nil
	}
}

func (h *Handler) handleStart(ctx context.Context, msg *telegram.Message, payload string) error {
	if msg.Chat.Type != "private" {
		_, err := h.Client.SendMessage(ctx, msg.Chat.ID, telegram.PrivateChatOnlyText(), nil)
		return err
	}
	firstName := ""
	if msg.From != nil {
		firstName = msg.From.FirstName
	}

	if payload == "" {
		_, err := h.Client.SendMessage(ctx, msg.Chat.ID, telegram.WelcomeText(firstName), telegram.AppMarkup(h.WebAppURL))
		return err
	}

	if strings.HasPrefix(payload, "connect_") {
		username := ""
		if msg.From != nil {
			username = msg.From.Username
		}
		_, err := h.Service.ConnectTelegramChat(ctx, payload, msg.Chat.ID, username)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrInvalidToken), errors.Is(err, store.ErrTokenExpired):
				_, sendErr := h.Client.SendMessage(ctx, msg.Chat.ID, telegram.LinkErrorText(), telegram.AppMarkup(h.WebAppURL))
				return sendErr
			default:
				var conflict *domain.ConflictError
				if errors.As(err, &conflict) {
					_, sendErr := h.Client.SendMessage(ctx, msg.Chat.ID, "⚠️ "+conflict.Message+"\n\nEntra en <b>RecordApp → Ajustes</b> para revisar tu conexión.", telegram.AppMarkup(h.WebAppURL))
					return sendErr
				}
				return err
			}
		}
		_, err = h.Client.SendMessage(ctx, msg.Chat.ID, telegram.LinkSuccessText(firstName), telegram.AppMarkup(h.WebAppURL))
		return err
	}

	_, err := h.Client.SendMessage(ctx, msg.Chat.ID, telegram.WelcomeText(firstName), telegram.AppMarkup(h.WebAppURL))
	return err
}

func (h *Handler) handleCallback(ctx context.Context, cq *telegram.CallbackQuery) error {
	if cq == nil || cq.Message == nil {
		return nil
	}
	if !strings.HasPrefix(cq.Data, telegram.DoneCallbackPrefix) {
		_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "", false)
		return nil
	}
	occurrenceID := strings.TrimPrefix(cq.Data, telegram.DoneCallbackPrefix)
	if occurrenceID == "" {
		_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "", false)
		return nil
	}

	occ, err := h.Service.CompleteOccurrenceAsTelegram(ctx, cq.From.ID, occurrenceID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrForbidden):
			_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "Esta actividad no pertenece a tu cuenta.", true)
		case errors.Is(err, store.ErrNotFound):
			_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "La actividad ya no existe.", true)
		default:
			var conflict *domain.ConflictError
			if errors.As(err, &conflict) {
				_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, conflict.Message, true)
				return nil
			}
			h.Logger.Error("error marcando actividad desde Telegram", "occurrence_id", occurrenceID, "error", err)
			_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "No se pudo guardar. Intenta de nuevo.", true)
		}
		return nil
	}

	_ = h.Client.AnswerCallbackQuery(ctx, cq.ID, "✅ Hecho", false)

	completedAt := ""
	if occ.CompletedAt != nil {
		completedAt = *occ.CompletedAt
	}
	base := telegram.ReminderText(occ, 0)
	doneText := telegram.ReminderDoneText(base, completedAt, occ.PlanTimezone)
	if err := h.Client.EditMessageText(ctx, cq.Message.Chat.ID, cq.Message.MessageID, doneText, telegram.EmptyMarkup()); err != nil {
		h.Logger.Warn("no se pudo editar el mensaje de Telegram", "occurrence_id", occurrenceID, "error", err)
	}
	return nil
}
