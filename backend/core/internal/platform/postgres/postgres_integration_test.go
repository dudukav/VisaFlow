package postgres_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"visaflow/backend/core/internal/identity"
	identitypostgres "visaflow/backend/core/internal/identity/postgres"
	"visaflow/backend/core/internal/platform/postgres"
)

func TestMigrationsAndUsers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := openTestSchema(t, ctx)

	// Concurrent deployments should apply each migration once.
	results := make(chan error, 2)
	for range cap(results) {
		go func() { results <- postgres.Migrate(ctx, db) }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatalf("migrate empty schema: %v", err)
		}
	}

	users := identitypostgres.NewUsers(db)
	user := identity.User{
		ID:                  "11111111-1111-4111-8111-111111111111",
		TelegramUserID:      100001,
		TelegramDisplayName: "Synthetic applicant",
		Role:                identity.RoleApplicant,
		CreatedAt:           time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt:           time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	}

	abort := errors.New("abort transaction")
	err := postgres.WithTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := identitypostgres.NewUsers(tx).SaveTelegramUser(ctx, user); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("rollback transaction: got %v, want %v", err, abort)
	}
	if _, err := users.FindByTelegramID(ctx, user.TelegramUserID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("lookup rolled-back user: got %v, want sql.ErrNoRows", err)
	}

	if _, err := users.SaveTelegramUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	newLogin := user
	newLogin.ID = "22222222-2222-4222-8222-222222222222"
	newLogin.Role = identity.RoleAdministrator
	newLogin.TelegramDisplayName = "Updated synthetic applicant"
	newLogin.UpdatedAt = user.UpdatedAt.Add(time.Minute)
	if _, err := users.SaveTelegramUser(ctx, newLogin); err != nil {
		t.Fatal(err)
	}
	if _, err := users.SaveTelegramUser(ctx, user); err != nil {
		t.Fatalf("repeat older login: %v", err)
	}
	if err := postgres.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate an existing schema: %v", err)
	}

	saved, err := users.FindByTelegramID(ctx, user.TelegramUserID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != user.ID || saved.Role != user.Role || !saved.CreatedAt.Equal(user.CreatedAt) ||
		saved.TelegramDisplayName != newLogin.TelegramDisplayName || !saved.UpdatedAt.Equal(newLogin.UpdatedAt) {
		t.Errorf("saved user = %+v after repeated login and migration", saved)
	}

	for _, table := range []string{"sessions", "applications", "rules", "checklist_items", "documents"} {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("missing migrated table %s", table)
		}
	}
}

func openTestSchema(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	dsn := os.Getenv("VISAFLOW_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set VISAFLOW_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	testURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid VISAFLOW_TEST_DATABASE_URL")
	}
	admin, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	schema := "visaflow_test_" + strings.ToLower(rand.Text())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})

	params := testURL.Query()
	params.Set("search_path", schema)
	testURL.RawQuery = params.Encode()
	db, err := postgres.Open(ctx, testURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
