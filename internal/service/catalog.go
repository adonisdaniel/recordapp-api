package service

import (
	"context"
	"errors"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/store"
)

func (s *Service) ListCategories(ctx context.Context, userID string) ([]domain.Category, error) {
	return s.Store.ListCategories(ctx, userID, s.Now())
}

func (s *Service) CreateCategory(ctx context.Context, userID string, in domain.CategoryInput) (*domain.Category, error) {
	name, color, icon, err := domain.ValidateCategoryInput(in.Name, in.Color, in.Icon)
	if err != nil {
		return nil, err
	}
	c, err := s.Store.CreateCategory(ctx, userID, name, color, icon, s.Now())
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, &domain.ConflictError{Message: "Ya existe una categoría con ese nombre."}
		}
		return nil, err
	}
	return c, nil
}

func (s *Service) UpdateCategory(ctx context.Context, userID, categoryID string, in domain.CategoryInput) (*domain.Category, error) {
	name, color, icon, err := domain.ValidateCategoryInput(in.Name, in.Color, in.Icon)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	if err := s.Store.UpdateCategory(ctx, userID, categoryID, name, color, icon, now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, &domain.ConflictError{Message: "Ya existe una categoría con ese nombre."}
		}
		return nil, err
	}
	return s.Store.GetCategory(ctx, userID, categoryID, now)
}

func (s *Service) DeleteCategory(ctx context.Context, userID, categoryID string) error {
	if _, err := s.Store.GetCategory(ctx, userID, categoryID, s.Now()); err != nil {
		return err
	}
	count, err := s.Store.CountPlansInCategory(ctx, userID, categoryID)
	if err != nil {
		return err
	}
	if count > 0 {
		return &domain.ConflictError{Message: "La categoría tiene recordatorios. Muévelos o elimínalos antes de borrarla."}
	}
	return s.Store.DeleteCategory(ctx, userID, categoryID)
}
