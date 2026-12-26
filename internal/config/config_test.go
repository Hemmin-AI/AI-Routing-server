package config

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestLoadValidationAndDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("MASTER_KEY", "")
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("PORT", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when DATABASE_URL is empty")
	}

	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/db")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when MASTER_KEY is empty")
	}

	raw32 := make([]byte, 32)
	for i := range raw32 {
		raw32[i] = byte(i + 1)
	}
	t.Setenv("MASTER_KEY", base64.StdEncoding.EncodeToString(raw32))
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ListenAddr != ":8080" {
		t.Fatalf("expected default ListenAddr :8080, got %q", cfg.ListenAddr)
	}
	if cfg.SecureCookies {
		t.Fatal("expected SecureCookies default false")
	}
	if cfg.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("unexpected ReadHeaderTimeout: %v", cfg.ReadHeaderTimeout)
	}
	if cfg.UpstreamTimeout != 10*time.Minute {
		t.Fatalf("unexpected UpstreamTimeout: %v", cfg.UpstreamTimeout)
	}
	if cfg.ShutdownTimeout != 30*time.Second {
		t.Fatalf("unexpected ShutdownTimeout: %v", cfg.ShutdownTimeout)
	}
	if cfg.MasterKeyWarning != "" {
		t.Fatalf("expected no warning for 32-byte base64 key, got %q", cfg.MasterKeyWarning)
	}
	if len(cfg.MasterKeyBytes) != 32 {
		t.Fatalf("expected 32 key bytes, got %d", len(cfg.MasterKeyBytes))
	}

	t.Setenv("MASTER_KEY", hex.EncodeToString(raw32))
	cfg, err = Load()
	if err != nil || cfg.MasterKeyWarning != "" {
		t.Fatalf("expected clean hex key load, err=%v warning=%q", err, cfg.MasterKeyWarning)
	}

	t.Setenv("MASTER_KEY", "short-dev-key")
	t.Setenv("LISTEN_ADDR", "127.0.0.1:8091")
	t.Setenv("ADMIN_LISTEN_ADDR", "127.0.0.1:8092")
	t.Setenv("SECURE_COOKIES", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error with passphrase: %v", err)
	}
	if !strings.Contains(cfg.MasterKeyWarning, "shorter than 32 bytes") {
		t.Fatalf("expected short-key warning, got %q", cfg.MasterKeyWarning)
	}
	if len(cfg.MasterKeyBytes) != 32 {
		t.Fatalf("expected SHA-256 derived 32 bytes, got %d", len(cfg.MasterKeyBytes))
	}
	if cfg.ListenAddr != "127.0.0.1:8091" || cfg.AdminListenAddr != "127.0.0.1:8092" || !cfg.SecureCookies {
		t.Fatalf("unexpected custom config fields: %+v", cfg)
	}
}

func TestLoadListenAddrUsesPortFallback(t *testing.T) {
	raw32 := make([]byte, 32)
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/db")
	t.Setenv("MASTER_KEY", base64.StdEncoding.EncodeToString(raw32))
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("PORT", "9090")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ListenAddr != ":9090" {
		t.Fatalf("expected ListenAddr from PORT, got %q", cfg.ListenAddr)
	}

	t.Setenv("LISTEN_ADDR", "127.0.0.1:7070")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:7070" {
		t.Fatalf("expected LISTEN_ADDR to take precedence over PORT, got %q", cfg.ListenAddr)
	}
}

func TestLoadCodexOAuthConfig(t *testing.T) {
	raw32 := make([]byte, 32)
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/db")
	t.Setenv("MASTER_KEY", base64.StdEncoding.EncodeToString(raw32))
	t.Setenv("CODEX_OAUTH_ISSUER", "")
	t.Setenv("CODEX_OAUTH_CLIENT_ID", "")
	t.Setenv("CODEX_OAUTH_REDIRECT_URI", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfg.CodexOAuth.Issuer != DefaultCodexOAuthIssuer ||
		cfg.CodexOAuth.ClientID != DefaultCodexOAuthClientID ||
		cfg.CodexOAuth.RedirectURI != "" {
		t.Fatalf("unexpected default CodexOAuth config: %+v", cfg.CodexOAuth)
	}

	t.Setenv("CODEX_OAUTH_ISSUER", "https://auth.example.test/")
	t.Setenv("CODEX_OAUTH_CLIENT_ID", "custom-client")
	t.Setenv("CODEX_OAUTH_REDIRECT_URI", "https://router.example.test/api/codex/oauth/callback")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load overrides: %v", err)
	}
	if cfg.CodexOAuth.Issuer != "https://auth.example.test" ||
		cfg.CodexOAuth.ClientID != "custom-client" ||
		cfg.CodexOAuth.RedirectURI != "https://router.example.test/api/codex/oauth/callback" {
		t.Fatalf("unexpected overridden CodexOAuth config: %+v", cfg.CodexOAuth)
	}

	t.Setenv("CODEX_OAUTH_ISSUER", "not-a-url")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CODEX_OAUTH_ISSUER") {
		t.Fatalf("expected invalid CODEX_OAUTH_ISSUER error, got %v", err)
	}
	t.Setenv("CODEX_OAUTH_ISSUER", "https://auth.example.test")
	t.Setenv("CODEX_OAUTH_REDIRECT_URI", "ftp://router.example.test/callback")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CODEX_OAUTH_REDIRECT_URI") {
		t.Fatalf("expected invalid CODEX_OAUTH_REDIRECT_URI error, got %v", err)
	}
}
