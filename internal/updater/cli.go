package updater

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

	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
)

// RunCLI runs the standalone root-owned updater service from command-line arguments.
func RunCLI(args []string) error {
	fs := flag.NewFlagSet("updater", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socketPath := fs.String("socket", envStr("UPDATER_SOCKET", DefaultSocketPath), "Unix socket path")
	stateFile := fs.String("state-file", envStr("UPDATER_STATE_FILE", "/var/lib/ai-routing-updater/state.json"), "Persistent updater state file")
	binPath := fs.String("bin", envStr("UPDATER_BIN_PATH", "/usr/local/bin/ai-routing-server"), "Managed server binary path")
	envFile := fs.String("env-file", envStr("UPDATER_ENV_FILE", envStr("ENV_FILE", "/etc/ai-routing-server/ai-routing-server.env")), "Server systemd environment file")
	serviceName := fs.String("service", envStr("UPDATER_SERVICE_NAME", "ai-routing-server"), "Managed systemd service name")
	backupDir := fs.String("backup-dir", envStr("UPDATER_BACKUP_DIR", "/var/lib/ai-routing-updater/backups"), "Pre-update backup directory")
	backupKeep := fs.Int("backup-keep", envIntOr("BACKUP_KEEP", 5), "Number of pre-update backups to retain")
	healthTimeout := fs.Duration("health-timeout", envDurationOr("UPDATE_HEALTH_TIMEOUT", 60*time.Second), "Readiness check timeout after restart")
	repo := fs.String("repo", envStr("UPDATE_REPO", updatecheck.DefaultRepo), "GitHub owner/repo for releases")
	apiBase := fs.String("api-base-url", envStr("UPDATE_API_BASE_URL", updatecheck.DefaultAPIBase), "GitHub API base URL")
	downloadBase := fs.String("download-base-url", envStr("UPDATE_DOWNLOAD_BASE_URL", ""), "Release asset base URL override (for mirrors/tests)")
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
	manager := NewManager(Config{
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

func envStr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envDurationOr(key string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}
