package httpapi

import (
	"io"
	"net/http"
	"strings"
)

const maxTickBodyBytes = 16 << 10

// qstashTick is the external clock used when the service runs on a platform
// that sleeps idle instances (for example Render Free). QStash sends a signed
// request every few minutes: it keeps the instance awake and processes any due
// notifications immediately after a cold start.
func (a *API) qstashTick(w http.ResponseWriter, r *http.Request) {
	if a.Tick == nil || a.QStash == nil || !a.QStash.Configured() {
		writeError(w, http.StatusServiceUnavailable, "Tick externo no configurado.")
		return
	}

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTickBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida.")
		return
	}

	expectedURL := strings.TrimRight(a.Cfg.PublicAPIURL, "/") + "/internal/tick"
	if err := a.QStash.Verify(r.Header.Get("Upstash-Signature"), rawBody, expectedURL); err != nil {
		a.Logger.Warn("tick de QStash rechazado", "error", err)
		writeError(w, http.StatusUnauthorized, "Firma de QStash inválida.")
		return
	}

	processed, err := a.Tick(r.Context())
	if err != nil {
		a.Logger.Error("error ejecutando tick de QStash", "error", err)
		// Un 5xx hace que QStash reintente según la configuración del schedule.
		writeError(w, http.StatusInternalServerError, "No se pudieron procesar los avisos.")
		return
	}
	if processed > 0 {
		a.Logger.Info("tick de QStash procesó avisos", "processed", processed)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "processed": processed})
}
