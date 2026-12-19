package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrTestDatabaseNotConfigured is returned when TEST_DATABASE_URL is not set.
// Destructive test resets are never run without an explicitly configured target.
var ErrTestDatabaseNotConfigured = errors.New("TEST_DATABASE_URL is not set")

// OpenIsolatedTestDB connects using TEST_DATABASE_URL and verifies the target
// database is clearly an isolated test database before returning the pool.
func OpenIsolatedTestDB(ctx context.Context) (*pgxpool.Pool, error) {
	raw := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if raw == "" {
		return nil, ErrTestDatabaseNotConfigured
	}
	pool, err := Connect(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := ValidateIsolatedTestDB(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// ValidateIsolatedTestDB verifies that the connected database is an isolated
// test database (by database name and distinct from DATABASE_URL when set).
func ValidateIsolatedTestDB(ctx context.Context, pool *pgxpool.Pool) error {
	var dbName string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		return fmt.Errorf("inspect current_database: %w", err)
	}
	if !isIsolatedTestDBName(dbName) {
		return fmt.Errorf("refusing to reset non-isolated database %q", dbName)
	}
	if prodURL := strings.TrimSpace(os.Getenv("DATABASE_URL")); prodURL != "" {
		if prodCfg, err := pgxpool.ParseConfig(prodURL); err == nil && prodCfg.ConnConfig != nil {
			if strings.EqualFold(prodCfg.ConnConfig.Database, dbName) {
				return fmt.Errorf("refusing to reset test database %q because it matches DATABASE_URL", dbName)
			}
		}
	}
	return nil
}

// ResetTestDatabase validates isolation and then executes a destructive reset SQL.
func ResetTestDatabase(ctx context.Context, pool *pgxpool.Pool, resetSQL string) error {
	if err := ValidateIsolatedTestDB(ctx, pool); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, resetSQL)
	return err
}

func isIsolatedTestDBName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" || n == "postgres" || n == "airouter" || n == "airouter_dev" {
		return false
	}
	return strings.Contains(n, "test") || strings.Contains(n, "isolated") || strings.Contains(n, "isolat")
}
