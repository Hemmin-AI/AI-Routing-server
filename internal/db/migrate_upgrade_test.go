package db

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/migrations"
)

func TestMigrateUpgradeFromLegacyChecksumlessDatabase(t *testing.T) {
	ctx := context.Background()
	pool, err := OpenIsolatedTestDB(ctx)
	if errors.Is(err, ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	// Simulate an older database created before checksum tracking existed.
	if _, err := pool.Exec(ctx, `
		CREATE TABLE schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		t.Fatalf("create legacy schema_migrations: %v", err)
	}

	files, err := embeddedMigrationFiles()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	if len(files) < 3 {
		t.Fatalf("expected at least 3 migrations, got %d", len(files))
	}
	legacyFiles := files[:len(files)-2]
	for _, name := range legacyFiles {
		raw, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, string(raw)); err != nil {
			t.Fatalf("apply legacy migration %s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", name); err != nil {
			t.Fatalf("record legacy migration %s: %v", name, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO system_settings (key, value_json)
		VALUES ('upgrade_marker', '"preserved"'::jsonb)
		ON CONFLICT (key) DO UPDATE SET value_json = EXCLUDED.value_json
	`); err != nil {
		t.Fatalf("seed marker: %v", err)
	}

	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate upgrade error: %v", err)
	}

	var marker string
	if err := pool.QueryRow(ctx, "SELECT value_json #>> '{}' FROM system_settings WHERE key = 'upgrade_marker'").Scan(&marker); err != nil {
		t.Fatalf("read marker: %v", err)
	}
	if marker != "preserved" {
		t.Fatalf("existing data was not preserved: %q", marker)
	}

	status, err := SchemaStatus(ctx, pool)
	if err != nil {
		t.Fatalf("SchemaStatus: %v", err)
	}
	if !status.UpToDate || status.Latest != status.Expected {
		t.Fatalf("schema not fully upgraded: %+v", status)
	}
	var missingChecksums int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE checksum = ''").Scan(&missingChecksums); err != nil {
		t.Fatalf("count checksums: %v", err)
	}
	if missingChecksums != 0 {
		t.Fatalf("expected legacy migrations to be backfilled with checksums, got %d empty", missingChecksums)
	}
}
