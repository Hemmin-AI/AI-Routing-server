package backup

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DrillResult summarizes a restore rehearsal.
type DrillResult struct {
	TemporaryDatabase string `json:"temporary_database"`
	AppliedMigrations int    `json:"applied_migrations"`
}

// Drill restores a dump into a temporary database on the same PostgreSQL server
// and verifies that schema_migrations is readable, then drops the temporary database.
func Drill(ctx context.Context, databaseURL, dumpPath string) (DrillResult, error) {
	if _, err := VerifyFile(dumpPath); err != nil {
		return DrillResult{}, err
	}
	parsed, err := url.Parse(strings.TrimSpace(databaseURL))
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
		return DrillResult{}, fmt.Errorf("invalid DATABASE_URL for restore drill")
	}
	adminConn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return DrillResult{}, fmt.Errorf("connect to source database: %w", err)
	}
	defer adminConn.Close(context.Background())

	dbName := "airouter_restore_drill_" + strconv.FormatInt(time.Now().Unix(), 10)
	ident := pgx.Identifier{dbName}.Sanitize()
	if _, err := adminConn.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		return DrillResult{}, fmt.Errorf("create temporary database: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_, _ = adminConn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)")
		}
	}()

	targetURL := *parsed
	targetURL.Path = "/" + dbName
	if err := Restore(ctx, targetURL.String(), dumpPath); err != nil {
		return DrillResult{}, fmt.Errorf("restore into temporary database: %w", err)
	}

	checkConn, err := pgx.Connect(ctx, targetURL.String())
	if err != nil {
		return DrillResult{}, fmt.Errorf("connect to restored database: %w", err)
	}
	var applied int
	queryErr := checkConn.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&applied)
	_ = checkConn.Close(context.Background())
	if queryErr != nil {
		return DrillResult{}, fmt.Errorf("verify restored schema_migrations: %w", queryErr)
	}
	if _, err := adminConn.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
		return DrillResult{}, fmt.Errorf("drop temporary database: %w", err)
	}
	cleanup = false
	return DrillResult{TemporaryDatabase: dbName, AppliedMigrations: applied}, nil
}
