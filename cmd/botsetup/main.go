// Command botsetup registers the Telegram webhook, commands and Mini App menu
// button using the same environment variables as the API.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/config"
	"github.com/recordapp/recordapp-api/internal/dotenv"
	"github.com/recordapp/recordapp-api/internal/telegram"
)

func main() {
	if err := dotenv.Load(".env"); err != nil {
		fmt.Fprintln(os.Stderr, "aviso: no se pudo cargar .env:", err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("configuración inválida: %v", err)
	}
	if cfg.TelegramBotToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN es obligatorio")
	}
	if cfg.WebhookPublicURL == "" {
		log.Fatal("TELEGRAM_WEBHOOK_URL es obligatorio (ej. https://api.example.com/webhooks/telegram)")
	}
	if cfg.TelegramWebhookSecret == "" {
		log.Fatal("TELEGRAM_WEBHOOK_SECRET es obligatorio")
	}
	if !strings.HasPrefix(cfg.WebhookPublicURL, "https://") {
		log.Fatal("TELEGRAM_WEBHOOK_URL debe usar https://")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramAPIBaseURL)

	if err := client.SetWebhook(ctx, cfg.WebhookPublicURL, cfg.TelegramWebhookSecret); err != nil {
		log.Fatalf("setWebhook: %v", err)
	}
	fmt.Println("✓ Webhook registrado:", cfg.WebhookPublicURL)

	commands := []telegram.BotCommand{
		{Command: "start", Description: "Iniciar y conectar tu cuenta"},
		{Command: "app", Description: "Abrir RecordApp"},
	}
	if err := client.SetMyCommands(ctx, commands); err != nil {
		log.Fatalf("setMyCommands: %v", err)
	}
	fmt.Println("✓ Comandos registrados")

	if strings.HasPrefix(cfg.WebAppURL, "https://") {
		err := client.SetChatMenuButton(ctx, map[string]any{
			"type":    "web_app",
			"text":    "Abrir RecordApp",
			"web_app": map[string]string{"url": cfg.WebAppURL},
		})
		if err != nil {
			log.Fatalf("setChatMenuButton: %v", err)
		}
		fmt.Println("✓ Botón de menú Mini App registrado:", cfg.WebAppURL)
	} else {
		fmt.Fprintln(os.Stderr, "• WEBAPP_URL no usa https://; se omite el botón de menú Mini App")
	}
}
