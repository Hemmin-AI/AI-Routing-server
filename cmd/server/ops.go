package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/backup"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
)

func runEarlyCommand(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "--version", "-version", "version":
		printVersionInfo()
		return true, nil
	case "backup":
		return true, runBackupCommand(args[1:])
	case "restore":
		return true, runRestoreCommand(args[1:])
	case "restore-drill":
		return true, runRestoreDrillCommand(args[1:])
	case "updater":
		return true, runUpdaterCommand(args[1:])
	default:
		return false, nil
	}
}

func printVersionInfo() {
	info := version.Current()
	fmt.Printf("ai-routing-server %s\ncommit: %s\nbuilt: %s\ngo: %s\n",
		info.Version, info.Commit, info.BuildDate, info.GoVersion)
}

func runBackupCommand(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", envOr("BACKUP_DIR", "./backups"), "Backup output directory")
	keep := fs.Int("keep", envInt("BACKUP_KEEP", 5), "Number of recent backups to keep (0 disables rotation)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	res, err := backup.Backup(ctx, dbURL, backup.BackupOptions{Directory: *dir, Keep: *keep})
	if err != nil {
		return err
	}
	fmt.Printf("Backup created and verified: %s\n", res.Path)
	fmt.Printf("SHA-256: %s\n", res.Checksum)
	fmt.Printf("Size: %d bytes\n", res.SizeBytes)
	for _, removed := range res.Removed {
		fmt.Printf("Removed old backup: %s\n", removed)
	}
	return nil
}

func runRestoreCommand(args []string) error {
	confirm := false
	var file string
	for _, arg := range args {
		switch {
		case arg == "--confirm" || arg == "--yes":
			confirm = true
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option: %s (usage: restore <backup.dump> --confirm)", arg)
		case file == "":
			file = arg
		default:
			return fmt.Errorf("unexpected argument: %s", arg)
		}
	}
	if file == "" {
		return fmt.Errorf("usage: ai-routing-server restore <backup.dump> --confirm")
	}
	if !confirm {
		return fmt.Errorf("restore replaces existing database objects; stop the service first and re-run with --confirm to proceed")
	}
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := backup.Restore(ctx, dbURL, file); err != nil {
		return err
	}
	fmt.Printf("Restore completed from %s\n", file)
	return nil
}

func runRestoreDrillCommand(args []string) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("usage: ai-routing-server restore-drill <backup.dump>")
	}
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	res, err := backup.Drill(ctx, dbURL, args[0])
	if err != nil {
		return err
	}
	fmt.Printf("Restore drill succeeded using temporary database %s (%d applied migrations); temporary database dropped.\n",
		res.TemporaryDatabase, res.AppliedMigrations)
	return nil
}

func runUpdaterCommand(args []string) error {
	fs := flag.NewFlagSet("updater", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socketPath := fs.String("socket", envOr("UPDATER_SOCKET", updater.DefaultSocketPath), "Unix socket path")
	stateFile := fs.String("state-file", envOr("UPDATER_STATE_FILE", "/var/lib/ai-routing-updater/state.json"), "Persistent updater state file")
	binPath := fs.String("bin", envOr("UPDATER_BIN_PATH", "/usr/local/bin/ai-routing-server"), "Managed server binary path")
	envFile := fs.String("env-file", envOr("UPDATER_ENV_FILE", envOr("ENV_FILE", "/etc/ai-routing-server/ai-routing-server.env")), "Server systemd environment file")
	serviceName := fs.String("service", envOr("UPDATER_SERVICE_NAME", "ai-routing-server"), "Managed systemd service name")
	backupDir := fs.String("backup-dir", envOr("UPDATER_BACKUP_DIR", "/var/lib/ai-routing-server/backups"), "Pre-update backup directory")
	backupKeep := fs.Int("backup-keep", envInt("BACKUP_KEEP", 5), "Number of pre-update backups to retain")
	healthTimeout := fs.Duration("health-timeout", envDuration("UPDATE_HEALTH_TIMEOUT", 60*time.Second), "Readiness check timeout after restart")
	repo := fs.String("repo", envOr("UPDATE_REPO", updatecheck.DefaultRepo), "GitHub owner/repo for releases")
	apiBase := fs.String("api-base-url", envOr("UPDATE_API_BASE_URL", updatecheck.DefaultAPIBase), "GitHub API base URL")
	downloadBase := fs.String("download-base-url", envOr("UPDATE_DOWNLOAD_BASE_URL", ""), "Release asset base URL override (for mirrors/tests)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if os.Geteuid() != 0 && os.Getenv("UPDATER_ALLOW_NON_ROOT") != "1" {
		return fmt.Errorf("updater must run as root (it replaces the binary and controls systemd)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	manager := updater.NewManager(updater.Config{
		SocketPath:      *socketPath,
		StateFile:       *stateFile,
		BinPath:         *binPath,
		EnvFile:         *envFile,
		ServiceName:     *serviceName,
		BackupDir:       *backupDir,
		BackupKeep:      *backupKeep,
		HealthTimeout:   *healthTimeout,
		Repo:            *repo,
		APIBaseURL:      *apiBase,
		DownloadBaseURL: *downloadBase,
	})
	log.Printf("AI-Routing-server updater listening on %s (service=%s, bin=%s)", *socketPath, *serviceName, *binPath)
	return manager.ListenAndServe(ctx)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}
