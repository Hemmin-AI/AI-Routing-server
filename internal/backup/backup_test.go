package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChecksumSidecarAndVerification(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ai-routing-server_test.dump")
	if err := os.WriteFile(file, []byte("backup-content"), 0600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	checksum, err := writeChecksumSidecar(file)
	if err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	got, err := VerifyFile(file)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got != checksum {
		t.Fatalf("checksum mismatch: %s != %s", got, checksum)
	}
	if err := os.WriteFile(file, []byte("tampered"), 0600); err != nil {
		t.Fatalf("write tampered: %v", err)
	}
	if _, err := VerifyFile(file); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
}

func TestRotateBackups(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"ai-routing-server_20260101T000000Z.dump",
		"ai-routing-server_20260102T000000Z.dump",
		"ai-routing-server_20260103T000000Z.dump",
		"other.dump",
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	removed, err := rotateBackups(dir, 2)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(removed) != 1 || !strings.HasSuffix(removed[0], "20260101T000000Z.dump") {
		t.Fatalf("unexpected removed files: %v", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "other.dump")); err != nil {
		t.Fatalf("unrelated file should remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ai-routing-server_20260102T000000Z.dump")); err != nil {
		t.Fatalf("newer backup should remain: %v", err)
	}
}
