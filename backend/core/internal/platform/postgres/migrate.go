package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Migrate(ctx context.Context, db *sql.DB) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list PostgreSQL migrations: %w", err)
	}

	return WithTx(ctx, db, func(tx *sql.Tx) error {
		// Serialize deploys while inspecting the ledger and applying migrations.
		const migrationLock int64 = 0x56697361466c6f77 // VisaFlow
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
			return fmt.Errorf("lock PostgreSQL migrations: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version text PRIMARY KEY,
				checksum text NOT NULL,
				applied_at timestamptz NOT NULL DEFAULT now()
			)
		`); err != nil {
			return fmt.Errorf("open PostgreSQL migration ledger: %w", err)
		}
		for _, file := range files {
			if err := applyMigration(ctx, tx, file); err != nil {
				return fmt.Errorf("apply migration %s: %w", path.Base(file), err)
			}
		}
		return nil
	})
}

func applyMigration(ctx context.Context, tx *sql.Tx, file string) error {
	script, err := migrations.ReadFile(file)
	if err != nil {
		return err
	}
	version := path.Base(file)
	checksum := fmt.Sprintf("%x", sha256.Sum256(script))
	var appliedChecksum string
	err = tx.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations WHERE version = $1", version).Scan(&appliedChecksum)
	switch {
	case err == nil:
		if appliedChecksum != checksum {
			return errors.New("checksum differs from the applied migration")
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}

	if _, err := tx.ExecContext(ctx, string(script)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)", version, checksum)
	return err
}
