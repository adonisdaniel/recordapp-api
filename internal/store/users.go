package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

const userColumns = `id, telegram_user_id, telegram_username, first_name, last_name, timezone, quiet_start, quiet_end, created_at, updated_at`

func scanUser(scanner interface{ Scan(...any) error }) (*domain.User, error) {
	var u domain.User
	err := scanner.Scan(&u.ID, &u.TelegramUserID, &u.TelegramUsername, &u.FirstName, &u.LastName, &u.Timezone, &u.QuietStart, &u.QuietEnd, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	return scanUser(s.q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

func (s *Store) GetUserByTelegramID(ctx context.Context, telegramUserID int64) (*domain.User, error) {
	return scanUser(s.q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE telegram_user_id = ?`, telegramUserID))
}

func (s *Store) CreateUser(ctx context.Context, u *domain.User) error {
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO users (id, telegram_user_id, telegram_username, first_name, last_name, timezone, quiet_start, quiet_end, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.TelegramUserID, u.TelegramUsername, u.FirstName, u.LastName, u.Timezone, u.QuietStart, u.QuietEnd, u.CreatedAt, u.UpdatedAt,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) UpdateTelegramProfile(ctx context.Context, id, username, firstName, lastName, now string) error {
	_, err := s.q.ExecContext(ctx,
		`UPDATE users SET telegram_username = ?, first_name = ?, last_name = ?, updated_at = ? WHERE id = ?`,
		username, firstName, lastName, now, id,
	)
	return err
}

func (s *Store) UpdateUserSettings(ctx context.Context, id, timezone, quietStart, quietEnd, now string) error {
	result, err := s.q.ExecContext(ctx,
		`UPDATE users SET timezone = ?, quiet_start = ?, quiet_end = ?, updated_at = ? WHERE id = ?`,
		timezone, quietStart, quietEnd, now, id,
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
	return nil
}

func (s *Store) CreateSession(ctx context.Context, tokenHash, userID, kind string, expiresAt time.Time, now time.Time) error {
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, kind, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		tokenHash, userID, kind, domain.FormatTime(expiresAt), domain.FormatTime(now),
	)
	return err
}

func (s *Store) GetUserBySessionTokenHash(ctx context.Context, tokenHash string, now time.Time) (*domain.User, error) {
	u, err := scanUser(s.q.QueryRowContext(ctx,
		`SELECT u.id, u.telegram_user_id, u.telegram_username, u.first_name, u.last_name, u.timezone, u.quiet_start, u.quiet_end, u.created_at, u.updated_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, domain.FormatTime(now),
	))
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) CreateLinkToken(ctx context.Context, tokenHash, userID string, expiresAt, now time.Time) error {
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO link_tokens (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		tokenHash, userID, domain.FormatTime(expiresAt), domain.FormatTime(now),
	)
	return err
}

// ConsumeLinkToken atomically marks a link token as used and returns its owner.
func (s *Store) ConsumeLinkToken(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	var userID, expiresAt string
	var usedAt sql.NullString
	err := s.q.QueryRowContext(ctx,
		`SELECT user_id, expires_at, used_at FROM link_tokens WHERE token_hash = ?`, tokenHash,
	).Scan(&userID, &expiresAt, &usedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidToken
	}
	if err != nil {
		return "", err
	}
	if usedAt.Valid {
		return "", ErrInvalidToken
	}
	expires, err := domain.ParseTime(expiresAt)
	if err != nil || !expires.After(now) {
		return "", ErrTokenExpired
	}
	result, err := s.q.ExecContext(ctx,
		`UPDATE link_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`,
		domain.FormatTime(now), tokenHash,
	)
	if err != nil {
		return "", err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if affected == 0 {
		return "", ErrInvalidToken
	}
	return userID, nil
}

const connectionColumns = `id, user_id, channel, external_id, username, status, created_at, updated_at`

func scanConnection(scanner interface{ Scan(...any) error }) (*domain.ChannelConnection, error) {
	var c domain.ChannelConnection
	err := scanner.Scan(&c.ID, &c.UserID, &c.Channel, &c.ExternalID, &c.Username, &c.Status, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) GetChannelConnection(ctx context.Context, userID, channel string) (*domain.ChannelConnection, error) {
	return scanConnection(s.q.QueryRowContext(ctx,
		`SELECT `+connectionColumns+` FROM channel_connections WHERE user_id = ? AND channel = ?`, userID, channel,
	))
}

// GetChannelConnectionByExternalID finds the user linked to an external chat.
func (s *Store) GetChannelConnectionByExternalID(ctx context.Context, channel, externalID string) (*domain.ChannelConnection, error) {
	return scanConnection(s.q.QueryRowContext(ctx,
		`SELECT `+connectionColumns+` FROM channel_connections WHERE channel = ? AND external_id = ?`, channel, externalID,
	))
}

// UpsertChannelConnection creates or refreshes a user's destination for a channel.
func (s *Store) UpsertChannelConnection(ctx context.Context, userID, channel, externalID, username, status string, now time.Time) error {
	nowStr := domain.FormatTime(now)
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO channel_connections (id, user_id, channel, external_id, username, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(user_id, channel) DO UPDATE SET
		   external_id = excluded.external_id,
		   username = excluded.username,
		   status = excluded.status,
		   updated_at = excluded.updated_at`,
		newID(), userID, channel, externalID, username, status, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) MarkChannelNeedsAttention(ctx context.Context, userID, channel string, now time.Time) error {
	_, err := s.q.ExecContext(ctx,
		`UPDATE channel_connections SET status = ?, updated_at = ? WHERE user_id = ? AND channel = ?`,
		domain.ConnectionNeedsAttention, domain.FormatTime(now), userID, channel,
	)
	return err
}

func (s *Store) DeleteChannelConnection(ctx context.Context, userID, channel string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM channel_connections WHERE user_id = ? AND channel = ?`, userID, channel)
	return err
}
