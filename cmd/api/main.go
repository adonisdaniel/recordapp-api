package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/recordapp/recordapp-api/internal/bot"
	"github.com/recordapp/recordapp-api/internal/config"
	"github.com/recordapp/recordapp-api/internal/database"
	"github.com/recordapp/recordapp-api/internal/dotenv"
	"github.com/recordapp/recordapp-api/internal/httpapi"
	"github.com/recordapp/recordapp-api/internal/notify"
	"github.com/recordapp/recordapp-api/internal/scheduler"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/store"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

func main() {
	// En local carga .env si existe; las variables ya exportadas tienen prioridad.
	if err := dotenv.Load(".env"); err != nil {
		fmt.Fprintf(os.Stderr, "aviso: no se pudo cargar .env: %v\n", err)
	}
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuración inválida", "error", err)
		os.Exit(1)
	}
	logger := newLogger(cfg)
	slog.SetDefault(logger)

	db, err := database.Open(cfg.DatabaseURL, cfg.TursoAuthToken)
	if err != nil {
		logger.Error("no se pudo abrir la base de datos", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	migrateCtx, cancelMigrate := context.WithTimeout(context.Background(), 30*time.Second)
	if err := database.Migrate(migrateCtx, db); err != nil {
		cancelMigrate()
		logger.Error("no se pudieron aplicar las migraciones", "error", err)
		os.Exit(1)
	}
	cancelMigrate()

	st := store.New(db)
	svc := service.New(st, time.Now, cfg.SessionTTL, cfg.LinkTokenTTL)

	var (
		botHandler *bot.Handler
		sched      *scheduler.Scheduler
		tick       httpapi.TickFunc
	)
	if cfg.TelegramBotToken != "" {
		tgClient := telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramAPIBaseURL)
		botHandler = bot.NewHandler(svc, tgClient, cfg.WebAppURL, logger)
		channel := notify.NewTelegramChannel(tgClient, cfg.WebAppURL)
		sched = scheduler.New(st, channel, cfg.SchedulerInterval, cfg.SchedulerBatch, cfg.JobLease, cfg.WebAppURL, logger)
		sched.Now = time.Now
		tick = func(ctx context.Context) (int, error) {
			return sched.RunOnce(ctx)
		}
	}
	if cfg.QStashEnabled() {
		logger.Info("tick externo de QStash habilitado", "url", strings.TrimRight(cfg.PublicAPIURL, "/")+"/internal/tick")
	}

	handler := httpapi.New(cfg, svc, st, botHandler, tick, logger)
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if sched != nil && cfg.SchedulerEnabled {
		go sched.Run(ctx)
	} else {
		logger.Warn("scheduler desactivado; no se enviarán avisos nuevos")
	}

	go func() {
		logger.Info("API escuchando", "addr", server.Addr, "env", cfg.Env)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("el servidor se detuvo inesperadamente", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("apagando servidor")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("error al apagar el servidor", "error", err)
	}
}

func newLogger(cfg config.Config) *slog.Logger {
	level := slog.LevelInfo
	if cfg.Env == "development" {
		level = slog.LevelDebug
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.IsProduction() {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
