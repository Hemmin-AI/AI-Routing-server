package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const migrationAdvisoryLockID int64 = 732194801

// SchemaStatus describes the applied migration state of the database.
type SchemaState struct {
	Applied  int    `json:"applied"`
	Latest   string `json:"latest"`
	Expected string `json:"expected"`
	UpToDate bool   `json:"up_to_date"`
}

// Migrate applies all embedded SQL migrations idempotently under a PostgreSQL advisory lock.
// Applied migration files are checksummed so later edits to released migrations are rejected.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection for migration: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationAdvisoryLockID); err != nil {
		return fmt.Errorf("acquire migration advisory lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrationAdvisoryLockID)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			checksum TEXT NOT NULL DEFAULT ''
		)
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}
	if _, err := conn.Exec(ctx, `
		ALTER TABLE schema_migrations
		ADD COLUMN IF NOT EXISTS checksum TEXT NOT NULL DEFAULT ''
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations checksum column: %w", err)
	}

	files, err := embeddedMigrationFiles()
	if err != nil {
		return err
	}

	for _, name := range files {
		sqlBytes, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		checksum := migrationChecksum(sqlBytes)

		var storedChecksum string
		err = conn.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version = $1", name).Scan(&storedChecksum)
		switch {
		case err == nil:
			if storedChecksum == "" {
				// Backfill checksums for databases created before checksum tracking existed.
				if _, err := conn.Exec(ctx, "UPDATE schema_migrations SET checksum = $2 WHERE version = $1", name, checksum); err != nil {
					return fmt.Errorf("backfill migration %s checksum: %w", name, err)
				}
			} else if storedChecksum != checksum {
				return fmt.Errorf("migration %s checksum mismatch: applied migration file was modified", name)
			}
			continue
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("check migration %s: %w", name, err)
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration tx %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("execute migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)", name, checksum); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}

	return nil
}

// SchemaStatus reports how many embedded migrations are applied and whether the
// newest embedded migration is present. A database ahead of the binary (for
// example after rolling back to a previous version) still reports UpToDate.
func SchemaStatus(ctx context.Context, pool *pgxpool.Pool) (SchemaState, error) {
	files, err := embeddedMigrationFiles()
	if err != nil {
		return SchemaState{}, err
	}
	expected := ""
	if len(files) > 0 {
		expected = files[len(files)-1]
	}

	var status SchemaState
	status.Expected = expected
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&status.Applied); err != nil {
		return status, fmt.Errorf("count schema migrations: %w", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COALESCE(MAX(version), '') FROM schema_migrations").Scan(&status.Latest); err != nil {
		return status, fmt.Errorf("read latest schema migration: %w", err)
	}
	if expected == "" {
		status.UpToDate = true
	} else if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)", expected).Scan(&status.UpToDate); err != nil {
		return status, fmt.Errorf("check expected schema migration: %w", err)
	}
	return status, nil
}

func embeddedMigrationFiles() ([]string, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	return files, nil
}

func migrationChecksum(sqlBytes []byte) string {
	sum := sha256.Sum256(sqlBytes)
	return hex.EncodeToString(sum[:])
}
