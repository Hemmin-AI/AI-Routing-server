// Package updater implements a root-owned native updater service and its local Unix-socket client.
// The updater downloads a checksum-verified release, drains and backs up the service, swaps the
// binary, verifies readiness, and restores the previous binary on failure. It never restores the DB.
package updater

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/backup"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
)

const (
	DefaultSocketPath = "/run/ai-routing-updater/updater.sock"
	SocketGroup       = "airouter"
)

// Updater lifecycle states.
const (
	StateIdle        = "idle"
	StateDownloading = "downloading"
	StateStopping    = "stopping"
	StateBackingUp   = "backing_up"
	StateInstalling  = "installing"
	StateStarting    = "starting"
	StateCompleted   = "completed"
	StateRollingBack = "rolling_back"
	StateRolledBack  = "rolled_back"
	StateFailed      = "failed"
)

// ReleaseSigningPublicKeyB64 is an optional base64-encoded PEM public key
// injected at build time when release manifest signing is enabled.
var ReleaseSigningPublicKeyB64 = ""

var (
	ErrBusy        = errors.New("an update is already in progress")
	ErrUnavailable = errors.New("updater is not available")
	versionPattern = regexp.MustCompile(`^v[0-9A-Za-z][0-9A-Za-z._-]{0,63}$`)
)

// HistoryEntry records a completed update or rollback outcome.
type HistoryEntry struct {
	State         string `json:"state"`
	TargetVersion string `json:"target_version,omitempty"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
	BackupPath    string `json:"backup_path,omitempty"`
	At            string `json:"at"`
}

// State is persisted across updater restarts and exposed to the admin UI.
type State struct {
	State           string         `json:"state"`
	Running         bool           `json:"running"`
	CanRollback     bool           `json:"can_rollback"`
	RollbackBlocked bool           `json:"rollback_blocked,omitempty"`
	SchemaVersion   int            `json:"schema_version,omitempty"`
	TargetVersion   string         `json:"target_version,omitempty"`
	PreviousVersion string         `json:"previous_version,omitempty"`
	Message         string         `json:"message,omitempty"`
	Error           string         `json:"error,omitempty"`
	BackupPath      string         `json:"backup_path,omitempty"`
	StartedAt       string         `json:"started_at,omitempty"`
	UpdatedAt       string         `json:"updated_at,omitempty"`
	BackupKeep      int            `json:"backup_keep,omitempty"`
	History         []HistoryEntry `json:"history,omitempty"`
}

// Availability combines socket reachability with the updater's latest state.
type Availability struct {
	Available bool   `json:"available"`
	State     State  `json:"state"`
	Error     string `json:"error,omitempty"`
}

// CommandRunner executes system commands (systemctl in production; injected in tests).
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Config configures the root updater manager.
type Config struct {
	SocketPath          string
	SocketGroup         string
	StateFile           string
	BinPath             string
	EnvFile             string
	ServiceName         string
	BackupDir           string
	BackupKeep          int
	HealthTimeout       time.Duration
	Repo                string
	APIBaseURL          string
	DownloadBaseURL     string
	PlatformOS          string
	PlatformArch        string
	HTTPClient          *http.Client
	CommandRunner       CommandRunner
	BackupFunc          func(ctx context.Context, databaseURL string, opts backup.BackupOptions) (backup.BackupResult, error)
	Now                 func() time.Time
	SigningPublicKeyB64 string
	RequireSignature    bool
	AllowDowngrade      bool
	MinFreeBytes        int64
}

// Manager owns the updater state machine and local HTTP server.
type Manager struct {
	cfg Config

	mu      sync.Mutex
	state   State
	running bool
}

// NewManager constructs a Manager and restores persisted state if present.
func NewManager(cfg Config) *Manager {
	if cfg.SocketPath == "" {
		cfg.SocketPath = DefaultSocketPath
	}
	if cfg.SocketGroup == "" {
		cfg.SocketGroup = SocketGroup
	}
	if cfg.StateFile == "" {
		cfg.StateFile = "/var/lib/ai-routing-updater/state.json"
	}
	if cfg.BinPath == "" {
		cfg.BinPath = "/usr/local/bin/ai-routing-server"
	}
	if cfg.EnvFile == "" {
		cfg.EnvFile = "/etc/ai-routing-server/ai-routing-server.env"
	}
	if cfg.ServiceName == "" {
		cfg.ServiceName = "ai-routing-server"
	}
	if cfg.BackupDir == "" {
		cfg.BackupDir = "/var/lib/ai-routing-updater/backups"
	}
	if cfg.BackupKeep <= 0 {
		cfg.BackupKeep = 5
	}
	if cfg.HealthTimeout <= 0 {
		cfg.HealthTimeout = 60 * time.Second
	}
	if cfg.Repo == "" {
		cfg.Repo = updatecheck.DefaultRepo
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = updatecheck.DefaultAPIBase
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	if cfg.PlatformOS == "" {
		cfg.PlatformOS = runtime.GOOS
	}
	if cfg.PlatformArch == "" {
		cfg.PlatformArch = runtime.GOARCH
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Minute}
	}
	if cfg.CommandRunner == nil {
		cfg.CommandRunner = execCommandRunner
	}
	if cfg.BackupFunc == nil {
		cfg.BackupFunc = backup.Backup
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.SigningPublicKeyB64 == "" {
		cfg.SigningPublicKeyB64 = strings.TrimSpace(os.Getenv("UPDATE_SIGNING_PUBLIC_KEY"))
	}
	if cfg.SigningPublicKeyB64 == "" || !cfg.RequireSignature {
		if envVars, err := ParseEnvFile(cfg.EnvFile); err == nil {
			if cfg.SigningPublicKeyB64 == "" {
				cfg.SigningPublicKeyB64 = strings.TrimSpace(envVars["UPDATE_SIGNING_PUBLIC_KEY"])
			}
			if raw := strings.TrimSpace(envVars["UPDATE_REQUIRE_SIGNATURE"]); raw != "" {
				if parsed, err := strconv.ParseBool(raw); err == nil && parsed {
					cfg.RequireSignature = true
				}
			}
		}
	}
	if cfg.SigningPublicKeyB64 == "" {
		cfg.SigningPublicKeyB64 = strings.TrimSpace(ReleaseSigningPublicKeyB64)
	}
	if raw := strings.TrimSpace(os.Getenv("UPDATE_REQUIRE_SIGNATURE")); raw != "" {
		if parsed, err := strconv.ParseBool(raw); err == nil {
			cfg.RequireSignature = cfg.RequireSignature || parsed
		}
	}
	if raw := strings.TrimSpace(os.Getenv("UPDATE_ALLOW_DOWNGRADE")); raw != "" {
		if parsed, err := strconv.ParseBool(raw); err == nil {
			cfg.AllowDowngrade = cfg.AllowDowngrade || parsed
		}
	}
	if cfg.MinFreeBytes <= 0 {
		cfg.MinFreeBytes = 256 << 20
		if raw := strings.TrimSpace(os.Getenv("UPDATE_MIN_FREE_MB")); raw != "" {
			if mb, err := strconv.ParseInt(raw, 10, 64); err == nil && mb >= 0 {
				cfg.MinFreeBytes = mb << 20
			}
		}
	}

	m := &Manager{
		cfg:   cfg,
		state: State{State: StateIdle, BackupKeep: cfg.BackupKeep},
	}
	m.loadState()
	if m.state.BackupKeep > 0 && m.state.BackupKeep <= 50 {
		m.cfg.BackupKeep = m.state.BackupKeep
	} else {
		m.state.BackupKeep = m.cfg.BackupKeep
	}
	return m
}

func execCommandRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func (m *Manager) nowString() string {
	return m.cfg.Now().UTC().Format(time.RFC3339)
}

func (m *Manager) loadState() {
	raw, err := os.ReadFile(m.cfg.StateFile)
	if err != nil {
		return
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	st.Running = false
	switch st.State {
	case StateDownloading, StateStopping, StateBackingUp, StateInstalling, StateStarting, StateRollingBack:
		st.State = StateFailed
		st.Error = "updater restarted before the update completed; verify the service and backups manually"
		st.Message = ""
		st.UpdatedAt = m.nowString()
	}
	m.state = st
}

func (m *Manager) persistStateLocked() {
	if err := os.MkdirAll(filepath.Dir(m.cfg.StateFile), 0700); err != nil {
		log.Printf("updater: create state dir: %v", err)
		return
	}
	raw, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		log.Printf("updater: marshal state: %v", err)
		return
	}
	tmp := m.cfg.StateFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		log.Printf("updater: write state: %v", err)
		return
	}
	if err := os.Rename(tmp, m.cfg.StateFile); err != nil {
		_ = os.Remove(tmp)
		log.Printf("updater: persist state: %v", err)
	}
}

// State returns a copy of the current state.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.state
	st.Running = m.running
	st.CanRollback = !m.running && st.State == StateCompleted && !st.RollbackBlocked && fileExists(m.cfg.BinPath+".prev")
	return st
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isTerminalState(state string) bool {
	return state == StateCompleted || state == StateRolledBack || state == StateFailed
}

// SetBackupKeep updates how many pre-update backups are retained and persists it.
func (m *Manager) SetBackupKeep(keep int) (State, error) {
	if keep < 1 || keep > 50 {
		return State{}, fmt.Errorf("backup_keep must be between 1 and 50")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.BackupKeep = keep
	m.state.BackupKeep = keep
	m.state.UpdatedAt = m.nowString()
	m.persistStateLocked()
	st := m.state
	st.Running = m.running
	st.CanRollback = !m.running && st.State == StateCompleted && !st.RollbackBlocked && fileExists(m.cfg.BinPath+".prev")
	return st, nil
}

func (m *Manager) setState(state, message, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.state.State
	m.state.State = state
	m.state.Message = message
	m.state.Error = errMsg
	m.state.UpdatedAt = m.nowString()
	if isTerminalState(state) && prev != state {
		entry := HistoryEntry{
			State:         state,
			TargetVersion: m.state.TargetVersion,
			Message:       message,
			Error:         errMsg,
			BackupPath:    m.state.BackupPath,
			At:            m.state.UpdatedAt,
		}
		m.state.History = append(m.state.History, entry)
		if len(m.state.History) > 10 {
			m.state.History = m.state.History[len(m.state.History)-10:]
		}
	}
	m.persistStateLocked()
}

// Trigger validates the target version and starts an asynchronous update.
func (m *Manager) Trigger(versionTag string) (State, error) {
	target := strings.TrimSpace(versionTag)
	if target == "" {
		target = "latest"
	}
	if target != "latest" && !versionPattern.MatchString(target) {
		return State{}, fmt.Errorf("invalid target version %q", versionTag)
	}

	m.mu.Lock()
	if m.running {
		st := m.state
		st.Running = true
		m.mu.Unlock()
		return st, ErrBusy
	}
	m.running = true
	now := m.nowString()
	history := m.state.History
	rollbackBlocked := m.state.RollbackBlocked
	m.state = State{
		State:           StateDownloading,
		Running:         true,
		RollbackBlocked: rollbackBlocked,
		TargetVersion:   target,
		Message:         "Preparing update " + target,
		StartedAt:       now,
		UpdatedAt:       now,
		BackupKeep:      m.cfg.BackupKeep,
		History:         history,
	}
	m.persistStateLocked()
	st := m.state
	m.mu.Unlock()

	go func() {
		err := m.runUpdate(context.Background(), target)
		m.mu.Lock()
		m.running = false
		if err != nil && m.state.State != StateFailed && m.state.State != StateRolledBack && m.state.State != StateCompleted {
			m.state.State = StateFailed
			m.state.Error = err.Error()
			m.state.UpdatedAt = m.nowString()
			m.persistStateLocked()
		}
		m.mu.Unlock()
	}()
	return st, nil
}

// TriggerRollback starts an asynchronous rollback to the previous binary.
func (m *Manager) TriggerRollback() (State, error) {
	m.mu.Lock()
	if m.running {
		st := m.state
		st.Running = true
		m.mu.Unlock()
		return st, ErrBusy
	}
	if !fileExists(m.cfg.BinPath + ".prev") {
		m.mu.Unlock()
		return State{}, errors.New("previous binary backup is not available")
	}
	if m.state.RollbackBlocked {
		m.mu.Unlock()
		return State{}, errors.New("the last update was marked as not rollback-compatible")
	}
	m.running = true
	now := m.nowString()
	history := m.state.History
	prevVersion := m.state.TargetVersion
	m.state = State{
		State:           StateRollingBack,
		Running:         true,
		RollbackBlocked: m.state.RollbackBlocked,
		PreviousVersion: prevVersion,
		Message:         "Rolling back to previous binary",
		StartedAt:       now,
		UpdatedAt:       now,
		BackupKeep:      m.cfg.BackupKeep,
		History:         history,
	}
	m.persistStateLocked()
	st := m.state
	m.mu.Unlock()

	go func() {
		err := m.runManualRollback(context.Background())
		m.mu.Lock()
		m.running = false
		if err != nil && !isTerminalState(m.state.State) {
			m.state.State = StateFailed
			m.state.Error = err.Error()
			m.state.UpdatedAt = m.nowString()
			m.persistStateLocked()
		}
		m.mu.Unlock()
	}()
	return st, nil
}

func (m *Manager) runManualRollback(ctx context.Context) error {
	envVars, err := ParseEnvFile(m.cfg.EnvFile)
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("read environment file: %v", err))
		return err
	}
	m.setState(StateRollingBack, "Stopping service for rollback", "")
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	err = m.systemctl(stopCtx, "stop", m.cfg.ServiceName)
	cancel()
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("stop service: %v", err))
		return err
	}
	if err := m.restorePreviousBinary(); err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("restore previous binary: %v", err))
		return err
	}
	m.setState(StateStarting, "Starting service on the previous binary", "")
	startCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = m.systemctl(startCtx, "start", m.cfg.ServiceName)
	cancel()
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("start service after rollback: %v", err))
		return err
	}
	if err := m.waitReady(ctx, envVars); err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("readiness check failed after rollback: %v", err))
		return err
	}
	m.setState(StateRolledBack, "Manual rollback completed. Database was not restored.", "")
	return nil
}

func (m *Manager) runUpdate(ctx context.Context, target string) error {
	versionTag := target
	if versionTag == "latest" {
		m.setState(StateDownloading, "Resolving latest release", "")
		resolved, err := m.resolveLatest(ctx)
		if err != nil {
			m.setState(StateFailed, "", err.Error())
			return err
		}
		versionTag = resolved
		m.mu.Lock()
		m.state.TargetVersion = versionTag
		m.persistStateLocked()
		m.mu.Unlock()
	}

	installedVersion := m.installedVersion(ctx)
	if !m.cfg.AllowDowngrade {
		if _, targetOK := updatecheck.CompareVersions(versionTag, versionTag); !targetOK {
			err := fmt.Errorf("target version %q is not a valid semantic version; refusing update (set UPDATE_ALLOW_DOWNGRADE=true to override)", versionTag)
			m.setState(StateFailed, "", err.Error())
			return err
		}
		if cmp, ok := updatecheck.CompareVersions(versionTag, installedVersion); ok && cmp < 0 {
			err := fmt.Errorf("downgrade from %s to %s is refused (set UPDATE_ALLOW_DOWNGRADE=true to override)", installedVersion, versionTag)
			m.setState(StateFailed, "", err.Error())
			return err
		}
	}

	envVars, err := ParseEnvFile(m.cfg.EnvFile)
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("read environment file: %v", err))
		return err
	}
	if strings.TrimSpace(envVars["DATABASE_URL"]) == "" {
		err := errors.New("DATABASE_URL is missing from the environment file")
		m.setState(StateFailed, "", err.Error())
		return err
	}

	m.setState(StateDownloading, "Downloading and verifying "+versionTag, "")
	workDir, err := os.MkdirTemp("", "ai-routing-updater-*")
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("create temporary directory: %v", err))
		return err
	}
	defer os.RemoveAll(workDir)
	newBin, manifest, err := m.downloadAndExtract(ctx, versionTag, workDir)
	if err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("download failed: %v", err))
		return err
	}
	if manifest != nil {
		if manifest.MinimumUpgradeFrom != "" {
			if cmp, ok := updatecheck.CompareVersions(installedVersion, manifest.MinimumUpgradeFrom); ok && cmp < 0 {
				err := fmt.Errorf("installed version %s is older than minimum upgrade source %s", installedVersion, manifest.MinimumUpgradeFrom)
				m.setState(StateFailed, "", err.Error())
				return err
			}
		}
		m.mu.Lock()
		m.state.SchemaVersion = manifest.SchemaVersion
		m.state.RollbackBlocked = !manifest.IsRollbackCompatible()
		m.persistStateLocked()
		m.mu.Unlock()
	}
	if err := ensureFreeSpace(filepath.Dir(m.cfg.BinPath), m.cfg.MinFreeBytes); err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("insufficient disk space for binary directory: %v", err))
		return err
	}
	if err := ensureFreeSpace(m.cfg.BackupDir, m.cfg.MinFreeBytes); err != nil {
		m.setState(StateFailed, "", fmt.Sprintf("insufficient disk space for backup directory: %v", err))
		return err
	}

	m.setState(StateStopping, "Stopping service (draining in-flight requests)", "")
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	err = m.systemctl(stopCtx, "stop", m.cfg.ServiceName)
	cancel()
	if err != nil {
		err = fmt.Errorf("stop %s: %w", m.cfg.ServiceName, err)
		m.setState(StateFailed, "", err.Error())
		return err
	}

	m.setState(StateBackingUp, "Creating and verifying PostgreSQL backup", "")
	backupCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	backupRes, err := m.cfg.BackupFunc(backupCtx, envVars["DATABASE_URL"], backup.BackupOptions{
		Directory: m.cfg.BackupDir,
		Keep:      m.cfg.BackupKeep,
	})
	cancel()
	if err != nil {
		m.restartOldService(envVars)
		err = fmt.Errorf("backup failed; update aborted: %w", err)
		m.setState(StateFailed, "", err.Error())
		return err
	}
	m.mu.Lock()
	m.state.BackupPath = backupRes.Path
	m.persistStateLocked()
	m.mu.Unlock()

	m.setState(StateInstalling, "Installing "+versionTag+" binary", "")
	if err := m.installBinary(newBin); err != nil {
		m.restartOldService(envVars)
		err = fmt.Errorf("install binary failed: %w", err)
		m.setState(StateFailed, "", err.Error())
		return err
	}

	m.setState(StateStarting, "Starting service and checking readiness", "")
	startCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = m.systemctl(startCtx, "start", m.cfg.ServiceName)
	cancel()
	if err != nil {
		return m.rollback(ctx, envVars, fmt.Sprintf("start service: %v", err), err)
	}
	if err := m.waitReady(ctx, envVars); err != nil {
		return m.rollback(ctx, envVars, fmt.Sprintf("readiness check failed: %v", err), err)
	}

	m.setState(StateCompleted, "Updated to "+versionTag, "")
	return nil
}

func (m *Manager) restartOldService(envVars map[string]string) {
	startCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = m.systemctl(startCtx, "start", m.cfg.ServiceName)
	healthCtx, healthCancel := context.WithTimeout(context.Background(), m.cfg.HealthTimeout)
	defer healthCancel()
	_ = m.waitReady(healthCtx, envVars)
}

func (m *Manager) rollback(ctx context.Context, envVars map[string]string, reason string, cause error) error {
	m.setState(StateRollingBack, "Rolling back previous binary: "+reason, "")
	stopCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	_ = m.systemctl(stopCtx, "stop", m.cfg.ServiceName)
	cancel()
	if err := m.restorePreviousBinary(); err != nil {
		msg := fmt.Sprintf("update failed (%s); rollback failed: %v. Database was not restored.", reason, err)
		m.setState(StateFailed, "", msg)
		return fmt.Errorf("%s: %w", msg, cause)
	}
	startCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	startErr := m.systemctl(startCtx, "start", m.cfg.ServiceName)
	cancel()
	if startErr != nil {
		msg := fmt.Sprintf("update failed (%s); previous binary restored but service failed to start: %v. Database was not restored.", reason, startErr)
		m.setState(StateFailed, "", msg)
		return fmt.Errorf("%s: %w", msg, cause)
	}
	if err := m.waitReady(ctx, envVars); err != nil {
		msg := fmt.Sprintf("update failed (%s); previous binary restored but readiness check failed: %v. Database was not restored.", reason, err)
		m.setState(StateFailed, "", msg)
		return fmt.Errorf("%s: %w", msg, cause)
	}
	m.setState(StateRolledBack, "Update failed and previous binary was restored. Database was not restored.", reason)
	return fmt.Errorf("%s: %w", reason, cause)
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	out, err := m.cfg.CommandRunner(ctx, "systemctl", args...)
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *Manager) resolveLatest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/releases/latest", m.cfg.APIBaseURL, m.cfg.Repo), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ai-routing-server-updater/"+version.Version)
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("resolve latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("resolve latest release: github returned %d", resp.StatusCode)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode latest release: %w", err)
	}
	tag := strings.TrimSpace(payload.TagName)
	if !versionPattern.MatchString(tag) {
		return "", fmt.Errorf("latest release has invalid tag %q", tag)
	}
	return tag, nil
}

func (m *Manager) installedVersion(ctx context.Context) string {
	versionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := m.cfg.CommandRunner(versionCtx, m.cfg.BinPath, "--version")
	if err != nil {
		return version.Version
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 {
		return fields[1]
	}
	return version.Version
}

func ensureFreeSpace(dir string, required int64) error {
	if required <= 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("prepare directory %s: %w", dir, err)
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return fmt.Errorf("statfs %s: %w", dir, err)
	}
	free := int64(stat.Bavail) * int64(stat.Bsize)
	if free < required {
		return fmt.Errorf("free space %d bytes is below required %d bytes in %s", free, required, dir)
	}
	return nil
}

func (m *Manager) downloadAndExtract(ctx context.Context, versionTag, workDir string) (string, *ReleaseManifest, error) {
	archiveName := fmt.Sprintf("ai-routing-server_%s_%s.tar.gz", m.cfg.PlatformOS, m.cfg.PlatformArch)
	baseURL := strings.TrimRight(m.cfg.DownloadBaseURL, "/")
	if baseURL == "" {
		baseURL = fmt.Sprintf("https://github.com/%s/releases/download/%s", m.cfg.Repo, url.PathEscape(versionTag))
	}

	publicKeyB64 := strings.TrimSpace(m.cfg.SigningPublicKeyB64)
	if m.cfg.RequireSignature && publicKeyB64 == "" {
		return "", nil, errors.New("release signature is required but no signing public key is configured")
	}

	var expected, actual string
	var manifestOut *ReleaseManifest
	var err error
	if publicKeyB64 != "" {
		manifestPath := filepath.Join(workDir, "manifest.json")
		sigPath := filepath.Join(workDir, "manifest.json.sig")
		if err := m.downloadFile(ctx, baseURL+"/manifest.json", manifestPath, 4<<20); err != nil {
			return "", nil, fmt.Errorf("download release manifest: %w", err)
		}
		if err := m.downloadFile(ctx, baseURL+"/manifest.json.sig", sigPath, 1<<20); err != nil {
			return "", nil, fmt.Errorf("download manifest signature: %w", err)
		}
		manifestRaw, err := os.ReadFile(manifestPath)
		if err != nil {
			return "", nil, err
		}
		sigRaw, err := os.ReadFile(sigPath)
		if err != nil {
			return "", nil, err
		}
		if err := VerifyReleaseManifest(manifestRaw, sigRaw, publicKeyB64); err != nil {
			return "", nil, fmt.Errorf("release manifest signature verification failed: %w", err)
		}
		var manifest ReleaseManifest
		if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
			return "", nil, fmt.Errorf("decode release manifest: %w", err)
		}
		if manifest.Version != "" && versionTag != "latest" && manifest.Version != versionTag {
			return "", nil, fmt.Errorf("manifest version %q does not match target %q", manifest.Version, versionTag)
		}
		asset, ok := manifest.Assets[archiveName]
		if !ok {
			return "", nil, fmt.Errorf("manifest does not list %s", archiveName)
		}
		expected = asset.SHA256
		manifestOut = &manifest
	} else {
		checksumsPath := filepath.Join(workDir, "checksums.txt")
		if err := m.downloadFile(ctx, baseURL+"/checksums.txt", checksumsPath, 4<<20); err != nil {
			return "", nil, fmt.Errorf("download checksums: %w", err)
		}
		expected, err = lookupChecksum(checksumsPath, archiveName)
		if err != nil {
			return "", nil, err
		}
	}

	archivePath := filepath.Join(workDir, archiveName)
	if err := m.downloadFile(ctx, baseURL+"/"+url.PathEscape(archiveName), archivePath, 256<<20); err != nil {
		return "", nil, fmt.Errorf("download archive: %w", err)
	}
	actual, err = fileSHA256(archivePath)
	if err != nil {
		return "", nil, err
	}
	if !strings.EqualFold(expected, actual) {
		return "", nil, fmt.Errorf("checksum verification failed for %s", archiveName)
	}
	binaryPath := filepath.Join(workDir, "ai-routing-server")
	if err := extractBinary(archivePath, binaryPath); err != nil {
		return "", nil, err
	}
	return binaryPath, manifestOut, nil
}

// ReleaseManifest is the signed metadata file published with each release.
type ReleaseManifest struct {
	Version            string                   `json:"version"`
	Commit             string                   `json:"commit"`
	Channel            string                   `json:"channel,omitempty"`
	MinimumUpgradeFrom string                   `json:"minimum_upgrade_from,omitempty"`
	SchemaVersion      int                      `json:"schema_version,omitempty"`
	RequiresMigration  bool                     `json:"requires_migration,omitempty"`
	RequiresRestart    bool                     `json:"requires_restart,omitempty"`
	RollbackCompatible *bool                    `json:"rollback_compatible,omitempty"`
	SecurityUpdate     bool                     `json:"security_update,omitempty"`
	Assets             map[string]ManifestAsset `json:"assets"`
}

// IsRollbackCompatible defaults to true when the manifest omits the field.
func (m *ReleaseManifest) IsRollbackCompatible() bool {
	if m == nil || m.RollbackCompatible == nil {
		return true
	}
	return *m.RollbackCompatible
}

// ManifestAsset describes a release archive.
type ManifestAsset struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// VerifyReleaseManifest checks an Ed25519 signature over manifest.json.
func VerifyReleaseManifest(manifest, signature []byte, publicKeyB64 string) error {
	pub, err := parseEd25519PublicKey(publicKeyB64)
	if err != nil {
		return err
	}
	sig, err := decodeSignature(signature)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, manifest, sig) {
		return errors.New("invalid manifest signature")
	}
	return nil
}

func parseEd25519PublicKey(publicKeyB64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKeyB64))
	if err != nil {
		return nil, fmt.Errorf("decode signing public key: %w", err)
	}
	if len(raw) == ed25519.PublicKeySize {
		return ed25519.PublicKey(raw), nil
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("signing public key is not PEM or raw base64")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse signing public key: %w", err)
	}
	edKey, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("signing public key is not Ed25519")
	}
	return edKey, nil
}

func decodeSignature(signature []byte) ([]byte, error) {
	if len(signature) == ed25519.SignatureSize {
		return signature, nil
	}
	trimmed := bytes.TrimSpace(signature)
	decoded, err := base64.StdEncoding.DecodeString(string(trimmed))
	if err == nil && len(decoded) == ed25519.SignatureSize {
		return decoded, nil
	}
	if len(trimmed) == ed25519.SignatureSize {
		return trimmed, nil
	}
	return nil, errors.New("invalid signature encoding")
}

func (m *Manager) downloadFile(ctx context.Context, fileURL, dest string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ai-routing-server-updater/"+version.Version)
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("download exceeds %d bytes", limit)
	}
	return f.Sync()
}

func lookupChecksum(checksumsPath, fileName string) (string, error) {
	f, err := os.Open(checksumsPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(strings.TrimSpace(scanner.Text()))
		if len(fields) >= 2 && fields[1] == fileName {
			if len(fields[0]) != 64 {
				return "", fmt.Errorf("invalid checksum format for %s", fileName)
			}
			if _, err := hex.DecodeString(fields[0]); err != nil {
				return "", fmt.Errorf("invalid checksum value for %s", fileName)
			}
			return fields[0], nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("checksum for %s was not found in checksums.txt", fileName)
}

func extractBinary(archivePath, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open archive gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		name := strings.TrimPrefix(filepath.Clean(hdr.Name), "./")
		if name != "ai-routing-server" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("archive entry ai-routing-server is not a regular file")
		}
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, 256<<20)); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Sync(); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}
	return errors.New("archive does not contain ai-routing-server binary")
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (m *Manager) installBinary(newBin string) error {
	prevPath := m.cfg.BinPath + ".prev"
	if err := copyFile(m.cfg.BinPath, prevPath, 0755); err != nil {
		return fmt.Errorf("backup current binary: %w", err)
	}
	tmpPath := m.cfg.BinPath + ".new"
	if err := copyFile(newBin, tmpPath, 0755); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("stage new binary: %w", err)
	}
	if err := os.Rename(tmpPath, m.cfg.BinPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("swap binary: %w", err)
	}
	return nil
}

func (m *Manager) restorePreviousBinary() error {
	prevPath := m.cfg.BinPath + ".prev"
	if _, err := os.Stat(prevPath); err != nil {
		return fmt.Errorf("previous binary backup not found: %w", err)
	}
	tmpPath := m.cfg.BinPath + ".rollback"
	if err := copyFile(prevPath, tmpPath, 0755); err != nil {
		return fmt.Errorf("stage rollback binary: %w", err)
	}
	if err := os.Rename(tmpPath, m.cfg.BinPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("restore previous binary: %w", err)
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func (m *Manager) waitReady(ctx context.Context, envVars map[string]string) error {
	url := healthCheckURL(envVars)
	deadline := time.Now().Add(m.cfg.HealthTimeout)
	client := &http.Client{Timeout: 3 * time.Second}
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err == nil {
			resp, reqErr := client.Do(req)
			if reqErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
				lastErr = fmt.Errorf("readyz returned HTTP %d", resp.StatusCode)
			} else {
				lastErr = reqErr
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if lastErr == nil {
				lastErr = errors.New("readiness timeout")
			}
			return fmt.Errorf("%s did not become ready within %s: %w", url, m.cfg.HealthTimeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// healthCheckURL derives the local /readyz URL from LISTEN_ADDR or PORT.
func healthCheckURL(envVars map[string]string) string {
	addr := strings.TrimSpace(envVars["LISTEN_ADDR"])
	if addr == "" {
		if port := strings.TrimSpace(envVars["PORT"]); port != "" {
			addr = ":" + port
		} else {
			addr = ":8080"
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return "http://127.0.0.1:8080/readyz"
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/readyz"
}

// ParseEnvFile parses a KEY=VALUE systemd EnvironmentFile without executing it.
func ParseEnvFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key != "" {
			out[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListenAndServe exposes the updater over a local Unix socket.
func (m *Manager) ListenAndServe(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(m.cfg.SocketPath), 0755); err != nil {
		return fmt.Errorf("create socket dir: %w", err)
	}
	if _, err := os.Stat(m.cfg.SocketPath); err == nil {
		if conn, dialErr := net.DialTimeout("unix", m.cfg.SocketPath, time.Second); dialErr == nil {
			_ = conn.Close()
			return fmt.Errorf("another updater is already listening on %s", m.cfg.SocketPath)
		}
		_ = os.Remove(m.cfg.SocketPath)
	}
	ln, err := net.Listen("unix", m.cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("listen unix socket: %w", err)
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(m.cfg.SocketPath)
	}()
	if err := os.Chmod(m.cfg.SocketPath, 0660); err != nil {
		return fmt.Errorf("chmod updater socket: %w", err)
	}
	if grp, err := user.LookupGroup(m.cfg.SocketGroup); err == nil {
		if gid, convErr := strconv.Atoi(grp.Gid); convErr == nil {
			_ = os.Chown(m.cfg.SocketPath, -1, gid)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, m.State())
	})
	mux.HandleFunc("/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var req struct {
			Version string `json:"version"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		st, err := m.Trigger(req.Version)
		if errors.Is(err, ErrBusy) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, st)
	})

	mux.HandleFunc("/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut && r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var req struct {
			BackupKeep *int `json:"backup_keep"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		if req.BackupKeep == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "backup_keep is required"})
			return
		}
		st, err := m.SetBackupKeep(*req.BackupKeep)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	mux.HandleFunc("/rollback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		st, err := m.TriggerRollback()
		if errors.Is(err, ErrBusy) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, st)
	})

	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
