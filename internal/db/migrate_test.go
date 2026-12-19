package db

import (
	"context"
	"errors"
	"testing"
)

func TestMigrateIdempotentAndSeededGroups(t *testing.T) {
	ctx := context.Background()
	pool, err := OpenIsolatedTestDB(ctx)
	if errors.Is(err, ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	defer pool.Close()

	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("first Migrate error: %v", err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("second Migrate (idempotent) error: %v", err)
	}

	var adminCount, userCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM policy_groups WHERE slug = 'admin' AND is_admin_group = true").Scan(&adminCount); err != nil {
		t.Fatalf("query admin group error: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM policy_groups WHERE slug = 'user' AND is_default_group = true AND quota_limit = 0").Scan(&userCount); err != nil {
		t.Fatalf("query user group error: %v", err)
	}
	if adminCount != 1 || userCount != 1 {
		t.Fatalf("expected seeded system groups (admin=%d, user=%d)", adminCount, userCount)
	}
}
