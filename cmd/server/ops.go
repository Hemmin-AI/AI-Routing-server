package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/Hemmin-AI/AI-Routing-server/internal/backup"
	"github.com/Hemmin-AI/AI-Routing-server/internal/secretbackup"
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
	case "backup-secrets":
		return true, runBackupSecretsCommand(args[1:])
	case "restore-secrets":
		return true, runRestoreSecretsCommand(args[1:])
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

func runBackupSecretsCommand(args []string) error {
	fs := flag.NewFlagSet("backup-secrets", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	envFile := fs.String("env-file", envOr("ENV_FILE", "/etc/ai-routing-server/ai-routing-server.env"), "Server environment file to encrypt")
	outPath := fs.String("out", "", "Encrypted output file (e.g. /secure/ai-routing-server-secrets.enc)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(*outPath) == "" {
		return fmt.Errorf("--out is required")
	}
	passphrase := os.Getenv("BACKUP_PASSPHRASE")
	if len(passphrase) < 8 {
		return fmt.Errorf("BACKUP_PASSPHRASE (at least 8 characters) is required")
	}
	plain, err := os.ReadFile(*envFile)
	if err != nil {
		return fmt.Errorf("read env file: %w", err)
	}
	enc, err := secretbackup.Encrypt(plain, passphrase)
	if err != nil {
		return err
	}
	tmp := *outPath + ".tmp"
	if err := os.WriteFile(tmp, enc, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, *outPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	fmt.Printf("Encrypted secrets backup written to %s (env file: %s)\n", *outPath, *envFile)
	return nil
}

func runRestoreSecretsCommand(args []string) error {
	fs := flag.NewFlagSet("restore-secrets", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	inPath := fs.String("in", "", "Encrypted secrets backup file")
	outPath := fs.String("out", envOr("ENV_FILE", "/etc/ai-routing-server/ai-routing-server.env"), "Destination environment file")
	confirm := fs.Bool("confirm", false, "Confirm overwriting the destination env file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(*inPath) == "" || strings.TrimSpace(*outPath) == "" {
		return fmt.Errorf("--in and --out are required")
	}
	if !*confirm {
		return fmt.Errorf("restore-secrets overwrites %s; re-run with --confirm and stop the service first", *outPath)
	}
	passphrase := os.Getenv("BACKUP_PASSPHRASE")
	if len(passphrase) < 8 {
		return fmt.Errorf("BACKUP_PASSPHRASE (at least 8 characters) is required")
	}
	enc, err := os.ReadFile(*inPath)
	if err != nil {
		return fmt.Errorf("read secrets backup: %w", err)
	}
	plain, err := secretbackup.Decrypt(enc, passphrase)
	if err != nil {
		return err
	}
	tmp := *outPath + ".tmp"
	if err := os.WriteFile(tmp, plain, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, *outPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	fmt.Printf("Secrets restored to %s\n", *outPath)
	return nil
}

func runUpdaterCommand(args []string) error {
	return updater.RunCLI(args)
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
