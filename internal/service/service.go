package service

import (
	"context"
	"errors"
	"time"

	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/store"
)

type Service struct {
	Store        *store.Store
	Now          func() time.Time
	SessionTTL   time.Duration
	LinkTokenTTL time.Duration
}

func New(st *store.Store, now func() time.Time, sessionTTL, linkTokenTTL time.Duration) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{Store: st, Now: now, SessionTTL: sessionTTL, LinkTokenTTL: linkTokenTTL}
}

// enrichUser adds the Telegram connection state to a user DTO.
func (s *Service) enrichUser(ctx context.Context, u *domain.User) *domain.User {
	if u == nil {
		return nil
	}
	conn, err := s.Store.GetChannelConnection(ctx, u.ID, domain.ChannelTelegram)
	if err == nil {
		u.TelegramStatus = conn.Status
		u.TelegramConnected = conn.Status == domain.ConnectionConnected
	} else if !errors.Is(err, store.ErrNotFound) {
		// A read failure should not break authentication; the user simply appears
		// as not connected and the UI offers to link the chat again.
		u.TelegramConnected = false
	}
	return u
}

func (s *Service) GetUser(ctx context.Context, userID string) (*domain.User, error) {
	u, err := s.Store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.enrichUser(ctx, u), nil
}
