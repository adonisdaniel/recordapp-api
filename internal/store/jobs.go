package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

func (s *Store) InsertJobs(ctx context.Context, jobs []domain.NotificationJob) error {
	const chunkSize = 40
	for start := 0; start < len(jobs); start += chunkSize {
		end := min(start+chunkSize, len(jobs))
		chunk := jobs[start:end]
		placeholders := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)*8)
		for _, j := range chunk {
			placeholders = append(placeholders, "(?, ?, ?, ?, ?, ?, ?, ?, ?)")
			args = append(args, j.ID, j.OccurrenceID, j.UserID, j.Channel, j.Kind, j.AttemptNo, j.DueAt, domain.JobPending, 0)
		}
		query := `INSERT INTO notification_jobs (id, occurrence_id, user_id, channel, kind, attempt_no, due_at, status, send_attempts) VALUES ` + strings.Join(placeholders, ", ")
		if _, err := s.q.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

// ClaimDueJobs leases pending (or stale claimed) jobs so a single scheduler
// worker processes each job. Initial notifications are returned before nudges.
func (s *Store) ClaimDueJobs(ctx context.Context, now time.Time, lease time.Duration, limit int, claimToken string) ([]domain.NotificationJob, error) {
	nowStr := domain.FormatTime(now)
	leaseStr := domain.FormatTime(now.Add(lease))
	query := `
		UPDATE notification_jobs
		SET status = 'claimed', claim_token = ?, claimed_at = ?, lease_expires_at = ?
		WHERE id IN (
			SELECT id FROM notification_jobs
			WHERE (status = 'pending' AND due_at <= ?)
			   OR (status = 'claimed' AND lease_expires_at <= ?)
			ORDER BY due_at ASC, id ASC
			LIMIT ?
		)
		AND ((status = 'pending' AND due_at <= ?) OR (status = 'claimed' AND lease_expires_at <= ?))
		RETURNING id, occurrence_id, user_id, channel, kind, attempt_no, due_at, status, send_attempts`

	rows, err := s.q.QueryContext(ctx, query, claimToken, nowStr, leaseStr, nowStr, nowStr, limit, nowStr, nowStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := make([]domain.NotificationJob, 0)
	for rows.Next() {
		var j domain.NotificationJob
		j.ClaimToken = claimToken
		if err := rows.Scan(&j.ID, &j.OccurrenceID, &j.UserID, &j.Channel, &j.Kind, &j.AttemptNo, &j.DueAt, &j.Status, &j.SendAttempts); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		if (jobs[i].Kind == "initial") != (jobs[j].Kind == "initial") {
			return jobs[i].Kind == "initial"
		}
		if jobs[i].DueAt != jobs[j].DueAt {
			return jobs[i].DueAt < jobs[j].DueAt
		}
		return jobs[i].ID < jobs[j].ID
	})
	return jobs, nil
}

func (s *Store) GetJobState(ctx context.Context, id string) (status, claimToken string, err error) {
	var token sql.NullString
	err = s.q.QueryRowContext(ctx, `SELECT status, claim_token FROM notification_jobs WHERE id = ?`, id).Scan(&status, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	return status, token.String, nil
}

func (s *Store) MarkJobSent(ctx context.Context, id, claimToken, providerMessageID string, now time.Time) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs
		 SET status = 'sent', provider_message_id = ?, sent_at = ?, send_attempts = send_attempts + 1,
		     last_error = '', claim_token = NULL, lease_expires_at = NULL
		 WHERE id = ? AND status = 'claimed' AND claim_token = ?`,
		providerMessageID, domain.FormatTime(now), id, claimToken,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (s *Store) RescheduleJob(ctx context.Context, id, claimToken string, dueAt time.Time, errMsg string) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs
		 SET status = 'pending', due_at = ?, send_attempts = send_attempts + 1, last_error = ?,
		     claim_token = NULL, claimed_at = NULL, lease_expires_at = NULL
		 WHERE id = ? AND status = 'claimed' AND claim_token = ?`,
		domain.FormatTime(dueAt), truncateError(errMsg), id, claimToken,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (s *Store) FailJob(ctx context.Context, id, claimToken, errMsg string) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs
		 SET status = 'failed', send_attempts = send_attempts + 1, last_error = ?,
		     claim_token = NULL, lease_expires_at = NULL
		 WHERE id = ? AND status = 'claimed' AND claim_token = ?`,
		truncateError(errMsg), id, claimToken,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (s *Store) SkipClaimedJob(ctx context.Context, id, claimToken, reason string) (bool, error) {
	result, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs
		 SET status = 'skipped', last_error = ?, claim_token = NULL, lease_expires_at = NULL
		 WHERE id = ? AND status = 'claimed' AND claim_token = ?`,
		truncateError(reason), id, claimToken,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// CancelOlderNudges stops remaining nudges of earlier pending occurrences once
// a newer occurrence of the same plan becomes active.
func (s *Store) CancelOlderNudges(ctx context.Context, planID, currentOccurrenceID, currentScheduledAt string) error {
	_, err := s.q.ExecContext(ctx,
		`UPDATE notification_jobs
		 SET status = 'cancelled', last_error = 'superseded_by_next_occurrence', claim_token = NULL, lease_expires_at = NULL
		 WHERE attempt_no > 0
		   AND status IN ('pending', 'claimed')
		   AND occurrence_id IN (
		       SELECT id FROM occurrences
		       WHERE plan_id = ? AND id <> ? AND scheduled_at < ?
		   )`,
		planID, currentOccurrenceID, currentScheduledAt,
	)
	return err
}

func truncateError(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 500 {
		return message[:500]
	}
	return message
}
