package httpapi_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/recordapp/recordapp-api/internal/bot"
	"github.com/recordapp/recordapp-api/internal/config"
	"github.com/recordapp/recordapp-api/internal/database"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/httpapi"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/store"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

type tgCall struct {
	Method  string
	Payload map[string]any
}

type fakeTelegram struct {
	mu    sync.Mutex
	calls []tgCall
}

func (f *fakeTelegram) handler(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	var payload map[string]any
	_ = json.NewDecoder(r.Body).Decode(&payload)
	f.mu.Lock()
	f.calls = append(f.calls, tgCall{Method: method, Payload: payload})
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77,"chat":{"id":900000001,"type":"private"}}}`))
}

func (f *fakeTelegram) Calls() []tgCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]tgCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeTelegram) lastCall(method string) *tgCall {
	calls := f.Calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Method == method {
			return &calls[i]
		}
	}
	return nil
}

type apiTest struct {
	t      *testing.T
	server *httptest.Server
	tg     *fakeTelegram
	cfg    config.Config
}

func newAPITest(t *testing.T) *apiTest {
	t.Helper()
	return newAPITestWith(t, nil, nil)
}

func newAPITestWith(t *testing.T, mutate func(*config.Config), tick httpapi.TickFunc) *apiTest {
	t.Helper()
	fakeTG := &fakeTelegram{}
	tgServer := httptest.NewServer(http.HandlerFunc(fakeTG.handler))
	t.Cleanup(tgServer.Close)

	path := filepath.Join(t.TempDir(), "api.db")
	db, err := database.Open("file:"+path, "")
	if err != nil {
		t.Fatalf("abrir db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatalf("migrar: %v", err)
	}
	cfg := config.Config{
		Env:                    "test",
		DatabaseURL:            "file:" + path,
		TelegramBotToken:       "TEST_TOKEN",
		TelegramBotUsername:    "recordapp_test_bot",
		TelegramWebhookSecret:  "webhook-secret",
		TelegramAPIBaseURL:     tgServer.URL,
		WebAppURL:              "https://app.example.com",
		CORSOrigins:            []string{"http://localhost:5173"},
		SessionTTL:             24 * time.Hour,
		LinkTokenTTL:           10 * time.Minute,
		DevAuth:                true,
		QuietDefaultStart:      "22:00",
		QuietDefaultEnd:        "07:00",
		MaxTelegramMessageRune: 4096,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	st := store.New(db)
	svc := service.New(st, time.Now, cfg.SessionTTL, cfg.LinkTokenTTL)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tgClient := telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramAPIBaseURL)
	botHandler := bot.NewHandler(svc, tgClient, cfg.WebAppURL, logger)
	handler := httpapi.New(cfg, svc, st, botHandler, tick, logger)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &apiTest{t: t, server: server, tg: fakeTG, cfg: cfg}
}

func (a *apiTest) request(method, path, token string, body any) (int, []byte) {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.server.URL+path, reader)
	if err != nil {
		a.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (a *apiTest) devLogin(id int64) (string, *domain.User) {
	a.t.Helper()
	status, raw := a.request(http.MethodPost, "/api/auth/dev", "", map[string]any{"telegram_user_id": id, "first_name": "Dev"})
	if status != http.StatusOK {
		a.t.Fatalf("dev login status %d: %s", status, raw)
	}
	var res struct {
		Token string       `json:"token"`
		User  *domain.User `json:"user"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		a.t.Fatal(err)
	}
	return res.Token, res.User
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decodificando %s: %v", raw, err)
	}
	return out
}

func signWidgetPayload(botToken string, fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for key, value := range fields {
		if key == "hash" || value == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+fields[key])
	}
	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	_, _ = mac.Write([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestTelegramWidgetAuth(t *testing.T) {
	env := newAPITest(t)
	authDate := time.Now().Unix()
	payload := map[string]any{
		"id":         8080,
		"first_name": "Ana",
		"last_name":  "Pérez",
		"username":   "ana",
		"auth_date":  authDate,
	}
	fields := map[string]string{
		"id":         "8080",
		"first_name": "Ana",
		"last_name":  "Pérez",
		"username":   "ana",
		"auth_date":  strconv.FormatInt(authDate, 10),
	}
	payload["hash"] = signWidgetPayload(env.cfg.TelegramBotToken, fields)

	status, raw := env.request(http.MethodPost, "/api/auth/telegram/widget", "", payload)
	if status != http.StatusOK {
		t.Fatalf("login con widget: %d %s", status, raw)
	}
	res := decode[struct {
		Token string       `json:"token"`
		User  *domain.User `json:"user"`
	}](t, raw)
	if res.User == nil || res.User.TelegramUserID != 8080 || res.User.FirstName != "Ana" || res.User.TelegramUsername != "ana" {
		t.Fatalf("usuario inesperado: %+v", res.User)
	}
	if res.User.TelegramConnected {
		t.Fatal("el login web no debe vincular el chat automáticamente")
	}

	payload["id"] = 9999
	status, _ = env.request(http.MethodPost, "/api/auth/telegram/widget", "", payload)
	if status != http.StatusUnauthorized {
		t.Fatalf("payload alterado debe dar 401, got %d", status)
	}
}

func TestAPIFullPlanLifecycleAndTelegram(t *testing.T) {
	env := newAPITest(t)
	token, user := env.devLogin(900000001)
	if user.Timezone != "" || !strings.HasPrefix(user.ID, "") {
		t.Fatalf("usuario dev inesperado: %+v", user)
	}

	// Categorías por defecto.
	status, raw := env.request(http.MethodGet, "/api/categories", token, nil)
	if status != http.StatusOK {
		t.Fatalf("categorías: %d %s", status, raw)
	}
	categories := decode[[]domain.Category](t, raw)
	if len(categories) != 3 {
		t.Fatalf("se esperaban 3 categorías iniciales, got %d", len(categories))
	}
	saludID := categories[0].ID
	emptyCategoryID := categories[2].ID

	// Ajustes de usuario.
	status, raw = env.request(http.MethodPatch, "/api/me", token, map[string]any{"timezone": "UTC", "quiet_start": "22:00", "quiet_end": "07:00"})
	if status != http.StatusOK {
		t.Fatalf("patch me: %d %s", status, raw)
	}
	if u := decode[domain.User](t, raw); u.Timezone != "UTC" {
		t.Fatalf("zona horaria no guardada: %+v", u)
	}

	// Categoría duplicada y nueva.
	status, _ = env.request(http.MethodPost, "/api/categories", token, map[string]any{"name": "salud", "color": "#dc2626", "icon": "heart"})
	if status != http.StatusConflict {
		t.Fatalf("categoría duplicada debe dar 409, got %d", status)
	}
	status, raw = env.request(http.MethodPost, "/api/categories", token, map[string]any{"name": "Estudio", "color": "#2563eb", "icon": "book"})
	if status != http.StatusCreated {
		t.Fatalf("crear categoría: %d %s", status, raw)
	}
	estudio := decode[domain.Category](t, raw)
	if estudio.Color != "#2563eb" || estudio.Icon != "book" {
		t.Fatalf("categoría inesperada: %+v", estudio)
	}

	// Vista previa: 5 días × 2 horarios = 10 actividades.
	start := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	previewInput := map[string]any{"start_date": start, "duration_days": 5, "times": []string{"21:00", "09:00"}, "timezone": "UTC"}
	status, raw = env.request(http.MethodPost, "/api/plans/preview", token, previewInput)
	if status != http.StatusOK {
		t.Fatalf("preview: %d %s", status, raw)
	}
	preview := decode[domain.Preview](t, raw)
	if preview.Total != 10 || preview.SkippedPast != 0 {
		t.Fatalf("preview inesperada: %+v", preview)
	}

	// Crear recordatorio.
	planInput := map[string]any{
		"category_id": saludID, "title": "Tomar pastilla", "description": "Con comida",
		"start_date": start, "duration_days": 5, "times": []string{"21:00", "09:00"},
		"timezone": "UTC", "nudge_interval_minutes": 30, "max_nudges": 3,
	}
	status, raw = env.request(http.MethodPost, "/api/plans", token, planInput)
	if status != http.StatusCreated {
		t.Fatalf("crear plan: %d %s", status, raw)
	}
	plan := decode[domain.Plan](t, raw)
	if plan.Counts.Total != 10 || plan.Counts.Pending != 10 || len(plan.Occurrences) != 10 || len(plan.Times) != 2 {
		t.Fatalf("plan inesperado: counts=%+v occ=%d times=%v", plan.Counts, len(plan.Occurrences), plan.Times)
	}
	if plan.Occurrences[0].LocalTime != "09:00" {
		t.Fatalf("la primera actividad debe ser a las 09:00: %+v", plan.Occurrences[0])
	}
	firstOccurrenceID := plan.Occurrences[0].ID

	// No se puede borrar una categoría con recordatorios.
	status, _ = env.request(http.MethodDelete, "/api/categories/"+saludID, token, nil)
	if status != http.StatusConflict {
		t.Fatalf("borrar categoría con planes debe dar 409, got %d", status)
	}
	status, _ = env.request(http.MethodDelete, "/api/categories/"+emptyCategoryID, token, nil)
	if status != http.StatusNoContent {
		t.Fatalf("borrar categoría vacía debe dar 204, got %d", status)
	}

	// Completar la primera actividad.
	status, raw = env.request(http.MethodPost, "/api/occurrences/"+firstOccurrenceID+"/complete", token, nil)
	if status != http.StatusOK {
		t.Fatalf("completar: %d %s", status, raw)
	}
	if occ := decode[domain.Occurrence](t, raw); occ.Status != domain.OccurrenceDone || occ.CompletedVia == nil || *occ.CompletedVia != "web" {
		t.Fatalf("ocurrencia completada inesperada: %+v", occ)
	}
	// Idempotente.
	status, _ = env.request(http.MethodPost, "/api/occurrences/"+firstOccurrenceID+"/complete", token, nil)
	if status != http.StatusOK {
		t.Fatalf("completar dos veces debe ser idempotente, got %d", status)
	}

	// Agenda: 9 pendientes.
	status, raw = env.request(http.MethodGet, "/api/occurrences?status=pending", token, nil)
	if status != http.StatusOK {
		t.Fatalf("listar ocurrencias: %d %s", status, raw)
	}
	pending := decode[struct {
		Occurrences []domain.Occurrence `json:"occurrences"`
	}](t, raw)
	if len(pending.Occurrences) != 9 {
		t.Fatalf("se esperaban 9 pendientes, got %d", len(pending.Occurrences))
	}

	// Editar horario: conserva la hecha, cancela pendientes y regenera 1 futura.
	updateInput := map[string]any{
		"category_id": estudio.ID, "title": "Tomar pastilla", "description": "Con comida",
		"start_date": start, "duration_days": 1, "times": []string{"10:00"},
		"timezone": "UTC", "nudge_interval_minutes": 30, "max_nudges": 2,
	}
	status, raw = env.request(http.MethodPatch, "/api/plans/"+plan.ID, token, updateInput)
	if status != http.StatusOK {
		t.Fatalf("editar plan: %d %s", status, raw)
	}
	updated := decode[domain.Plan](t, raw)
	if updated.CategoryID != estudio.ID || updated.Counts.Done != 1 || updated.Counts.Pending != 1 || updated.Counts.Cancelled != 9 {
		t.Fatalf("conteos tras editar inesperados: %+v", updated.Counts)
	}
	var donePreserved, newPending bool
	for _, occ := range updated.Occurrences {
		if occ.ID == firstOccurrenceID && occ.Status == domain.OccurrenceDone {
			donePreserved = true
		}
		if occ.Status == domain.OccurrencePending && occ.LocalTime == "10:00" {
			newPending = true
		}
	}
	if !donePreserved || !newPending {
		t.Fatalf("edición no conservó la hecha o no generó la nueva pendiente: %+v", updated.Occurrences)
	}

	// Aislamiento entre usuarios.
	otherToken, _ := env.devLogin(900000002)
	status, _ = env.request(http.MethodGet, "/api/plans/"+plan.ID, otherToken, nil)
	if status != http.StatusNotFound {
		t.Fatalf("otro usuario no debe ver el plan (404), got %d", status)
	}
	status, raw = env.request(http.MethodGet, "/api/occurrences?status=pending", otherToken, nil)
	if status != http.StatusOK || len(decode[struct {
		Occurrences []domain.Occurrence `json:"occurrences"`
	}](t, raw).Occurrences) != 0 {
		t.Fatalf("otro usuario no debe ver ocurrencias: %d %s", status, raw)
	}
	status, _ = env.request(http.MethodGet, "/api/plans", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("sin token debe dar 401, got %d", status)
	}

	// Vincular Telegram con deep link.
	status, raw = env.request(http.MethodPost, "/api/telegram/link", token, nil)
	if status != http.StatusOK {
		t.Fatalf("crear enlace: %d %s", status, raw)
	}
	link := decode[struct {
		DeepLink string `json:"deep_link"`
	}](t, raw)
	_, startParam, ok := strings.Cut(link.DeepLink, "?start=")
	if !ok || !strings.HasPrefix(startParam, "connect_") {
		t.Fatalf("deep link inesperado: %s", link.DeepLink)
	}

	webhook := func(update map[string]any) (int, []byte) {
		body, _ := json.Marshal(update)
		req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/webhooks/telegram", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "webhook-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	status, raw = webhook(map[string]any{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 10,
			"from":       map[string]any{"id": 900000001, "first_name": "Dev", "username": "dev_user"},
			"chat":       map[string]any{"id": 900000001, "type": "private"},
			"text":       "/start " + startParam,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("webhook start: %d %s", status, raw)
	}
	msgCall := env.tg.lastCall("sendMessage")
	if msgCall == nil {
		t.Fatal("el bot no respondió al /start")
	}
	if text, _ := msgCall.Payload["text"].(string); !strings.Contains(text, "Telegram conectado") {
		t.Fatalf("respuesta inesperada del bot: %s", text)
	}

	status, raw = env.request(http.MethodGet, "/api/me", token, nil)
	if me := decode[domain.User](t, raw); status != http.StatusOK || !me.TelegramConnected {
		t.Fatalf("la cuenta debe quedar conectada: %d %s", status, raw)
	}

	// Ubicar la nueva actividad pendiente.
	status, raw = env.request(http.MethodGet, "/api/plans/"+plan.ID, token, nil)
	plan = decode[domain.Plan](t, raw)
	var pendingID string
	for _, occ := range plan.Occurrences {
		if occ.Status == domain.OccurrencePending {
			pendingID = occ.ID
		}
	}
	if pendingID == "" {
		t.Fatal("no se encontró la actividad pendiente")
	}

	// Un usuario ajeno que pulsa el botón no puede completarla.
	env.tg.calls = nil
	status, _ = webhook(map[string]any{
		"update_id": 2,
		"callback_query": map[string]any{
			"id":   "cb-forbidden",
			"from": map[string]any{"id": 900000002, "first_name": "Otro"},
			"message": map[string]any{
				"message_id": 78, "chat": map[string]any{"id": 900000002, "type": "private"},
			},
			"data": "done:" + pendingID,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("webhook callback ajeno: %d", status)
	}
	if call := env.tg.lastCall("answerCallbackQuery"); call == nil || !strings.Contains(call.Payload["text"].(string), "no pertenece") {
		t.Fatalf("el callback ajeno debe ser rechazado: %+v", call)
	}

	// El dueño pulsa "Hecho" en el bot.
	env.tg.calls = nil
	status, _ = webhook(map[string]any{
		"update_id": 3,
		"callback_query": map[string]any{
			"id":   "cb-done",
			"from": map[string]any{"id": 900000001, "first_name": "Dev", "username": "dev_user"},
			"message": map[string]any{
				"message_id": 79, "chat": map[string]any{"id": 900000001, "type": "private"},
			},
			"data": "done:" + pendingID,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("webhook callback: %d", status)
	}
	if call := env.tg.lastCall("answerCallbackQuery"); call == nil || !strings.Contains(call.Payload["text"].(string), "Hecho") {
		t.Fatalf("respuesta al callback inesperada: %+v", call)
	}
	editCall := env.tg.lastCall("editMessageText")
	if editCall == nil {
		t.Fatal("no se editó el mensaje tras marcar como hecho")
	}
	editText, _ := editCall.Payload["text"].(string)
	if !strings.Contains(editText, "Realizado") {
		t.Fatalf("el mensaje editado debe indicar Realizado: %s", editText)
	}
	status, raw = env.request(http.MethodGet, "/api/occurrences?status=pending", token, nil)
	if len(decode[struct {
		Occurrences []domain.Occurrence `json:"occurrences"`
	}](t, raw).Occurrences) != 0 {
		t.Fatalf("no deben quedar pendientes tras el callback: %s", raw)
	}

	// Webhook con secreto inválido.
	badReq, _ := http.NewRequest(http.MethodPost, env.server.URL+"/webhooks/telegram", strings.NewReader(`{}`))
	badReq.Header.Set("X-Telegram-Bot-Api-Secret-Token", "incorrecto")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("webhook sin secreto válido debe dar 401, got %d", badResp.StatusCode)
	}

	// Borrar plan y cerrar sesión.
	status, _ = env.request(http.MethodDelete, "/api/plans/"+plan.ID, token, nil)
	if status != http.StatusNoContent {
		t.Fatalf("borrar plan: %d", status)
	}
	status, _ = env.request(http.MethodPost, "/api/auth/logout", token, nil)
	if status != http.StatusNoContent {
		t.Fatalf("logout: %d", status)
	}
	status, _ = env.request(http.MethodGet, "/api/me", token, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("token debe quedar inválido tras logout, got %d", status)
	}
}
