package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
)

const categorySelect = `
	SELECT c.id, c.name, c.color, c.icon, c.position, c.created_at, c.updated_at,
		(SELECT COUNT(*) FROM reminder_plans p WHERE p.category_id = c.id) AS plans_count,
		(SELECT COUNT(*) FROM occurrences o JOIN reminder_plans p ON p.id = o.plan_id
		  WHERE p.category_id = c.id AND o.status = 'pending') AS pending_count,
		(SELECT COUNT(*) FROM occurrences o JOIN reminder_plans p ON p.id = o.plan_id
		  WHERE p.category_id = c.id AND o.status = 'pending' AND o.scheduled_at < ?) AS overdue_count
	FROM categories c`

func scanCategory(scanner interface{ Scan(...any) error }) (*domain.Category, error) {
	var c domain.Category
	err := scanner.Scan(
		&c.ID, &c.Name, &c.Color, &c.Icon, &c.Position, &c.CreatedAt, &c.UpdatedAt,
		&c.Counts.Plans, &c.Counts.Pending, &c.Counts.Overdue,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) ListCategories(ctx context.Context, userID string, now time.Time) ([]domain.Category, error) {
	rows, err := s.q.QueryContext(ctx,
		categorySelect+` WHERE c.user_id = ? ORDER BY c.position ASC, lower(c.name) ASC`,
		domain.FormatTime(now), userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	categories := make([]domain.Category, 0)
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		categories = append(categories, *c)
	}
	return categories, rows.Err()
}

func (s *Store) GetCategory(ctx context.Context, userID, id string, now time.Time) (*domain.Category, error) {
	return scanCategory(s.q.QueryRowContext(ctx,
		categorySelect+` WHERE c.user_id = ? AND c.id = ?`,
		domain.FormatTime(now), userID, id,
	))
}

func (s *Store) CreateCategory(ctx context.Context, userID, name, color, icon string, now time.Time) (*domain.Category, error) {
	nowStr := domain.FormatTime(now)
	var nextPosition int
	if err := s.q.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), -1) + 1 FROM categories WHERE user_id = ?`, userID,
	).Scan(&nextPosition); err != nil {
		return nil, err
	}
	c := &domain.Category{
		ID:        newID(),
		Name:      name,
		Color:     color,
		Icon:      icon,
		Position:  nextPosition,
		CreatedAt: nowStr,
		UpdatedAt: nowStr,
	}
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO categories (id, user_id, name, color, icon, position, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, userID, c.Name, c.Color, c.Icon, c.Position, c.CreatedAt, c.UpdatedAt,
	)
	if isUniqueViolation(err) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// InsertCategory inserts a category with a precomputed ID and position.
func (s *Store) InsertCategory(ctx context.Context, userID string, c *domain.Category) error {
	_, err := s.q.ExecContext(ctx,
		`INSERT INTO categories (id, user_id, name, color, icon, position, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, userID, c.Name, c.Color, c.Icon, c.Position, c.CreatedAt, c.UpdatedAt,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) UpdateCategory(ctx context.Context, userID, id, name, color, icon string, now time.Time) error {
	result, err := s.q.ExecContext(ctx,
		`UPDATE categories SET name = ?, color = ?, icon = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		name, color, icon, domain.FormatTime(now), id, userID,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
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

func (s *Store) CountPlansInCategory(ctx context.Context, userID, categoryID string) (int, error) {
	var count int
	err := s.q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM reminder_plans WHERE user_id = ? AND category_id = ?`, userID, categoryID,
	).Scan(&count)
	return count, err
}

func (s *Store) DeleteCategory(ctx context.Context, userID, id string) error {
	result, err := s.q.ExecContext(ctx, `DELETE FROM categories WHERE id = ? AND user_id = ?`, id, userID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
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
