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

	status, err := SchemaStatus(ctx, pool)
	if err != nil {
		t.Fatalf("SchemaStatus error: %v", err)
	}
	if !status.UpToDate || status.Applied == 0 || status.Expected != status.Latest {
		t.Fatalf("unexpected schema status: %+v", status)
	}

	var emptyChecksums int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE checksum = ''").Scan(&emptyChecksums); err != nil {
		t.Fatalf("query checksum count error: %v", err)
	}
	if emptyChecksums != 0 {
		t.Fatalf("expected all migrations to have checksums, found %d empty", emptyChecksums)
	}

	// Mutating an applied migration checksum must abort the next migration run.
	var originalChecksum string
	const migrationName = "0001_initial_schema.sql"
	if err := pool.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version = $1", migrationName).Scan(&originalChecksum); err != nil {
		t.Fatalf("read original checksum error: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE schema_migrations SET checksum = 'tampered' WHERE version = $1", migrationName); err != nil {
		t.Fatalf("tamper checksum error: %v", err)
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("expected checksum mismatch error for modified migration")
	}
	if _, err := pool.Exec(ctx, "UPDATE schema_migrations SET checksum = $2 WHERE version = $1", migrationName, originalChecksum); err != nil {
		t.Fatalf("restore checksum error: %v", err)
	}
}
