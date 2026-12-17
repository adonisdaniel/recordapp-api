package service

import (
	"context"
	"errors"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/store"
)

type OccurrenceQuery struct {
	Status     string
	PlanID     string
	CategoryID string
}

func (s *Service) ListOccurrences(ctx context.Context, userID string, q OccurrenceQuery) ([]domain.Occurrence, error) {
	switch q.Status {
	case "", domain.OccurrencePending, domain.OccurrenceDone, domain.OccurrenceCancelled:
	default:
		return nil, &domain.ValidationError{Field: "status", Message: "El estado solicitado no es válido."}
	}
	return s.Store.ListOccurrences(ctx, store.OccurrenceFilter{
		UserID:     userID,
		Status:     q.Status,
		PlanID:     q.PlanID,
		CategoryID: q.CategoryID,
		Limit:      5000,
	})
}

func (s *Service) CompleteOccurrence(ctx context.Context, userID, occurrenceID, via string) (*domain.Occurrence, error) {
	now := s.Now()
	var result *domain.Occurrence
	err := s.Store.WithTx(ctx, func(tx *store.Store) error {
		occ, err := tx.GetOccurrence(ctx, userID, occurrenceID)
		if err != nil {
			return err
		}
		if occ.Status == domain.OccurrenceDone {
			result = occ
			return nil
		}
		if occ.Status == domain.OccurrenceCancelled {
			return &domain.ConflictError{Message: "Esta actividad fue cancelada y no se puede marcar como realizada."}
		}
		changed, err := tx.MarkOccurrenceDone(ctx, occurrenceID, userID, via, now)
		if err != nil {
			return err
		}
		if changed {
			if err := tx.CancelOccurrenceJobs(ctx, occurrenceID, "occurrence_completed"); err != nil {
				return err
			}
		}
		updated, err := tx.GetOccurrence(ctx, userID, occurrenceID)
		if err != nil {
			return err
		}
		result = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CompleteOccurrenceAsTelegram marks an occurrence done on behalf of the
// Telegram user who pressed the inline button, enforcing ownership.
func (s *Service) CompleteOccurrenceAsTelegram(ctx context.Context, telegramUserID int64, occurrenceID string) (*domain.Occurrence, error) {
	occ, err := s.Store.GetOccurrenceByID(ctx, occurrenceID)
	if err != nil {
		return nil, err
	}
	user, err := s.Store.GetUserByTelegramID(ctx, telegramUserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.ErrForbidden
		}
		return nil, err
	}
	if occ.UserID != user.ID {
		return nil, store.ErrForbidden
	}
	return s.CompleteOccurrence(ctx, user.ID, occurrenceID, "telegram")
}

func (s *Service) SkipOccurrence(ctx context.Context, userID, occurrenceID string) (*domain.Occurrence, error) {
	now := s.Now()
	var result *domain.Occurrence
	err := s.Store.WithTx(ctx, func(tx *store.Store) error {
		occ, err := tx.GetOccurrence(ctx, userID, occurrenceID)
		if err != nil {
			return err
		}
		if occ.Status == domain.OccurrenceCancelled {
			result = occ
			return nil
		}
		if occ.Status == domain.OccurrenceDone {
			return &domain.ConflictError{Message: "Esta actividad ya está realizada."}
		}
		changed, err := tx.MarkOccurrenceCancelled(ctx, occurrenceID, userID, now)
		if err != nil {
			return err
		}
		if changed {
			if err := tx.CancelOccurrenceJobs(ctx, occurrenceID, "occurrence_skipped"); err != nil {
				return err
			}
		}
		updated, err := tx.GetOccurrence(ctx, userID, occurrenceID)
		if err != nil {
			return err
		}
		result = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
