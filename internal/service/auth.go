package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/store"
)

var ErrBotNotConfigured = errors.New("el bot de Telegram no está configurado")

type TelegramIdentity struct {
	UserID    int64
	Username  string
	FirstName string
	LastName  string
}

type defaultCategory struct {
	name  string
	color string
	icon  string
}

var defaultCategories = []defaultCategory{
	{name: "Salud", color: "#dc2626", icon: "heart"},
	{name: "Hogar", color: "#d97706", icon: "home"},
	{name: "Hobbies", color: "#7c3aed", icon: "sparkles"},
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomToken(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// AuthenticateTelegram creates or updates the user for a verified Telegram
// identity, optionally links the private chat, and returns a fresh session.
func (s *Service) AuthenticateTelegram(ctx context.Context, identity TelegramIdentity, kind string, linkChat bool) (*domain.User, string, error) {
	now := s.Now()
	nowStr := domain.FormatTime(now)
	var userID, sessionToken string

	err := s.Store.WithTx(ctx, func(tx *store.Store) error {
		user, err := tx.GetUserByTelegramID(ctx, identity.UserID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			user = &domain.User{
				ID:               uuid.NewString(),
				TelegramUserID:   identity.UserID,
				TelegramUsername: identity.Username,
				FirstName:        identity.FirstName,
				LastName:         identity.LastName,
				Timezone:         "",
				QuietStart:       "22:00",
				QuietEnd:         "07:00",
				CreatedAt:        nowStr,
				UpdatedAt:        nowStr,
			}
			if err := tx.CreateUser(ctx, user); err != nil {
				return err
			}
			for i, dc := range defaultCategories {
				c := &domain.Category{
					ID:        uuid.NewString(),
					Name:      dc.name,
					Color:     dc.color,
					Icon:      dc.icon,
					Position:  i,
					CreatedAt: nowStr,
					UpdatedAt: nowStr,
				}
				if err := tx.InsertCategory(ctx, user.ID, c); err != nil {
					return err
				}
			}
		case err != nil:
			return err
		default:
			if err := tx.UpdateTelegramProfile(ctx, user.ID, identity.Username, identity.FirstName, identity.LastName, nowStr); err != nil {
				return err
			}
			user.TelegramUsername = identity.Username
			user.FirstName = identity.FirstName
			user.LastName = identity.LastName
			user.UpdatedAt = nowStr
		}

		if linkChat {
			if err := tx.UpsertChannelConnection(ctx, user.ID, domain.ChannelTelegram,
				strconv.FormatInt(identity.UserID, 10), identity.Username, domain.ConnectionConnected, now); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return &domain.ConflictError{Message: "Este chat de Telegram ya está vinculado a otra cuenta."}
				}
				return err
			}
		}

		sessionToken, err = randomToken(32)
		if err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, hashToken(sessionToken), user.ID, kind, now.Add(s.SessionTTL), now); err != nil {
			return err
		}
		userID = user.ID
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	return user, sessionToken, nil
}

func (s *Service) UserFromToken(ctx context.Context, rawToken string) (*domain.User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return nil, store.ErrInvalidToken
	}
	u, err := s.Store.GetUserBySessionTokenHash(ctx, hashToken(rawToken), s.Now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.ErrInvalidToken
		}
		return nil, err
	}
	return s.enrichUser(ctx, u), nil
}

func (s *Service) Logout(ctx context.Context, rawToken string) error {
	return s.Store.DeleteSession(ctx, hashToken(rawToken))
}

type SettingsInput struct {
	Timezone   string `json:"timezone"`
	QuietStart string `json:"quiet_start"`
	QuietEnd   string `json:"quiet_end"`
}

func (s *Service) UpdateSettings(ctx context.Context, userID string, in SettingsInput) (*domain.User, error) {
	timezone := strings.TrimSpace(in.Timezone)
	quietStart := strings.TrimSpace(in.QuietStart)
	quietEnd := strings.TrimSpace(in.QuietEnd)
	if timezone == "" {
		return nil, &domain.ValidationError{Field: "timezone", Message: "La zona horaria es obligatoria."}
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, &domain.ValidationError{Field: "timezone", Message: "La zona horaria no es válida."}
	}
	if !domain.ValidClock(quietStart) || !domain.ValidClock(quietEnd) {
		return nil, &domain.ValidationError{Field: "quiet_hours", Message: "Las horas de silencio deben tener formato HH:MM."}
	}
	now := s.Now()
	if err := s.Store.UpdateUserSettings(ctx, userID, timezone, quietStart, quietEnd, domain.FormatTime(now)); err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

type LinkResult struct {
	DeepLink  string    `json:"deep_link"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) CreateTelegramLink(ctx context.Context, userID, botUsername string) (*LinkResult, error) {
	botUsername = strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if botUsername == "" {
		return nil, ErrBotNotConfigured
	}
	token, err := randomToken(24)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	expires := now.Add(s.LinkTokenTTL)
	if err := s.Store.CreateLinkToken(ctx, hashToken(token), userID, expires, now); err != nil {
		return nil, err
	}
	return &LinkResult{
		DeepLink:  fmt.Sprintf("https://t.me/%s?start=connect_%s", botUsername, token),
		ExpiresAt: expires,
	}, nil
}

// ConnectTelegramChat consumes a start parameter generated by the app and links
// the private chat to its owner.
func (s *Service) ConnectTelegramChat(ctx context.Context, startParam string, chatID int64, username string) (*domain.User, error) {
	if !strings.HasPrefix(startParam, "connect_") {
		return nil, store.ErrInvalidToken
	}
	token := strings.TrimPrefix(startParam, "connect_")
	if token == "" {
		return nil, store.ErrInvalidToken
	}
	now := s.Now()
	var userID string
	err := s.Store.WithTx(ctx, func(tx *store.Store) error {
		ownerID, err := tx.ConsumeLinkToken(ctx, hashToken(token), now)
		if err != nil {
			return err
		}
		userID = ownerID
		if err := tx.UpsertChannelConnection(ctx, ownerID, domain.ChannelTelegram,
			strconv.FormatInt(chatID, 10), username, domain.ConnectionConnected, now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return &domain.ConflictError{Message: "Este chat ya está vinculado a otra cuenta."}
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

func (s *Service) GetTelegramConnection(ctx context.Context, userID string) (*domain.ChannelConnection, error) {
	return s.Store.GetChannelConnection(ctx, userID, domain.ChannelTelegram)
}

func (s *Service) GetUserByTelegramID(ctx context.Context, telegramUserID int64) (*domain.User, error) {
	u, err := s.Store.GetUserByTelegramID(ctx, telegramUserID)
	if err != nil {
		return nil, err
	}
	return s.enrichUser(ctx, u), nil
}
