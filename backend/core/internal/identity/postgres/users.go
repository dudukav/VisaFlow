package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"visaflow/backend/core/internal/identity"
)

type userQueries interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type Users struct {
	queries userQueries
}

func NewUsers(queries userQueries) *Users {
	return &Users{queries: queries}
}

// SaveTelegramUser preserves the original ID, role and creation time on repeat sign-ins.
func (r *Users) SaveTelegramUser(ctx context.Context, user identity.User) (identity.User, error) {
	row := r.queries.QueryRowContext(ctx, `
		INSERT INTO users (id, telegram_user_id, telegram_display_name, role, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (telegram_user_id) DO UPDATE SET
			telegram_display_name = CASE
				WHEN EXCLUDED.updated_at >= users.updated_at THEN EXCLUDED.telegram_display_name
				ELSE users.telegram_display_name
			END,
			updated_at = GREATEST(users.updated_at, EXCLUDED.updated_at)
		RETURNING id, telegram_user_id, telegram_display_name, role, created_at, updated_at
	`, user.ID, user.TelegramUserID, user.TelegramDisplayName, user.Role, user.CreatedAt, user.UpdatedAt)

	saved, err := scanUser(row)
	if err != nil {
		return identity.User{}, fmt.Errorf("save Telegram user: %w", err)
	}
	return saved, nil
}

func (r *Users) FindByTelegramID(ctx context.Context, telegramUserID int64) (identity.User, error) {
	row := r.queries.QueryRowContext(ctx, `
		SELECT id, telegram_user_id, telegram_display_name, role, created_at, updated_at
		FROM users WHERE telegram_user_id = $1
	`, telegramUserID)

	user, err := scanUser(row)
	if err != nil {
		return identity.User{}, fmt.Errorf("find Telegram user: %w", err)
	}
	return user, nil
}

func scanUser(row *sql.Row) (identity.User, error) {
	var user identity.User
	err := row.Scan(&user.ID, &user.TelegramUserID, &user.TelegramDisplayName, &user.Role, &user.CreatedAt, &user.UpdatedAt)
	return user, err
}
