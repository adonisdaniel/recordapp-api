package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/notify"
	"github.com/recordapp/recordapp-api/internal/store"
)

const defaultMaxSendAttempts = 5

type Scheduler struct {
	Store           *store.Store
	Channel         notify.Channel
	Now             func() time.Time
	Interval        time.Duration
	Batch           int
	Lease           time.Duration
	MaxSendAttempts int
	AppURL          string
	Logger          *slog.Logger
}

func New(st *store.Store, channel notify.Channel, interval time.Duration, batch int, lease time.Duration, appURL string, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 20 * time.Second
	}
	if batch <= 0 {
		batch = 20
	}
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	return &Scheduler{
		Store:           st,
		Channel:         channel,
		Now:             time.Now,
		Interval:        interval,
		Batch:           batch,
		Lease:           lease,
		MaxSendAttempts: defaultMaxSendAttempts,
		AppURL:          appURL,
		Logger:          logger,
	}
}

// Run processes due jobs immediately and then on every tick until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	s.Logger.Info("scheduler iniciado", "interval", s.Interval.String())
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.RunOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.Logger.Error("error en el scheduler", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunOnce claims and processes one batch of due notification jobs.
func (s *Scheduler) RunOnce(ctx context.Context) (int, error) {
	now := s.Now()
	claimToken := uuid.NewString()
	jobs, err := s.Store.ClaimDueJobs(ctx, now, s.Lease, s.Batch, claimToken)
	if err != nil {
		return 0, fmt.Errorf("reclamar trabajos: %w", err)
	}
	processed := 0
	for i := range jobs {
		if ctx.Err() != nil {
			break
		}
		if err := s.processJob(ctx, &jobs[i], now); err != nil {
			s.Logger.Error("error procesando aviso", "job_id", jobs[i].ID, "error", err)
			continue
		}
		processed++
	}
	return processed, nil
}

func (s *Scheduler) processJob(ctx context.Context, job *domain.NotificationJob, now time.Time) error {
	// The job may have been superseded or cancelled after being claimed in this
	// batch (for example by the initial notification of the next occurrence).
	status, token, err := s.Store.GetJobState(ctx, job.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if status != domain.JobClaimed || token != job.ClaimToken {
		return nil
	}

	occ, err := s.Store.GetOccurrenceByID(ctx, job.OccurrenceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "occurrence_not_found")
			return skipErr
		}
		return err
	}
	if occ.Status != domain.OccurrencePending {
		_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "occurrence_not_pending")
		return skipErr
	}

	if job.Kind == "initial" {
		// A new occurrence starts: earlier pending occurrences of the same plan
		// stop nudging, even if this initial message cannot be delivered.
		if err := s.Store.CancelOlderNudges(ctx, occ.PlanID, occ.ID, occ.ScheduledAt); err != nil {
			s.Logger.Error("no se pudieron cancelar reavisos anteriores", "plan_id", occ.PlanID, "error", err)
		}
	}

	user, err := s.Store.GetUserByID(ctx, job.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "user_not_found")
			return skipErr
		}
		return err
	}

	if job.Kind == "nudge" && domain.IsQuietHours(now, user.Timezone, user.QuietStart, user.QuietEnd) {
		_, err := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "quiet_hours")
		return err
	}

	conn, err := s.Store.GetChannelConnection(ctx, user.ID, job.Channel)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "channel_not_connected")
			return skipErr
		}
		return err
	}
	if conn.Status != domain.ConnectionConnected {
		_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "channel_needs_attention")
		return skipErr
	}

	if s.Channel == nil || s.Channel.Name() != job.Channel {
		_, skipErr := s.Store.SkipClaimedJob(ctx, job.ID, job.ClaimToken, "channel_not_available")
		return skipErr
	}

	providerMessageID, sendErr := s.Channel.SendReminder(ctx, conn.ExternalID, notify.Reminder{
		Occurrence: occ,
		AttemptNo:  job.AttemptNo,
		AppURL:     s.AppURL,
	})
	if sendErr != nil {
		return s.handleSendError(ctx, job, user, sendErr, now)
	}
	// The message was already delivered. Persist that fact even if the request
	// context was cancelled meanwhile, to avoid an unnecessary duplicate when the
	// lease expires.
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	minOlder, err := s.Store.MarkJobSent(finalizeCtx, job.ID, job.ClaimToken, providerMessageID, now)
	if err != nil {
		return err
	}
	if !minOlder {
		s.Logger.Warn("aviso enviado pero el trabajo ya no estaba reclamado", "job_id", job.ID)
	}
	return nil
}

func (s *Scheduler) handleSendError(ctx context.Context, job *domain.NotificationJob, user *domain.User, sendErr error, now time.Time) error {
	if ctx.Err() != nil {
		// Leave the job claimed; its lease expires and another worker retries it.
		return ctx.Err()
	}
	attempts := job.SendAttempts + 1
	maxAttempts := s.MaxSendAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxSendAttempts
	}

	var classified *notify.SendError
	if errors.As(sendErr, &classified) {
		if classified.Permanent {
			if _, err := s.Store.FailJob(ctx, job.ID, job.ClaimToken, sendErr.Error()); err != nil {
				return err
			}
			if classified.Disconnect {
				if err := s.Store.MarkChannelNeedsAttention(ctx, user.ID, job.Channel, now); err != nil {
					return err
				}
			}
			return nil
		}
		if attempts >= maxAttempts {
			_, err := s.Store.FailJob(ctx, job.ID, job.ClaimToken, sendErr.Error())
			return err
		}
		delay := classified.RetryAfter
		if delay <= 0 {
			delay = backoff(attempts)
		}
		_, err := s.Store.RescheduleJob(ctx, job.ID, job.ClaimToken, now.Add(delay), sendErr.Error())
		return err
	}

	if attempts >= maxAttempts {
		_, err := s.Store.FailJob(ctx, job.ID, job.ClaimToken, sendErr.Error())
		return err
	}
	_, err := s.Store.RescheduleJob(ctx, job.ID, job.ClaimToken, now.Add(backoff(attempts)), sendErr.Error())
	return err
}

func backoff(attempt int) time.Duration {
	delay := 10 * time.Second
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= 5*time.Minute {
			return 5 * time.Minute
		}
	}
	return delay
}
