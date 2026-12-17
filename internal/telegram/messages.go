package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

const DoneCallbackPrefix = "done:"

// ReminderText builds the HTML message body for an occurrence notification.
func ReminderText(occ *domain.Occurrence, attemptNo int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "⏰ <b>%s</b>\n", html.EscapeString(occ.PlanTitle))
	fmt.Fprintf(&b, "📁 %s · %s, %s\n", html.EscapeString(occ.Category.Name), domain.FormatLocalDate(occ.LocalDate), occ.LocalTime)
	if desc := strings.TrimSpace(occ.PlanDescription); desc != "" {
		fmt.Fprintf(&b, "\n%s\n", html.EscapeString(desc))
	}
	if attemptNo > 0 {
		fmt.Fprintf(&b, "\n🔔 Reaviso %d de %d", attemptNo, occ.MaxNudges)
	}
	return strings.TrimRight(b.String(), "\n")
}

func ReminderDoneText(base, completedAt, timezone string) string {
	suffix := "✅ <b>Realizado</b>"
	if completedAt != "" {
		if parsed, err := domain.ParseTime(completedAt); err == nil {
			loc, err := time.LoadLocation(timezone)
			if err != nil || timezone == "" {
				loc = time.UTC
			}
			suffix += " · " + parsed.In(loc).Format("15:04")
		}
	}
	return base + "\n\n" + suffix
}

func appButton(appURL string) *InlineKeyboardButton {
	if appURL == "" {
		return nil
	}
	if strings.HasPrefix(appURL, "https://") {
		return &InlineKeyboardButton{Text: "Abrir RecordApp", WebApp: &WebAppInfo{URL: appURL}}
	}
	return &InlineKeyboardButton{Text: "Abrir RecordApp", URL: appURL}
}

func ReminderMarkup(occurrenceID, appURL string) *InlineKeyboardMarkup {
	rows := [][]InlineKeyboardButton{
		{{Text: "✅ Hecho", CallbackData: DoneCallbackPrefix + occurrenceID}},
	}
	if button := appButton(appURL); button != nil {
		rows = append(rows, []InlineKeyboardButton{*button})
	}
	return &InlineKeyboardMarkup{InlineKeyboard: rows}
}

func EmptyMarkup() *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{}}
}

func AppMarkup(appURL string) *InlineKeyboardMarkup {
	if button := appButton(appURL); button != nil {
		return &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{*button}}}
	}
	return nil
}

func WelcomeText(firstName string) string {
	name := strings.TrimSpace(firstName)
	greeting := "👋 <b>Hola</b>"
	if name != "" {
		greeting = fmt.Sprintf("👋 <b>Hola, %s</b>", html.EscapeString(name))
	}
	return greeting + "\n\nSoy el bot de <b>RecordApp</b>. Te avisaré por aquí cuando toque realizar una actividad y podrás marcarla como hecha con un botón.\n\nPara recibir tus recordatorios, inicia sesión en la app y pulsa <b>Conectar Telegram</b>."
}

func LinkSuccessText(firstName string) string {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = "Listo"
	}
	return fmt.Sprintf("✅ <b>Telegram conectado</b>\n\n%s, tus recordatorios de <b>RecordApp</b> llegarán a este chat. Cuando toque una actividad, pulsa <b>✅ Hecho</b> para detener los avisos.", html.EscapeString(name))
}

func LinkErrorText() string {
	return "No pude conectar tu cuenta: el enlace ya venció o fue usado.\n\nEntra en <b>RecordApp → Ajustes</b> y genera un enlace nuevo."
}

func PrivateChatOnlyText() string {
	return "Por seguridad, los recordatorios solo se pueden conectar en un chat privado conmigo."
}

func AppCommandText(appURL string) string {
	if appURL == "" {
		return "Abre RecordApp desde tu navegador para gestionar tus recordatorios."
	}
	return "Abre <b>RecordApp</b> para gestionar tus recordatorios."
}
