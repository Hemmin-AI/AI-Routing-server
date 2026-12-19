// Package backup creates and verifies PostgreSQL custom-format backups using pg_dump/pg_restore.
package backup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const backupPrefix = "ai-routing-server_"

// BackupOptions controls a backup run.
type BackupOptions struct {
	Directory string
	Keep      int
}

// BackupResult describes a completed and verified backup.
type BackupResult struct {
	Path      string   `json:"path"`
	Checksum  string   `json:"checksum"`
	SizeBytes int64    `json:"size_bytes"`
	Removed   []string `json:"removed,omitempty"`
}

// Backup runs pg_dump in custom format, verifies the archive with pg_restore,
// writes a SHA-256 sidecar, and rotates older backups in the directory.
func Backup(ctx context.Context, databaseURL string, opts BackupOptions) (BackupResult, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return BackupResult{}, fmt.Errorf("DATABASE_URL is required for backup")
	}
	if strings.TrimSpace(opts.Directory) == "" {
		return BackupResult{}, fmt.Errorf("backup directory is required")
	}
	pgDump, err := exec.LookPath("pg_dump")
	if err != nil {
		return BackupResult{}, fmt.Errorf("pg_dump is required for backup (install postgresql client tools): %w", err)
	}
	pgRestore, err := exec.LookPath("pg_restore")
	if err != nil {
		return BackupResult{}, fmt.Errorf("pg_restore is required to verify backups (install postgresql client tools): %w", err)
	}
	if err := os.MkdirAll(opts.Directory, 0700); err != nil {
		return BackupResult{}, fmt.Errorf("create backup directory: %w", err)
	}

	now := time.Now().UTC()
	finalPath := filepath.Join(opts.Directory, fmt.Sprintf("%s%s.dump", backupPrefix, now.Format("20060102T150405Z")))
	if _, err := os.Stat(finalPath); err == nil {
		finalPath = filepath.Join(opts.Directory, fmt.Sprintf("%s%s.dump", backupPrefix, now.Format("20060102T150405.000000000Z")))
	}

	tmp, err := os.CreateTemp(opts.Directory, ".ai-routing-backup-*.tmp")
	if err != nil {
		return BackupResult{}, fmt.Errorf("create temporary backup file: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	dumpCmd := exec.CommandContext(ctx, pgDump,
		"--format=custom",
		"--no-owner",
		"--no-privileges",
		"--file", tmpPath,
		"--dbname", databaseURL,
	)
	if out, err := dumpCmd.CombinedOutput(); err != nil {
		return BackupResult{}, fmt.Errorf("pg_dump failed: %w: %s", err, strings.TrimSpace(string(out)))
	}

	listCmd := exec.CommandContext(ctx, pgRestore, "--list", tmpPath)
	listOut, err := listCmd.CombinedOutput()
	if err != nil {
		return BackupResult{}, fmt.Errorf("backup verification failed (pg_restore --list): %w: %s", err, strings.TrimSpace(string(listOut)))
	}
	if strings.TrimSpace(string(listOut)) == "" {
		return BackupResult{}, fmt.Errorf("backup verification failed: archive contains no table of contents")
	}

	if err := os.Chmod(tmpPath, 0600); err != nil {
		return BackupResult{}, fmt.Errorf("secure backup permissions: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return BackupResult{}, fmt.Errorf("finalize backup file: %w", err)
	}
	cleanupTmp = false

	checksum, err := writeChecksumSidecar(finalPath)
	if err != nil {
		return BackupResult{}, err
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return BackupResult{}, fmt.Errorf("stat backup: %w", err)
	}

	removed, err := rotateBackups(opts.Directory, opts.Keep)
	if err != nil {
		return BackupResult{}, err
	}
	return BackupResult{
		Path:      finalPath,
		Checksum:  checksum,
		SizeBytes: info.Size(),
		Removed:   removed,
	}, nil
}

// Restore verifies the dump checksum (when a .sha256 sidecar exists) and restores
// it with pg_restore in a single transaction. The database must not be in active use.
func Restore(ctx context.Context, databaseURL, dumpPath string) error {
	if strings.TrimSpace(databaseURL) == "" {
		return fmt.Errorf("DATABASE_URL is required for restore")
	}
	dumpPath = strings.TrimSpace(dumpPath)
	if dumpPath == "" {
		return fmt.Errorf("backup file path is required")
	}
	info, err := os.Stat(dumpPath)
	if err != nil {
		return fmt.Errorf("stat backup file: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("backup path is a directory: %s", dumpPath)
	}
	if _, err := VerifyFile(dumpPath); err != nil {
		return err
	}
	pgRestore, err := exec.LookPath("pg_restore")
	if err != nil {
		return fmt.Errorf("pg_restore is required for restore (install postgresql client tools): %w", err)
	}
	listCmd := exec.CommandContext(ctx, pgRestore, "--list", dumpPath)
	if out, err := listCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("backup validation failed (pg_restore --list): %w: %s", err, strings.TrimSpace(string(out)))
	}
	restoreCmd := exec.CommandContext(ctx, pgRestore,
		"--clean",
		"--if-exists",
		"--no-owner",
		"--no-privileges",
		"--single-transaction",
		"--dbname", databaseURL,
		dumpPath,
	)
	if out, err := restoreCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pg_restore failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// VerifyFile checks the SHA-256 sidecar if present and returns the computed checksum.
func VerifyFile(path string) (string, error) {
	checksum, err := fileSHA256(path)
	if err != nil {
		return "", err
	}
	sidecarPath := path + ".sha256"
	sidecar, err := os.Open(sidecarPath)
	if err != nil {
		if os.IsNotExist(err) {
			return checksum, nil
		}
		return "", fmt.Errorf("read checksum sidecar: %w", err)
	}
	defer sidecar.Close()
	line, err := bufio.NewReader(sidecar).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read checksum sidecar: %w", err)
	}
	expected := strings.Fields(strings.TrimSpace(line))
	if len(expected) == 0 {
		return "", fmt.Errorf("checksum sidecar is empty: %s", sidecarPath)
	}
	if !strings.EqualFold(expected[0], checksum) {
		return "", fmt.Errorf("backup checksum mismatch for %s", filepath.Base(path))
	}
	return checksum, nil
}

func writeChecksumSidecar(path string) (string, error) {
	checksum, err := fileSHA256(path)
	if err != nil {
		return "", err
	}
	content := fmt.Sprintf("%s  %s\n", checksum, filepath.Base(path))
	tmp := path + ".sha256.tmp"
	if err := os.WriteFile(tmp, []byte(content), 0600); err != nil {
		return "", fmt.Errorf("write checksum sidecar: %w", err)
	}
	if err := os.Rename(tmp, path+".sha256"); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("finalize checksum sidecar: %w", err)
	}
	return checksum, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open backup file: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash backup file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func rotateBackups(dir string, keep int) ([]string, error) {
	if keep <= 0 {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list backups for rotation: %w", err)
	}
	var dumps []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, backupPrefix) || !strings.HasSuffix(name, ".dump") {
			continue
		}
		dumps = append(dumps, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dumps)))
	if len(dumps) <= keep {
		return nil, nil
	}
	var removed []string
	for _, name := range dumps[keep:] {
		full := filepath.Join(dir, name)
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return removed, fmt.Errorf("remove old backup %s: %w", name, err)
		}
		_ = os.Remove(full + ".sha256")
		removed = append(removed, full)
	}
	return removed, nil
}
