package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/backup"
)

func TestParseEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	content := "# comment\nDATABASE_URL=postgres://user:pass@localhost/db\nLISTEN_ADDR=\":8080\"\nexport MASTER_KEY='abc'\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	env, err := ParseEnvFile(path)
	if err != nil {
		t.Fatalf("ParseEnvFile: %v", err)
	}
	if env["DATABASE_URL"] != "postgres://user:pass@localhost/db" || env["LISTEN_ADDR"] != ":8080" || env["MASTER_KEY"] != "abc" {
		t.Fatalf("unexpected env map: %+v", env)
	}
}

func TestHealthCheckURL(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"LISTEN_ADDR": ":8080"}, "http://127.0.0.1:8080/readyz"},
		{map[string]string{"LISTEN_ADDR": "0.0.0.0:9091"}, "http://127.0.0.1:9091/readyz"},
		{map[string]string{"LISTEN_ADDR": "127.0.0.1:8091"}, "http://127.0.0.1:8091/readyz"},
		{map[string]string{"PORT": "7070"}, "http://127.0.0.1:7070/readyz"},
		{map[string]string{}, "http://127.0.0.1:8080/readyz"},
	}
	for _, tc := range cases {
		if got := healthCheckURL(tc.env); got != tc.want {
			t.Errorf("healthCheckURL(%v) = %q, want %q", tc.env, got, tc.want)
		}
	}
}

func buildArchive(t *testing.T, binaryContent []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "ai-routing-server", Mode: 0755, Size: int64(len(binaryContent)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(binaryContent); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestUpdateFlowSuccessAndRollback(t *testing.T) {
	archiveBytes, archiveSum := buildArchive(t, []byte("new-binary"))
	archiveName := "ai-routing-server_linux_amd64.tar.gz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + archiveName:
			_, _ = w.Write(archiveBytes)
		case "/checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", archiveSum, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ready.Close()
	readyURL := strings.TrimPrefix(ready.URL, "http://")

	dir := t.TempDir()
	binPath := filepath.Join(dir, "ai-routing-server")
	if err := os.WriteFile(binPath, []byte("old-binary"), 0755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}
	envFile := filepath.Join(dir, "server.env")
	envContent := fmt.Sprintf("DATABASE_URL=postgres://user:pass@localhost/db\nLISTEN_ADDR=%s\n", readyURL)
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	var calls []string
	var backupCalled bool
	mgr := NewManager(Config{
		SocketPath:      filepath.Join(dir, "updater.sock"),
		StateFile:       filepath.Join(dir, "state.json"),
		BinPath:         binPath,
		EnvFile:         envFile,
		ServiceName:     "ai-routing-server",
		BackupDir:       filepath.Join(dir, "backups"),
		BackupKeep:      2,
		HealthTimeout:   2 * time.Second,
		DownloadBaseURL: srv.URL,
		PlatformOS:      "linux",
		PlatformArch:    "amd64",
		CommandRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			return []byte("ok"), nil
		},
		BackupFunc: func(ctx context.Context, databaseURL string, opts backup.BackupOptions) (backup.BackupResult, error) {
			backupCalled = true
			return backup.BackupResult{Path: filepath.Join(opts.Directory, "backup.dump")}, nil
		},
	})

	if _, err := mgr.Trigger("v0.2.0"); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if !st.Running && st.State != StateDownloading {
			if st.State != StateCompleted {
				t.Fatalf("expected completed state, got %+v", st)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := mgr.State(); st.State != StateCompleted {
		t.Fatalf("expected completed state, got %+v", st)
	}
	if !backupCalled {
		t.Fatal("expected backup to be called")
	}
	got, _ := os.ReadFile(binPath)
	if string(got) != "new-binary" {
		t.Fatalf("expected new binary installed, got %q", string(got))
	}
	var sc []string
	for _, call := range calls {
		if strings.HasPrefix(call, "systemctl ") {
			sc = append(sc, call)
		}
	}
	if len(sc) < 2 || !strings.Contains(sc[0], "stop") || !strings.Contains(sc[1], "start") {
		t.Fatalf("unexpected systemctl calls: %v", sc)
	}
	st := mgr.State()
	if !st.CanRollback || len(st.History) == 0 {
		t.Fatalf("expected rollback capability and history after update, got %+v", st)
	}

	if _, err := mgr.TriggerRollback(); err != nil {
		t.Fatalf("TriggerRollback: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st = mgr.State()
		if !st.Running && st.State == StateRolledBack {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.State != StateRolledBack {
		t.Fatalf("expected rolled_back after manual rollback, got %+v", st)
	}
	got, _ = os.ReadFile(binPath)
	if string(got) != "old-binary" {
		t.Fatalf("expected old binary restored after manual rollback, got %q", string(got))
	}
	if len(st.History) < 2 {
		t.Fatalf("expected history entries for update and rollback, got %+v", st.History)
	}
}

func TestUpdateFlowRollbackOnUnhealthy(t *testing.T) {
	archiveBytes, archiveSum := buildArchive(t, []byte("bad-binary"))
	archiveName := "ai-routing-server_linux_amd64.tar.gz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + archiveName:
			_, _ = w.Write(archiveBytes)
		case "/checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", archiveSum, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	unhealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "not ready", http.StatusServiceUnavailable)
	}))
	defer unhealthy.Close()
	readyURL := strings.TrimPrefix(unhealthy.URL, "http://")

	dir := t.TempDir()
	binPath := filepath.Join(dir, "ai-routing-server")
	if err := os.WriteFile(binPath, []byte("old-binary"), 0755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}
	envFile := filepath.Join(dir, "server.env")
	if err := os.WriteFile(envFile, []byte("DATABASE_URL=postgres://x\nLISTEN_ADDR="+readyURL+"\n"), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	mgr := NewManager(Config{
		StateFile:       filepath.Join(dir, "state.json"),
		BinPath:         binPath,
		EnvFile:         envFile,
		BackupDir:       filepath.Join(dir, "backups"),
		HealthTimeout:   300 * time.Millisecond,
		DownloadBaseURL: srv.URL,
		PlatformOS:      "linux",
		PlatformArch:    "amd64",
		CommandRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("ok"), nil
		},
		BackupFunc: func(ctx context.Context, databaseURL string, opts backup.BackupOptions) (backup.BackupResult, error) {
			return backup.BackupResult{Path: filepath.Join(opts.Directory, "backup.dump")}, nil
		},
	})
	if _, err := mgr.Trigger("v0.2.0"); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if !st.Running && st.State == StateFailed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := mgr.State()
	if st.State != StateFailed || !strings.Contains(st.Error, "previous binary restored") {
		t.Fatalf("expected rollback state, got %+v", st)
	}
	got, _ := os.ReadFile(binPath)
	if string(got) != "old-binary" {
		t.Fatalf("expected old binary restored, got %q", string(got))
	}
}

func TestUnixSocketClient(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "updater.sock")
	stateFile := filepath.Join(dir, "state.json")
	mgr := NewManager(Config{
		SocketPath:      sock,
		StateFile:       stateFile,
		BinPath:         filepath.Join(dir, "bin"),
		EnvFile:         filepath.Join(dir, "env"),
		BackupDir:       filepath.Join(dir, "backups"),
		HealthTimeout:   200 * time.Millisecond,
		DownloadBaseURL: "http://127.0.0.1:1",
		PlatformOS:      "linux",
		PlatformArch:    "amd64",
		CommandRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("ok"), nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = mgr.ListenAndServe(ctx) }()
	// wait for socket
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	client := NewClient(sock)
	st, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("client Status: %v", err)
	}
	if st.State != StateIdle {
		t.Fatalf("expected idle state, got %+v", st)
	}
	st, err = client.SetBackupKeep(ctx, 3)
	if err != nil {
		t.Fatalf("SetBackupKeep: %v", err)
	}
	if st.BackupKeep != 3 {
		t.Fatalf("expected backup_keep=3, got %+v", st)
	}
	// Verify error response for invalid version.
	if _, err := client.Trigger(ctx, "../bad"); err == nil {
		t.Fatal("expected invalid version error")
	}
	cancel()
}

func TestVerifyReleaseManifest(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	pubB64 := base64.StdEncoding.EncodeToString(pubPEM)
	manifest := []byte(`{"version":"v0.2.0","assets":{}}`)
	sig := ed25519.Sign(priv, manifest)

	if err := VerifyReleaseManifest(manifest, sig, pubB64); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifyReleaseManifest(append(append([]byte{}, manifest...), ' '), sig, pubB64); err == nil {
		t.Fatal("tampered manifest accepted")
	}
	if err := VerifyReleaseManifest(manifest, ed25519.Sign(priv, []byte("other")), pubB64); err == nil {
		t.Fatal("wrong signature accepted")
	}
}

func TestDowngradeBlocked(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "ai-routing-server")
	if err := os.WriteFile(binPath, []byte("old-binary"), 0755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	envFile := filepath.Join(dir, "server.env")
	if err := os.WriteFile(envFile, []byte("DATABASE_URL=postgres://x\n"), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	mgr := NewManager(Config{
		StateFile:       filepath.Join(dir, "state.json"),
		BinPath:         binPath,
		EnvFile:         envFile,
		BackupDir:       filepath.Join(dir, "backups"),
		DownloadBaseURL: "http://127.0.0.1:1",
		PlatformOS:      "linux",
		PlatformArch:    "amd64",
		CommandRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == binPath {
				return []byte("ai-routing-server v0.5.0\n"), nil
			}
			return []byte("ok"), nil
		},
	})
	if _, err := mgr.Trigger("v0.4.0"); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if !st.Running && st.State == StateFailed {
			if !strings.Contains(st.Error, "downgrade") {
				t.Fatalf("unexpected error: %+v", st)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("downgrade was not blocked: %+v", mgr.State())
}

func TestSignedManifestUpdateFlow(t *testing.T) {
	archiveBytes, archiveSum := buildArchive(t, []byte("signed-new-binary"))
	archiveName := "ai-routing-server_linux_amd64.tar.gz"
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	manifest := map[string]any{
		"version":              "v0.2.0",
		"commit":               "abc1234",
		"channel":              "stable",
		"minimum_upgrade_from": "v0.1.0",
		"schema_version":       11,
		"requires_migration":   true,
		"requires_restart":     true,
		"rollback_compatible":  true,
		"assets": map[string]any{
			archiveName: map[string]any{"sha256": archiveSum, "size": len(archiveBytes)},
		},
	}
	manifestRaw, _ := json.Marshal(manifest)
	sig := ed25519.Sign(priv, manifestRaw)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(manifestRaw)
		case "/manifest.json.sig":
			_, _ = w.Write(sig)
		case "/" + archiveName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	}))
	defer ready.Close()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "ai-routing-server")
	if err := os.WriteFile(binPath, []byte("old-binary"), 0755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}
	envFile := filepath.Join(dir, "server.env")
	envContent := "DATABASE_URL=postgres://user:pass@localhost/db\nLISTEN_ADDR=" + strings.TrimPrefix(ready.URL, "http://") + "\n"
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	mgr := NewManager(Config{
		StateFile:           filepath.Join(dir, "state.json"),
		BinPath:             binPath,
		EnvFile:             envFile,
		BackupDir:           filepath.Join(dir, "backups"),
		HealthTimeout:       2 * time.Second,
		DownloadBaseURL:     srv.URL,
		PlatformOS:          "linux",
		PlatformArch:        "amd64",
		SigningPublicKeyB64: pubB64,
		CommandRunner: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == binPath && len(args) > 0 && args[0] == "--version" {
				return []byte("ai-routing-server v0.1.0\n"), nil
			}
			return []byte("ok"), nil
		},
		BackupFunc: func(ctx context.Context, databaseURL string, opts backup.BackupOptions) (backup.BackupResult, error) {
			return backup.BackupResult{Path: filepath.Join(opts.Directory, "backup.dump")}, nil
		},
	})
	if _, err := mgr.Trigger("v0.2.0"); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if !st.Running && st.State != StateDownloading {
			if st.State != StateCompleted {
				t.Fatalf("expected completed, got %+v", st)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := mgr.State()
	if st.State != StateCompleted || st.SchemaVersion != 11 || !st.CanRollback {
		t.Fatalf("unexpected signed update state: %+v", st)
	}
	got, _ := os.ReadFile(binPath)
	if string(got) != "signed-new-binary" {
		t.Fatalf("unexpected binary: %q", string(got))
	}
}
