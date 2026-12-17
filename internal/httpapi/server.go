package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/recordapp/recordapp-api/internal/bot"
	"github.com/recordapp/recordapp-api/internal/config"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/qstash"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/store"
)

// TickFunc processes a batch of due notification jobs. It is called by the
// QStash-signed /internal/tick endpoint to drain work after waking the service.
type TickFunc func(ctx context.Context) (processed int, err error)

type API struct {
	Cfg         config.Config
	Service     *service.Service
	Store       *store.Store
	Bot         *bot.Handler
	Tick        TickFunc
	QStash      *qstash.Verifier
	Logger      *slog.Logger
	authLimiter *rateLimiter
}

func New(cfg config.Config, svc *service.Service, st *store.Store, botHandler *bot.Handler, tick TickFunc, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	a := &API{
		Cfg:         cfg,
		Service:     svc,
		Store:       st,
		Bot:         botHandler,
		Tick:        tick,
		QStash:      qstash.NewVerifier(cfg.QStashCurrentSignKey, cfg.QStashNextSignKey),
		Logger:      logger,
		authLimiter: newRateLimiter(60, time.Minute),
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(a.securityHeaders)
	r.Use(a.cors)
	r.Use(a.requestLogger)

	r.Get("/healthz", a.health)

	r.Route("/api", func(r chi.Router) {
		r.Get("/config", a.publicConfig)

		r.Group(func(r chi.Router) {
			r.Use(a.rateLimit(a.authLimiter))
			r.Post("/auth/telegram/widget", a.authTelegramWidget)
			r.Post("/auth/telegram/webapp", a.authTelegramWebApp)
			r.Post("/auth/dev", a.authDev)
		})

		r.Group(func(r chi.Router) {
			r.Use(a.requireAuth)

			r.Post("/auth/logout", a.logout)
			r.Get("/me", a.getMe)
			r.Patch("/me", a.updateMe)
			r.Post("/telegram/link", a.createTelegramLink)

			r.Get("/categories", a.listCategories)
			r.Post("/categories", a.createCategory)
			r.Patch("/categories/{id}", a.updateCategory)
			r.Delete("/categories/{id}", a.deleteCategory)

			r.Post("/plans/preview", a.previewPlan)
			r.Get("/plans", a.listPlans)
			r.Post("/plans", a.createPlan)
			r.Get("/plans/{id}", a.getPlan)
			r.Patch("/plans/{id}", a.updatePlan)
			r.Delete("/plans/{id}", a.deletePlan)

			r.Get("/occurrences", a.listOccurrences)
			r.Post("/occurrences/{id}/complete", a.completeOccurrence)
			r.Post("/occurrences/{id}/skip", a.skipOccurrence)
		})
	})

	r.Post("/webhooks/telegram", a.telegramWebhook)
	r.Post("/internal/tick", a.qstashTick)
	return r
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := a.Store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Base de datos no disponible.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) publicConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"bot_username":     a.Cfg.TelegramBotUsername,
		"webapp_url":       a.Cfg.WebAppURL,
		"dev_auth_enabled": a.Cfg.DevAuth,
	})
}

func (a *API) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(wrapped, r)
		// Never log query strings or bodies: they may contain auth data.
		a.Logger.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", wrapped.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func (a *API) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (a *API) cors(next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(a.Cfg.CORSOrigins))
	for _, origin := range a.Cfg.CORSOrigins {
		allowed[strings.TrimRight(origin, "/")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		originAllowed := origin != "" && allowed[origin]
		if originAllowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			if origin != "" && !originAllowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) rateLimit(limiter *rateLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !limiter.allow(clientIP(r)) {
				writeError(w, http.StatusTooManyRequests, "Demasiados intentos. Espera un momento e inténtalo de nuevo.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type contextKey string

const (
	userContextKey  contextKey = "user"
	tokenContextKey contextKey = "token"
)

func (a *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		parts := strings.Fields(header)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeError(w, http.StatusUnauthorized, "Inicia sesión para continuar.")
			return
		}
		user, err := a.Service.UserFromToken(r.Context(), parts[1])
		if err != nil {
			if errors.Is(err, store.ErrInvalidToken) {
				writeError(w, http.StatusUnauthorized, "Tu sesión expiró. Vuelve a iniciar sesión.")
				return
			}
			a.handleError(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, user)
		ctx = context.WithValue(ctx, tokenContextKey, parts[1])
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentUser(r *http.Request) *domain.User {
	user, _ := r.Context().Value(userContextKey).(*domain.User)
	return user
}

func currentToken(r *http.Request) string {
	token, _ := r.Context().Value(tokenContextKey).(string)
	return token
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(dst); err != nil {
		return &domain.ValidationError{Field: "body", Message: "El cuerpo de la solicitud no es válido."}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (a *API) handleError(w http.ResponseWriter, r *http.Request, err error) {
	var validation *domain.ValidationError
	if errors.As(err, &validation) {
		writeError(w, http.StatusUnprocessableEntity, validation.Message)
		return
	}
	var conflict *domain.ConflictError
	if errors.As(err, &conflict) {
		writeError(w, http.StatusConflict, conflict.Message)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "No encontrado.")
	case errors.Is(err, store.ErrForbidden):
		writeError(w, http.StatusForbidden, "No tienes permiso para realizar esta acción.")
	case errors.Is(err, store.ErrInvalidToken), errors.Is(err, store.ErrTokenExpired):
		writeError(w, http.StatusUnauthorized, "El enlace no es válido o expiró.")
	case errors.Is(err, context.Canceled):
		// Client disconnected; nothing useful to write.
	default:
		a.Logger.Error("error interno", "method", r.Method, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusInternalServerError, "Ocurrió un error interno. Intenta de nuevo.")
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type rateWindow struct {
	start time.Time
	hits  map[string]int
}

type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	data   rateWindow
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window}
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.data.hits == nil || now.Sub(l.data.start) >= l.window {
		l.data = rateWindow{start: now, hits: make(map[string]int)}
	}
	if l.data.hits[key] >= l.limit {
		return false
	}
	l.data.hits[key]++
	return true
}
