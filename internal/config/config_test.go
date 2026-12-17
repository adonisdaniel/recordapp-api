package config

import (
	"strings"
	"testing"
	"time"
)

func validConfig() Config {
	return Config{
		Env:                   "production",
		Port:                  "8080",
		DatabaseURL:           "file:./data/test.db",
		TelegramBotToken:      "bot-token",
		TelegramWebhookSecret: "webhook-secret",
		PublicAPIURL:          "https://recordapp-api.onrender.com",
		SessionTTL:            24 * time.Hour,
		SchedulerInterval:     20 * time.Second,
		SchedulerBatch:        20,
	}
}

func TestValidateQStashConfig(t *testing.T) {
	valid := validConfig()
	valid.QStashCurrentSignKey = "current-key"
	if err := valid.validate(); err != nil {
		t.Fatalf("configuración QStash válida rechazada: %v", err)
	}

	validWithNext := valid
	validWithNext.QStashNextSignKey = "next-key"
	if err := validWithNext.validate(); err != nil {
		t.Fatalf("configuración con clave siguiente rechazada: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{
			name:   "clave siguiente sin actual",
			mutate: func(c *Config) { c.QStashCurrentSignKey = ""; c.QStashNextSignKey = "next" },
			want:   "QSTASH_CURRENT_SIGNING_KEY",
		},
		{
			name:   "sin PUBLIC_API_URL",
			mutate: func(c *Config) { c.PublicAPIURL = "" },
			want:   "PUBLIC_API_URL",
		},
		{
			name:   "PUBLIC_API_URL relativa",
			mutate: func(c *Config) { c.PublicAPIURL = "/api" },
			want:   "PUBLIC_API_URL",
		},
		{
			name:   "PUBLIC_API_URL con http en producción",
			mutate: func(c *Config) { c.PublicAPIURL = "http://recordapp-api.onrender.com" },
			want:   "https://",
		},
		{
			name:   "sin bot token",
			mutate: func(c *Config) { c.TelegramBotToken = ""; c.TelegramWebhookSecret = ""; c.SchedulerEnabled = false },
			want:   "TELEGRAM_BOT_TOKEN",
		},
		{
			name:   "query string en PUBLIC_API_URL",
			mutate: func(c *Config) { c.PublicAPIURL = "https://api.example.com?x=1" },
			want:   "query string",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mutate(&cfg)
			err := cfg.validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("se esperaba error con %q, got %v", tc.want, err)
			}
		})
	}
}
