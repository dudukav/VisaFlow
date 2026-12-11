package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"visaflow/backend/core/internal/identity"
	"visaflow/backend/core/internal/platform/postgres"
)

type Sessions struct {
	db *sql.DB
}

func NewSessions(db *sql.DB) *Sessions {
	return &Sessions{db: db}
}

func (r *Sessions) Start(ctx context.Context, user identity.User, session identity.Session) (identity.ActiveSession, error) {
	var active identity.ActiveSession
	err := postgres.WithTx(ctx, r.db, func(tx *sql.Tx) error {
		saved, err := NewUsers(tx).SaveTelegramUser(ctx, user)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO sessions (id, user_id, token_hash, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5)
		`, session.ID, saved.ID, session.TokenHash, session.CreatedAt, session.ExpiresAt); err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		active, err = findActiveSession(ctx, tx, session.TokenHash, session.CreatedAt)
		return err
	})
	if err != nil {
		return identity.ActiveSession{}, err
	}
	return active, nil
}

func (r *Sessions) FindActive(ctx context.Context, tokenHash []byte, now time.Time) (identity.ActiveSession, error) {
	session, err := findActiveSession(ctx, r.db, tokenHash, now)
	if errors.Is(err, sql.ErrNoRows) {
		return identity.ActiveSession{}, identity.ErrUnauthorized
	}
	return session, err
}

func (r *Sessions) Revoke(ctx context.Context, tokenHash []byte, now time.Time) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE sessions
		SET revoked_at = $2
		WHERE token_hash = $1 AND revoked_at IS NULL
	`, tokenHash, now); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

func findActiveSession(ctx context.Context, queries rowQuerier, tokenHash []byte, now time.Time) (identity.ActiveSession, error) {
	var session identity.ActiveSession
	err := queries.QueryRowContext(ctx, `
		SELECT u.id, u.telegram_user_id, u.telegram_display_name, s.expires_at,
			EXISTS (
				SELECT 1
				FROM consent_acceptances a
				WHERE a.user_id = u.id AND a.consent_version = (
					SELECT version FROM consents
					WHERE effective_at <= $2
					ORDER BY effective_at DESC, version DESC LIMIT 1
				)
			)
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2
	`, tokenHash, now).Scan(
		&session.User.ID, &session.User.TelegramUserID, &session.User.TelegramDisplayName,
		&session.ExpiresAt, &session.User.HasCurrentConsent,
	)
	if err != nil {
		return identity.ActiveSession{}, fmt.Errorf("read active session: %w", err)
	}
	return session, nil
}
