package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"visaflow/backend/core/internal/shared"

	"github.com/google/uuid"
)

const (
	sessionTTL   = 24 * time.Hour
	sessionBytes = 32
)

var ErrUnauthorized = errors.New("unauthorized")

type UserProfile struct {
	ID                  shared.ID
	TelegramUserID      int64
	TelegramDisplayName string
	HasCurrentConsent   bool
}

type ActiveSession struct {
	User      UserProfile
	ExpiresAt time.Time
}

type sessionStore interface {
	Start(ctx context.Context, user User, session Session) (ActiveSession, error)
	FindActive(ctx context.Context, tokenHash []byte, now time.Time) (ActiveSession, error)
	Revoke(ctx context.Context, tokenHash []byte, now time.Time) error
}

type AuthService struct {
	store    sessionStore
	telegram TelegramVerifier
	now      func() time.Time
}

func NewAuthService(store sessionStore, telegram TelegramVerifier, now func() time.Time) *AuthService {
	return &AuthService{store: store, telegram: telegram, now: now}
}

func (a *AuthService) Login(ctx context.Context, initData string) (ActiveSession, string, error) {
	now := a.now().UTC()
	user, err := a.telegram.verify(initData, now)
	if err != nil {
		return ActiveSession{}, "", err
	}

	userID, err := uuid.NewRandom()
	if err != nil {
		return ActiveSession{}, "", fmt.Errorf("generate user ID: %w", err)
	}
	sessionID, err := uuid.NewRandom()
	if err != nil {
		return ActiveSession{}, "", fmt.Errorf("generate session ID: %w", err)
	}
	var token [sessionBytes]byte
	if _, err := rand.Read(token[:]); err != nil {
		return ActiveSession{}, "", fmt.Errorf("generate session token: %w", err)
	}
	hash := sha256.Sum256(token[:])

	user.ID = shared.ID(userID.String())
	user.Role = RoleApplicant
	user.CreatedAt = now
	user.UpdatedAt = now
	active, err := a.store.Start(ctx, user, Session{
		ID:        shared.ID(sessionID.String()),
		TokenHash: hash[:],
		CreatedAt: now,
		ExpiresAt: now.Add(sessionTTL),
	})
	if err != nil {
		return ActiveSession{}, "", err
	}
	return active, base64.RawURLEncoding.EncodeToString(token[:]), nil
}

func (a *AuthService) Authenticate(ctx context.Context, token string) (UserProfile, error) {
	hash, err := sessionTokenHash(token)
	if err != nil {
		return UserProfile{}, err
	}
	session, err := a.store.FindActive(ctx, hash[:], a.now().UTC())
	if err != nil {
		return UserProfile{}, err
	}
	if session.User.TelegramUserID == localTelegramID && !a.telegram.localFixture {
		return UserProfile{}, ErrUnauthorized
	}
	return session.User, nil
}

func (a *AuthService) Logout(ctx context.Context, token string) error {
	hash, err := sessionTokenHash(token)
	if err != nil {
		return nil
	}
	return a.store.Revoke(ctx, hash[:], a.now().UTC())
}

func sessionTokenHash(token string) ([sha256.Size]byte, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(sessionBytes) {
		return [sha256.Size]byte{}, ErrUnauthorized
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != sessionBytes {
		return [sha256.Size]byte{}, ErrUnauthorized
	}
	return sha256.Sum256(decoded), nil
}
