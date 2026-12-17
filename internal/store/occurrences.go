package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

type OccurrenceFilter struct {
	UserID     string
	Status     string
	PlanID     string
	CategoryID string
	Limit      int
}

const occurrenceSelect = `
	SELECT o.id, o.plan_id, o.user_id, p.title, p.description, p.timezone, p.duration_days, p.nudge_interval_minutes, p.max_nudges,
		c.id, c.name, c.color, c.icon,
		o.local_date, o.local_time, o.scheduled_at, o.status, o.completed_at, o.completed_via, o.cancelled_at
	FROM occurrences o
	JOIN reminder_plans p ON p.id = o.plan_id
	JOIN categories c ON c.id = p.category_id`

func scanOccurrence(scanner interface{ Scan(...any) error }) (*domain.Occurrence, error) {
	var o domain.Occurrence
	var completedAt, completedVia, cancelledAt sql.NullString
	err := scanner.Scan(
		&o.ID, &o.PlanID, &o.UserID, &o.PlanTitle, &o.PlanDescription, &o.PlanTimezone, &o.PlanDurationDays, &o.NudgeIntervalMinutes, &o.MaxNudges,
		&o.Category.ID, &o.Category.Name, &o.Category.Color, &o.Category.Icon,
		&o.LocalDate, &o.LocalTime, &o.ScheduledAt, &o.Status, &completedAt, &completedVia, &cancelledAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if completedAt.Valid {
		value := completedAt.String
		o.CompletedAt = &value
	}
	if completedVia.Valid {
		value := completedVia.String
		o.CompletedVia = &value
	}
	if cancelledAt.Valid {
		value := cancelledAt.String
		o.CancelledAt = &value
	}
	return &o, nil
}

func (s *Store) InsertOccurrences(ctx context.Context, occurrences []domain.Occurrence) error {
	const chunkSize = 30
	for start := 0; start < len(occurrences); start += chunkSize {
		end := min(start+chunkSize, len(occurrences))
		chunk := occurrences[start:end]
		placeholders := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)*8)
		for _, o := range chunk {
			placeholders = append(placeholders, "(?, ?, ?, ?, ?, ?, ?, ?)")
			args = append(args, o.ID, o.PlanID, o.UserID, o.LocalDate, o.LocalTime, o.ScheduledAt, domain.OccurrencePending, o.CreatedAt)
		}
		query := `INSERT INTO occurrences (id, plan_id, user_id, local_date, local_time, scheduled_at, status, created_at) VALUES ` + strings.Join(placeholders, ", ")
		if _, err := s.q.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListOccurrences(ctx context.Context, filter OccurrenceFilter) ([]domain.Occurrence, error) {
	query := occurrenceSelect + ` WHERE o.user_id = ?`
	args := []any{filter.UserID}
	if filter.Status != "" {
		query += ` AND o.status = ?`
		args = append(args, filter.Status)
	}
	if filter.PlanID != "" {
		query += ` AND o.plan_id = ?`
		args = append(args, filter.PlanID)
	}
	if filter.CategoryID != "" {
		query += ` AND p.category_id = ?`
		args = append(args, filter.CategoryID)
	}
	query += ` ORDER BY o.scheduled_at ASC, o.id ASC LIMIT ?`
	limit := filter.Limit
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	args = append(args, limit)

	rows, err := s.q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	occurrences := make([]domain.Occurrence, 0)
	for rows.Next() {
		o, err := scanOccurrence(rows)
		if err != nil {
			return nil, err
		}
		occurrences = append(occurrences, *o)
	}
	return occurrences, rows.Err()
}

func (s *Store) GetOccurrenceByID(ctx context.Context, id string) (*domain.Occurrence, error) {
	return scanOccurrence(s.q.QueryRowContext(ctx, occurrenceSelect+` WHERE o.id = ?`, id))
}

func (s *Store) GetOccurrence(ctx context.Context, userID, id string) (*domain.Occurrence, error) {
	return scanOccurrence(s.q.QueryRowContext(ctx, occurrenceSelect+` WHERE o.user_id = ? AND o.id = ?`, userID, id))
}

func (s *Store) MarkOccurrenceDone(ctx context.Context, id, userID, via string, now time.Time) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE occurrences SET status = 'done', completed_at = ?, completed_via = ? WHERE id = ? AND user_id = ? AND status = 'pending'`,
		domain.FormatTime(now), via, id, userID,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (s *Store) MarkOccurrenceCancelled(ctx context.Context, id, userID string, now time.Time) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE occurrences SET status = 'cancelled', cancelled_at = ? WHERE id = ? AND user_id = ? AND status = 'pending'`,
		domain.FormatTime(now), id, userID,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (s *Store) CancelOccurrenceJobs(ctx context.Context, occurrenceID, reason string) error {
	_, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs SET status = 'cancelled', last_error = ?
		 WHERE occurrence_id = ? AND status IN ('pending', 'claimed')`,
		reason, occurrenceID,
	)
	return err
}

// CancelPendingForPlan cancels every still-pending occurrence of a plan and
// their jobs. Completed occurrences are left untouched.
func (s *Store) CancelPendingForPlan(ctx context.Context, planID string, now time.Time) (int64, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE occurrences SET status = 'cancelled', cancelled_at = ? WHERE plan_id = ? AND status = 'pending'`,
		domain.FormatTime(now), planID,
	)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	_, err = s.q.ExecContext(ctx,
		`UPDATE notification_jobs SET status = 'cancelled', last_error = 'plan_updated'
		 WHERE status IN ('pending', 'claimed')
		   AND occurrence_id IN (SELECT id FROM occurrences WHERE plan_id = ? AND status = 'cancelled')`,
		planID,
	)
	return affected, err
}
