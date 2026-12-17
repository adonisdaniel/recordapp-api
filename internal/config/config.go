package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env                    string
	Port                   string
	DatabaseURL            string
	TursoAuthToken         string
	TelegramBotToken       string
	TelegramBotUsername    string
	TelegramWebhookSecret  string
	TelegramAPIBaseURL     string
	WebhookPublicURL       string
	WebAppURL              string
	CORSOrigins            []string
	SessionTTL             time.Duration
	LinkTokenTTL           time.Duration
	DevAuth                bool
	SchedulerEnabled       bool
	SchedulerInterval      time.Duration
	SchedulerBatch         int
	JobLease               time.Duration
	QuietDefaultStart      string
	QuietDefaultEnd        string
	MaxTelegramMessageRune int
}

func Load() (Config, error) {
	c := Config{
		Env:                    getEnv("APP_ENV", "development"),
		Port:                   getEnv("PORT", "8080"),
		DatabaseURL:            firstNonEmpty(os.Getenv("TURSO_DATABASE_URL"), os.Getenv("DATABASE_URL"), "file:./data/recordapp.db"),
		TursoAuthToken:         os.Getenv("TURSO_AUTH_TOKEN"),
		TelegramBotToken:       os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramBotUsername:    strings.TrimPrefix(os.Getenv("TELEGRAM_BOT_USERNAME"), "@"),
		TelegramWebhookSecret:  os.Getenv("TELEGRAM_WEBHOOK_SECRET"),
		TelegramAPIBaseURL:     getEnv("TELEGRAM_API_BASE_URL", "https://api.telegram.org"),
		WebhookPublicURL:       os.Getenv("TELEGRAM_WEBHOOK_URL"),
		WebAppURL:              strings.TrimRight(os.Getenv("WEBAPP_URL"), "/"),
		SessionTTL:             durationEnv("SESSION_TTL_HOURS", 720, time.Hour),
		LinkTokenTTL:           10 * time.Minute,
		DevAuth:                boolEnv("DEV_AUTH", false),
		SchedulerInterval:      durationEnv("SCHEDULER_INTERVAL_SECONDS", 20, time.Second),
		SchedulerBatch:         intEnv("SCHEDULER_BATCH", 20),
		JobLease:               2 * time.Minute,
		QuietDefaultStart:      "22:00",
		QuietDefaultEnd:        "07:00",
		MaxTelegramMessageRune: 4096,
	}

	origins := getEnv("CORS_ORIGINS", "http://localhost:5173")
	for _, origin := range strings.Split(origins, ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			c.CORSOrigins = append(c.CORSOrigins, strings.TrimRight(trimmed, "/"))
		}
	}

	enabled, err := parseBool(os.Getenv("SCHEDULER_ENABLED"), c.TelegramBotToken != "")
	if err != nil {
		return Config{}, fmt.Errorf("SCHEDULER_ENABLED: %w", err)
	}
	c.SchedulerEnabled = enabled

	if c.SchedulerInterval < time.Second {
		return Config{}, fmt.Errorf("SCHEDULER_INTERVAL_SECONDS debe ser al menos 1")
	}
	if c.SchedulerBatch < 1 || c.SchedulerBatch > 200 {
		return Config{}, fmt.Errorf("SCHEDULER_BATCH debe estar entre 1 y 200")
	}
	if c.SessionTTL < time.Hour {
		return Config{}, fmt.Errorf("SESSION_TTL_HOURS debe ser al menos 1")
	}
	if strings.HasPrefix(c.DatabaseURL, "libsql://") && c.TursoAuthToken == "" {
		return Config{}, fmt.Errorf("TURSO_AUTH_TOKEN es obligatorio cuando TURSO_DATABASE_URL usa libsql://")
	}
	if c.Env == "production" && c.DevAuth {
		return Config{}, fmt.Errorf("DEV_AUTH no puede estar activo en producción")
	}
	if c.SchedulerEnabled && c.TelegramBotToken == "" {
		return Config{}, fmt.Errorf("SCHEDULER_ENABLED requiere TELEGRAM_BOT_TOKEN")
	}
	if c.TelegramWebhookSecret == "" && c.TelegramBotToken != "" {
		return Config{}, fmt.Errorf("TELEGRAM_WEBHOOK_SECRET es obligatorio cuando el bot está configurado")
	}
	return c, nil
}

func (c Config) IsProduction() bool { return c.Env == "production" }

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func durationEnv(key string, fallback int, unit time.Duration) time.Duration {
	v := intEnv(key, fallback)
	return time.Duration(v) * unit
}

func intEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func boolEnv(key string, fallback bool) bool {
	v, err := parseBool(os.Getenv(key), fallback)
	if err != nil {
		return fallback
	}
	return v
}

func parseBool(raw string, fallback bool) (bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("valor booleano inválido %q", raw)
	}
}
