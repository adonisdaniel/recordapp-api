package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

const planSelect = `
	SELECT p.id, p.category_id, c.name, c.color, c.icon,
		p.title, p.description, p.start_date, p.duration_days, p.timezone,
		p.nudge_interval_minutes, p.max_nudges, p.created_at, p.updated_at,
		(SELECT COUNT(*) FROM occurrences o WHERE o.plan_id = p.id) AS total_count,
		(SELECT COUNT(*) FROM occurrences o WHERE o.plan_id = p.id AND o.status = 'pending') AS pending_count,
		(SELECT COUNT(*) FROM occurrences o WHERE o.plan_id = p.id AND o.status = 'done') AS done_count,
		(SELECT COUNT(*) FROM occurrences o WHERE o.plan_id = p.id AND o.status = 'cancelled') AS cancelled_count,
		(SELECT COUNT(*) FROM occurrences o WHERE o.plan_id = p.id AND o.status = 'pending' AND o.scheduled_at < ?) AS overdue_count,
		(SELECT MIN(o.scheduled_at) FROM occurrences o WHERE o.plan_id = p.id AND o.status = 'pending' AND o.scheduled_at >= ?) AS next_occurrence_at
	FROM reminder_plans p
	JOIN categories c ON c.id = p.category_id`

func scanPlan(scanner interface{ Scan(...any) error }) (*domain.Plan, error) {
	var p domain.Plan
	var next sql.NullString
	err := scanner.Scan(
		&p.ID, &p.CategoryID, &p.Category.Name, &p.Category.Color, &p.Category.Icon,
		&p.Title, &p.Description, &p.StartDate, &p.DurationDays, &p.Timezone,
		&p.NudgeIntervalMinutes, &p.MaxNudges, &p.CreatedAt, &p.UpdatedAt,
		&p.Counts.Total, &p.Counts.Pending, &p.Counts.Done, &p.Counts.Cancelled, &p.Counts.Overdue, &next,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Category.ID = p.CategoryID
	if next.Valid {
		value := next.String
		p.NextOccurrenceAt = &value
	}
	p.Times = []string{}
	return &p, nil
}

func (s *Store) ListPlanTimes(ctx context.Context, planID string) ([]string, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT time FROM plan_times WHERE plan_id = ? ORDER BY position ASC, time ASC`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	times := make([]string, 0)
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		times = append(times, value)
	}
	return times, rows.Err()
}

func (s *Store) loadPlanTimes(ctx context.Context, plans []domain.Plan) error {
	for i := range plans {
		times, err := s.ListPlanTimes(ctx, plans[i].ID)
		if err != nil {
			return err
		}
		plans[i].Times = times
	}
	return nil
}

func (s *Store) ListPlans(ctx context.Context, userID, categoryID string, now time.Time) ([]domain.Plan, error) {
	nowStr := domain.FormatTime(now)
	query := planSelect + ` WHERE p.user_id = ?`
	args := []any{nowStr, nowStr, userID}
	if strings.TrimSpace(categoryID) != "" {
		query += ` AND p.category_id = ?`
		args = append(args, categoryID)
	}
	query += ` ORDER BY p.created_at DESC, p.id DESC`

	rows, err := s.q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	plans := make([]domain.Plan, 0)
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		plans = append(plans, *p)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadPlanTimes(ctx, plans); err != nil {
		return nil, err
	}
	return plans, nil
}

func (s *Store) GetPlan(ctx context.Context, userID, planID string, now time.Time) (*domain.Plan, error) {
	nowStr := domain.FormatTime(now)
	p, err := scanPlan(s.q.QueryRowContext(ctx,
		planSelect+` WHERE p.user_id = ? AND p.id = ?`, nowStr, nowStr, userID, planID,
	))
	if err != nil {
		return nil, err
	}
	times, err := s.ListPlanTimes(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	p.Times = times
	return p, nil
}

func (s *Store) insertPlanTimes(ctx context.Context, planID string, times []string) error {
	for i, ts := range times {
		if _, err := s.q.ExecContext(ctx,
			`INSERT INTO plan_times (plan_id, time, position) VALUES (?, ?, ?)`, planID, ts, i,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreatePlan(ctx context.Context, p *domain.Plan, userID string) error {
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO reminder_plans (id, user_id, category_id, title, description, start_date, duration_days, timezone, nudge_interval_minutes, max_nudges, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, userID, p.CategoryID, p.Title, p.Description, p.StartDate, p.DurationDays, p.Timezone,
		p.NudgeIntervalMinutes, p.MaxNudges, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		return err
	}
	return s.insertPlanTimes(ctx, p.ID, p.Times)
}

func (s *Store) UpdatePlan(ctx context.Context, p *domain.Plan, userID string) error {
	result, err := s.q.ExecContext(ctx,
		`UPDATE reminder_plans SET category_id = ?, title = ?, description = ?, start_date = ?, duration_days = ?, timezone = ?,
		 nudge_interval_minutes = ?, max_nudges = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		p.CategoryID, p.Title, p.Description, p.StartDate, p.DurationDays, p.Timezone,
		p.NudgeIntervalMinutes, p.MaxNudges, p.UpdatedAt, p.ID, userID,
	)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	if _, err := s.q.ExecContext(ctx, `DELETE FROM plan_times WHERE plan_id = ?`, p.ID); err != nil {
		return err
	}
	return s.insertPlanTimes(ctx, p.ID, p.Times)
}

// DeletePlan removes a plan together with its occurrences, jobs and times.
func (s *Store) DeletePlan(ctx context.Context, userID, planID string) error {
	return s.WithTx(ctx, func(tx *Store) error {
		var exists int
		if err := tx.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM reminder_plans WHERE id = ? AND user_id = ?`, planID, userID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		if _, err := tx.q.ExecContext(ctx,
			`DELETE FROM notification_jobs WHERE occurrence_id IN (SELECT id FROM occurrences WHERE plan_id = ?)`, planID,
		); err != nil {
			return err
		}
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM occurrences WHERE plan_id = ? AND user_id = ?`, planID, userID); err != nil {
			return err
		}
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM plan_times WHERE plan_id = ?`, planID); err != nil {
			return err
		}
		result, err := tx.q.ExecContext(ctx, `DELETE FROM reminder_plans WHERE id = ? AND user_id = ?`, planID, userID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrNotFound
		}
		return nil
	})
}
