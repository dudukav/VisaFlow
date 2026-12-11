package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"visaflow/backend/core/internal/shared"
)

type Owners struct {
	db *sql.DB
}

func NewOwners(db *sql.DB) *Owners {
	return &Owners{db: db}
}

func (r *Owners) IsOwner(ctx context.Context, applicationID, userID shared.ID) (bool, error) {
	var owns bool
	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM applications WHERE id = $1 AND owner_id = $2
		)
	`, applicationID, userID).Scan(&owns)
	if err != nil {
		return false, fmt.Errorf("check application ownership: %w", err)
	}
	return owns, nil
}
