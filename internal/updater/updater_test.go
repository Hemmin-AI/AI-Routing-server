package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	if len(calls) < 2 || !strings.Contains(calls[0], "stop") || !strings.Contains(calls[1], "start") {
		t.Fatalf("unexpected systemctl calls: %v", calls)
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
	// Verify error response for invalid version.
	if _, err := client.Trigger(ctx, "../bad"); err == nil {
		t.Fatal("expected invalid version error")
	}
	cancel()
}
