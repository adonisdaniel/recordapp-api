package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"

	"github.com/recordapp/recordapp-api/internal/telegram"
)

func (a *API) telegramWebhook(w http.ResponseWriter, r *http.Request) {
	if a.Bot == nil || a.Cfg.TelegramBotToken == "" || a.Cfg.TelegramWebhookSecret == "" {
		writeError(w, http.StatusServiceUnavailable, "Webhook de Telegram no configurado.")
		return
	}
	received := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if subtle.ConstantTimeCompare([]byte(received), []byte(a.Cfg.TelegramWebhookSecret)) != 1 {
		writeError(w, http.StatusUnauthorized, "Secreto de webhook inválido.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida.")
		return
	}
	var update telegram.Update
	if err := json.Unmarshal(raw, &update); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida.")
		return
	}
	if err := a.Bot.HandleUpdate(r.Context(), update); err != nil {
		// Telegram reintenta si respondemos con error; las operaciones del bot son
		// idempotentes o toleran reintentos.
		a.Logger.Error("error procesando update de Telegram", "update_id", update.UpdateID, "error", err)
		writeError(w, http.StatusInternalServerError, "No se pudo procesar la actualización.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
