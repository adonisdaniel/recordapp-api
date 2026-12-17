package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

type authResponse struct {
	Token string       `json:"token"`
	User  *domain.User `json:"user"`
}

type widgetAuthRequest struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	PhotoURL  string `json:"photo_url"`
	AuthDate  int64  `json:"auth_date"`
	Hash      string `json:"hash"`
}

func (a *API) authTelegramWidget(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.TelegramBotToken == "" {
		writeError(w, http.StatusServiceUnavailable, "El acceso con Telegram no está configurado.")
		return
	}
	var req widgetAuthRequest
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, r, err)
		return
	}
	fields := map[string]string{
		"id":         strconv.FormatInt(req.ID, 10),
		"first_name": req.FirstName,
		"auth_date":  strconv.FormatInt(req.AuthDate, 10),
		"hash":       req.Hash,
	}
	if req.LastName != "" {
		fields["last_name"] = req.LastName
	}
	if req.Username != "" {
		fields["username"] = req.Username
	}
	if req.PhotoURL != "" {
		fields["photo_url"] = req.PhotoURL
	}
	if req.ID == 0 {
		writeError(w, http.StatusUnauthorized, "No se pudo verificar la sesión de Telegram.")
		return
	}
	if err := telegram.VerifyLoginWidget(a.Cfg.TelegramBotToken, fields, a.Service.Now(), time.Hour); err != nil {
		writeError(w, http.StatusUnauthorized, "No se pudo verificar la sesión de Telegram. Intenta de nuevo.")
		return
	}

	user, token, err := a.Service.AuthenticateTelegram(r.Context(), service.TelegramIdentity{
		UserID:    req.ID,
		Username:  req.Username,
		FirstName: req.FirstName,
		LastName:  req.LastName,
	}, "web", false)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse{Token: token, User: user})
}

type webAppAuthRequest struct {
	InitData string `json:"init_data"`
}

func (a *API) authTelegramWebApp(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.TelegramBotToken == "" {
		writeError(w, http.StatusServiceUnavailable, "El acceso con Telegram no está configurado.")
		return
	}
	var req webAppAuthRequest
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, r, err)
		return
	}
	tgUser, err := telegram.VerifyWebAppInitData(a.Cfg.TelegramBotToken, req.InitData, a.Service.Now(), time.Hour)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "No se pudo verificar la sesión de Telegram. Abre la app de nuevo desde el bot.")
		return
	}

	user, token, err := a.Service.AuthenticateTelegram(r.Context(), service.TelegramIdentity{
		UserID:    tgUser.ID,
		Username:  tgUser.Username,
		FirstName: tgUser.FirstName,
		LastName:  tgUser.LastName,
	}, "mini_app", true)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse{Token: token, User: user})
}

type devAuthRequest struct {
	TelegramUserID int64  `json:"telegram_user_id"`
	FirstName      string `json:"first_name"`
	Username       string `json:"username"`
}

func (a *API) authDev(w http.ResponseWriter, r *http.Request) {
	if !a.Cfg.DevAuth {
		writeError(w, http.StatusNotFound, "No encontrado.")
		return
	}
	var req devAuthRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "El cuerpo de la solicitud no es válido.")
		return
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeError(w, http.StatusBadRequest, "El cuerpo de la solicitud no es válido.")
			return
		}
	}
	if req.TelegramUserID == 0 {
		req.TelegramUserID = 900000001
	}
	if req.FirstName == "" {
		req.FirstName = "Dev"
	}
	if req.Username == "" {
		req.Username = "dev_user"
	}
	user, token, err := a.Service.AuthenticateTelegram(r.Context(), service.TelegramIdentity{
		UserID:    req.TelegramUserID,
		Username:  req.Username,
		FirstName: req.FirstName,
	}, "web", false)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse{Token: token, User: user})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.Service.Logout(r.Context(), currentToken(r)); err != nil {
		a.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	user, err := a.Service.GetUser(r.Context(), currentUser(r).ID)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

type settingsRequest struct {
	Timezone   *string `json:"timezone"`
	QuietStart *string `json:"quiet_start"`
	QuietEnd   *string `json:"quiet_end"`
}

func (a *API) updateMe(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		a.handleError(w, r, err)
		return
	}
	user := currentUser(r)
	in := service.SettingsInput{
		Timezone:   user.Timezone,
		QuietStart: user.QuietStart,
		QuietEnd:   user.QuietEnd,
	}
	if req.Timezone != nil {
		in.Timezone = *req.Timezone
	}
	if req.QuietStart != nil {
		in.QuietStart = *req.QuietStart
	}
	if req.QuietEnd != nil {
		in.QuietEnd = *req.QuietEnd
	}
	updated, err := a.Service.UpdateSettings(r.Context(), user.ID, in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) createTelegramLink(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.TelegramBotUsername == "" || a.Cfg.TelegramBotToken == "" {
		writeError(w, http.StatusServiceUnavailable, "El bot de Telegram aún no está configurado en el servidor.")
		return
	}
	result, err := a.Service.CreateTelegramLink(r.Context(), currentUser(r).ID, a.Cfg.TelegramBotUsername)
	if err != nil {
		if errors.Is(err, service.ErrBotNotConfigured) {
			writeError(w, http.StatusServiceUnavailable, "El bot de Telegram aún no está configurado en el servidor.")
			return
		}
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
