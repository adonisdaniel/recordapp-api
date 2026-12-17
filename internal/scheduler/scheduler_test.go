package scheduler_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/recordapp/recordapp-api/internal/database"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/notify"
	"github.com/recordapp/recordapp-api/internal/scheduler"
	"github.com/recordapp/recordapp-api/internal/service"
	"github.com/recordapp/recordapp-api/internal/store"
)

type sentMessage struct {
	destination string
	occurrence  string
	attempt     int
}

type fakeChannel struct {
	mu       sync.Mutex
	sent     []sentMessage
	failures []error
}

func (f *fakeChannel) Name() string { return domain.ChannelTelegram }

func (f *fakeChannel) SendReminder(_ context.Context, destination string, reminder notify.Reminder) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failures) > 0 {
		err := f.failures[0]
		f.failures = f.failures[1:]
		if err != nil {
			return "", err
		}
	}
	f.sent = append(f.sent, sentMessage{destination: destination, occurrence: reminder.Occurrence.ID, attempt: reminder.AttemptNo})
	return fmt.Sprintf("tg-%d", len(f.sent)), nil
}

func (f *fakeChannel) Sent() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sentMessage, len(f.sent))
	copy(out, f.sent)
	return out
}

type testEnv struct {
	t       *testing.T
	svc     *service.Service
	st      *store.Store
	channel *fakeChannel
	sched   *scheduler.Scheduler
	now     time.Time
	user    *domain.User
	chatID  string
}

func newTestEnv(t *testing.T, start time.Time) *testEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	sqlDB, err := database.Open("file:"+path, "")
	if err != nil {
		t.Fatalf("abrir base: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx, sqlDB); err != nil {
		t.Fatalf("migrar: %v", err)
	}
	st := store.New(sqlDB)
	env := &testEnv{t: t, st: st, now: start}
	// El servicio y el scheduler deben ver el mismo reloj mutable.
	env.svc = service.New(st, func() time.Time { return env.now }, 24*time.Hour, 10*time.Minute)
	user, _, err := env.svc.AuthenticateTelegram(ctx, service.TelegramIdentity{UserID: 900000001, FirstName: "Dev", Username: "dev"}, "web", true)
	if err != nil {
		t.Fatalf("autenticar: %v", err)
	}
	env.user = user
	env.chatID = "900000001"
	env.channel = &fakeChannel{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	env.sched = scheduler.New(st, env.channel, 20*time.Second, 20, 2*time.Minute, "https://app.example.com", logger)
	env.sched.Now = func() time.Time { return env.now }
	return env
}

func (e *testEnv) categoryID(name string) string {
	e.t.Helper()
	categories, err := e.svc.ListCategories(context.Background(), e.user.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, c := range categories {
		if c.Name == name {
			return c.ID
		}
	}
	e.t.Fatalf("categoría %q no encontrada", name)
	return ""
}

func (e *testEnv) createPlan(title string, startDate string, durationDays int, times []string, maxNudges, interval int) *domain.Plan {
	e.t.Helper()
	plan, err := e.svc.CreatePlan(context.Background(), e.user.ID, domain.PlanInput{
		CategoryID:           e.categoryID("Salud"),
		Title:                title,
		Description:          "Descripción de prueba",
		StartDate:            startDate,
		DurationDays:         durationDays,
		Times:                times,
		Timezone:             "UTC",
		NudgeIntervalMinutes: interval,
		MaxNudges:            maxNudges,
	})
	if err != nil {
		e.t.Fatalf("crear plan: %v", err)
	}
	return plan
}

func (e *testEnv) runOnce() int {
	e.t.Helper()
	n, err := e.sched.RunOnce(context.Background())
	if err != nil {
		e.t.Fatalf("RunOnce: %v", err)
	}
	return n
}

func TestSchedulerInitialNudgesAndCompletion(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC))
	plan := env.createPlan("Tomar pastilla", "2026-12-17", 2, []string{"09:00"}, 3, 30)
	if len(plan.Occurrences) != 2 {
		t.Fatalf("se esperaban 2 actividades, got %d", len(plan.Occurrences))
	}
	firstID := plan.Occurrences[0].ID

	if n := env.runOnce(); n != 0 {
		t.Fatalf("antes de la hora no debe enviar, procesó %d", n)
	}

	env.now = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("a las 09:00 debe enviar el aviso inicial, procesó %d", n)
	}
	env.now = time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("a las 09:30 debe enviar el primer reaviso, procesó %d", n)
	}
	sent := env.channel.Sent()
	if len(sent) != 2 || sent[0].attempt != 0 || sent[1].attempt != 1 {
		t.Fatalf("envíos inesperados: %+v", sent)
	}
	if sent[0].destination != env.chatID || sent[0].occurrence != firstID {
		t.Fatalf("destino/ocurrencia inesperados: %+v", sent[0])
	}

	if _, err := env.svc.CompleteOccurrence(ctx, env.user.ID, firstID, "web"); err != nil {
		t.Fatalf("marcar hecha: %v", err)
	}
	env.now = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if n := env.runOnce(); n != 0 {
		t.Fatalf("tras marcarla hecha no debe reavisar, procesó %d", n)
	}

	// Al día siguiente, la segunda actividad vuelve a empezar su ciclo.
	env.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("la segunda actividad debe avisarse, procesó %d", n)
	}
	sent = env.channel.Sent()
	if len(sent) != 3 || sent[2].attempt != 0 || sent[2].occurrence != plan.Occurrences[1].ID {
		t.Fatalf("envíos finales inesperados: %+v", sent)
	}
}

func TestSchedulerRespectsNudgeLimitAndQuietHours(t *testing.T) {
	env := newTestEnv(t, time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC))
	env.createPlan("Dormir", "2026-12-17", 1, []string{"21:00"}, 3, 30)

	env.now = time.Date(2026, 12, 17, 21, 0, 0, 0, time.UTC)
	env.runOnce()
	env.now = time.Date(2026, 12, 17, 21, 30, 0, 0, time.UTC)
	env.runOnce()
	// 22:00 y 22:30 caen en horas de silencio (22:00–07:00) y se omiten.
	env.now = time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("el trabajo de 22:00 debe procesarse (omitido), procesó %d", n)
	}
	env.now = time.Date(2026, 12, 17, 22, 30, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("el trabajo de 22:30 debe procesarse (omitido), procesó %d", n)
	}
	sent := env.channel.Sent()
	if len(sent) != 2 {
		t.Fatalf("solo debían enviarse aviso inicial y primer reaviso, got %d: %+v", len(sent), sent)
	}
	if sent[0].attempt != 0 || sent[1].attempt != 1 {
		t.Fatalf("intentos inesperados: %+v", sent)
	}
}

func TestSchedulerNextOccurrenceSupersedesOlderNudges(t *testing.T) {
	env := newTestEnv(t, time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC))
	plan := env.createPlan("Doble horario", "2026-12-17", 1, []string{"09:00", "10:00"}, 3, 30)
	if len(plan.Occurrences) != 2 {
		t.Fatalf("se esperaban 2 actividades, got %d", len(plan.Occurrences))
	}

	env.now = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	env.runOnce()
	env.now = time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	env.runOnce()
	// A las 10:00 vencen el 3.er aviso de la actividad de 09:00 y el aviso inicial
	// de la de 10:00. El inicial debe cancelar el reaviso anterior.
	env.now = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	// Se procesan ambos trabajos vencidos, pero el reaviso anterior queda cancelado
	// y no se envía.
	env.runOnce()
	sent := env.channel.Sent()
	if len(sent) != 3 {
		t.Fatalf("se esperaban 3 mensajes, got %d: %+v", len(sent), sent)
	}
	if sent[2].occurrence != plan.Occurrences[1].ID || sent[2].attempt != 0 {
		t.Fatalf("el tercer mensaje debe ser el inicial de la segunda actividad: %+v", sent[2])
	}
}

func TestSchedulerRetriesRateLimitAndMarksBlockedChat(t *testing.T) {
	env := newTestEnv(t, time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC))
	env.createPlan("Reintento", "2026-12-17", 1, []string{"09:00"}, 0, 30)

	env.channel.failures = []error{&notify.SendError{RetryAfter: 5 * time.Second, Err: errors.New("telegram API 429: Too Many Requests")}}
	env.now = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("el trabajo fallido debe procesarse, procesados %d", n)
	}
	if len(env.channel.Sent()) != 0 {
		t.Fatal("no debía enviarse en el primer intento")
	}
	if n := env.runOnce(); n != 0 {
		t.Fatal("no debe reintentarse antes de retry_after")
	}
	env.now = time.Date(2026, 12, 17, 9, 0, 5, 0, time.UTC)
	if n := env.runOnce(); n != 1 {
		t.Fatalf("debe reintentarse tras retry_after, procesados %d", n)
	}
	if len(env.channel.Sent()) != 1 {
		t.Fatal("debía enviarse el aviso tras el reintento")
	}

	// Nuevo plan para probar un chat bloqueado (403).
	env.now = time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	env.createPlan("Bloqueado", "2026-12-18", 1, []string{"09:00"}, 0, 30)
	env.channel.failures = []error{&notify.SendError{Permanent: true, Disconnect: true, Err: errors.New("telegram API 403: Forbidden: bot was blocked by the user")}}
	env.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	env.runOnce()
	user, err := env.svc.GetUser(context.Background(), env.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if user.TelegramConnected || user.TelegramStatus != domain.ConnectionNeedsAttention {
		t.Fatalf("la conexión debe quedar marcada como needs_attention: %+v", user)
	}
}
