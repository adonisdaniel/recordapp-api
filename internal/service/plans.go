package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/store"
)

type PreviewInput struct {
	StartDate    string   `json:"start_date"`
	DurationDays int      `json:"duration_days"`
	Times        []string `json:"times"`
	Timezone     string   `json:"timezone"`
}

func (s *Service) PreviewPlan(ctx context.Context, in PreviewInput) (*domain.Preview, error) {
	schedule, err := domain.ValidateAndNormalizeSchedule(domain.PlanInput{
		CategoryID:           "preview",
		Title:                "Vista previa",
		StartDate:            in.StartDate,
		DurationDays:         in.DurationDays,
		Times:                in.Times,
		Timezone:             in.Timezone,
		NudgeIntervalMinutes: 30,
		MaxNudges:            3,
	})
	if err != nil {
		return nil, err
	}
	all, future, err := domain.GenerateOccurrences(schedule, s.Now())
	if err != nil {
		return nil, err
	}
	preview := &domain.Preview{
		Total:       len(future),
		SkippedPast: len(all) - len(future),
		Occurrences: make([]domain.PreviewOccurrence, 0, len(future)),
	}
	for _, g := range future {
		preview.Occurrences = append(preview.Occurrences, domain.PreviewOccurrence{
			LocalDate:   g.LocalDate,
			LocalTime:   g.LocalTime,
			ScheduledAt: domain.FormatTime(g.ScheduledAt),
		})
	}
	return preview, nil
}

func (s *Service) ListPlans(ctx context.Context, userID, categoryID string) ([]domain.Plan, error) {
	return s.Store.ListPlans(ctx, userID, categoryID, s.Now())
}

func (s *Service) GetPlanDetail(ctx context.Context, userID, planID string) (*domain.Plan, error) {
	now := s.Now()
	plan, err := s.Store.GetPlan(ctx, userID, planID, now)
	if err != nil {
		return nil, err
	}
	occurrences, err := s.Store.ListOccurrences(ctx, store.OccurrenceFilter{
		UserID: userID,
		PlanID: planID,
		Limit:  5000,
	})
	if err != nil {
		return nil, err
	}
	plan.Occurrences = occurrences
	return plan, nil
}

func buildOccurrencesAndJobs(plan *domain.Plan, userID string, future []domain.GeneratedOccurrence, now time.Time) ([]domain.Occurrence, []domain.NotificationJob) {
	nowStr := domain.FormatTime(now)
	occurrences := make([]domain.Occurrence, 0, len(future))
	jobs := make([]domain.NotificationJob, 0, len(future)*(plan.MaxNudges+1))

	for _, g := range future {
		occID := uuid.NewString()
		occurrences = append(occurrences, domain.Occurrence{
			ID:          occID,
			PlanID:      plan.ID,
			UserID:      userID,
			LocalDate:   g.LocalDate,
			LocalTime:   g.LocalTime,
			ScheduledAt: domain.FormatTime(g.ScheduledAt),
			CreatedAt:   nowStr,
		})
		for attempt := 0; attempt <= plan.MaxNudges; attempt++ {
			kind := "nudge"
			if attempt == 0 {
				kind = "initial"
			}
			due := g.ScheduledAt.Add(time.Duration(attempt*plan.NudgeIntervalMinutes) * time.Minute)
			jobs = append(jobs, domain.NotificationJob{
				ID:           uuid.NewString(),
				OccurrenceID: occID,
				UserID:       userID,
				Channel:      domain.ChannelTelegram,
				Kind:         kind,
				AttemptNo:    attempt,
				DueAt:        domain.FormatTime(due),
			})
		}
	}
	return occurrences, jobs
}

func (s *Service) CreatePlan(ctx context.Context, userID string, in domain.PlanInput) (*domain.Plan, error) {
	now := s.Now()
	normalized, err := domain.ValidateAndNormalizeSchedule(in)
	if err != nil {
		return nil, err
	}
	category, err := s.Store.GetCategory(ctx, userID, normalized.CategoryID, now)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &domain.ValidationError{Field: "category_id", Message: "La categoría seleccionada no existe."}
		}
		return nil, err
	}
	if domain.StartDateIsPast(normalized.StartDate, normalized.Timezone, now) {
		return nil, &domain.ValidationError{Field: "start_date", Message: "La fecha de inicio no puede ser anterior a hoy."}
	}
	_, future, err := domain.GenerateOccurrences(normalized, now)
	if err != nil {
		return nil, err
	}
	if len(future) == 0 {
		return nil, &domain.ValidationError{Field: "times", Message: "Con esos horarios ya no queda ninguna actividad futura. Elige una hora posterior o una fecha de inicio más lejana."}
	}

	nowStr := domain.FormatTime(now)
	plan := &domain.Plan{
		ID:                   uuid.NewString(),
		CategoryID:           category.ID,
		Category:             domain.CategoryRef{ID: category.ID, Name: category.Name, Color: category.Color, Icon: category.Icon},
		Title:                normalized.Title,
		Description:          normalized.Description,
		StartDate:            normalized.StartDate,
		DurationDays:         normalized.DurationDays,
		Times:                normalized.Times,
		Timezone:             normalized.Timezone,
		NudgeIntervalMinutes: normalized.NudgeIntervalMinutes,
		MaxNudges:            normalized.MaxNudges,
		CreatedAt:            nowStr,
		UpdatedAt:            nowStr,
	}

	occurrences, jobs := buildOccurrencesAndJobs(plan, userID, future, now)
	err = s.Store.WithTx(ctx, func(tx *store.Store) error {
		if err := tx.CreatePlan(ctx, plan, userID); err != nil {
			return err
		}
		if err := tx.InsertOccurrences(ctx, occurrences); err != nil {
			return err
		}
		return tx.InsertJobs(ctx, jobs)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPlanDetail(ctx, userID, plan.ID)
}

func scheduleChanged(existing *domain.Plan, normalized domain.PlanInput) bool {
	return existing.StartDate != normalized.StartDate ||
		existing.DurationDays != normalized.DurationDays ||
		existing.Timezone != normalized.Timezone ||
		existing.NudgeIntervalMinutes != normalized.NudgeIntervalMinutes ||
		existing.MaxNudges != normalized.MaxNudges ||
		!slices.Equal(existing.Times, normalized.Times)
}

func (s *Service) UpdatePlan(ctx context.Context, userID, planID string, in domain.PlanInput) (*domain.Plan, error) {
	now := s.Now()
	existing, err := s.Store.GetPlan(ctx, userID, planID, now)
	if err != nil {
		return nil, err
	}
	normalized, err := domain.ValidateAndNormalizeSchedule(in)
	if err != nil {
		return nil, err
	}
	category, err := s.Store.GetCategory(ctx, userID, normalized.CategoryID, now)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &domain.ValidationError{Field: "category_id", Message: "La categoría seleccionada no existe."}
		}
		return nil, err
	}

	changed := scheduleChanged(existing, normalized)
	var future []domain.GeneratedOccurrence
	if changed {
		_, future, err = domain.GenerateOccurrences(normalized, now)
		if err != nil {
			return nil, err
		}
		if len(future) == 0 {
			return nil, &domain.ValidationError{Field: "times", Message: "El nuevo horario ya no genera ninguna actividad futura. Ajusta las horas o la fecha de inicio."}
		}
	}

	existing.CategoryID = category.ID
	existing.Category = domain.CategoryRef{ID: category.ID, Name: category.Name, Color: category.Color, Icon: category.Icon}
	existing.Title = normalized.Title
	existing.Description = normalized.Description
	existing.StartDate = normalized.StartDate
	existing.DurationDays = normalized.DurationDays
	existing.Times = normalized.Times
	existing.Timezone = normalized.Timezone
	existing.NudgeIntervalMinutes = normalized.NudgeIntervalMinutes
	existing.MaxNudges = normalized.MaxNudges
	existing.UpdatedAt = domain.FormatTime(now)

	var occurrences []domain.Occurrence
	var jobs []domain.NotificationJob
	if changed {
		occurrences, jobs = buildOccurrencesAndJobs(existing, userID, future, now)
	}

	err = s.Store.WithTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdatePlan(ctx, existing, userID); err != nil {
			return err
		}
		if !changed {
			return nil
		}
		if _, err := tx.CancelPendingForPlan(ctx, planID, now); err != nil {
			return err
		}
		if err := tx.InsertOccurrences(ctx, occurrences); err != nil {
			return err
		}
		return tx.InsertJobs(ctx, jobs)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPlanDetail(ctx, userID, planID)
}

func (s *Service) DeletePlan(ctx context.Context, userID, planID string) error {
	return s.Store.DeletePlan(ctx, userID, planID)
}
