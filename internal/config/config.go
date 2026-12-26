package config

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Codex OAuth defaults match the public Codex CLI login flow.
const (
	DefaultCodexOAuthIssuer   = "https://auth.openai.com"
	DefaultCodexOAuthClientID = "app_EMoamEEZ73f0CkXaXp7hrann"
)

// CodexOAuthConfig holds bootstrap settings for the Codex (ChatGPT subscription)
// OAuth login and token refresh endpoints.
type CodexOAuthConfig struct {
	Issuer      string
	ClientID    string
	RedirectURI string
}

// Config holds minimal bootstrap settings read from environment variables.
// All operational settings live in PostgreSQL and are managed via the Admin UI.
type Config struct {
	DatabaseURL       string
	MasterKeyBytes    []byte
	MasterKeyWarning  string
	ListenAddr        string
	AdminListenAddr   string
	SecureCookies     bool
	ReadHeaderTimeout time.Duration
	UpstreamTimeout   time.Duration
	ShutdownTimeout   time.Duration
	CodexOAuth        CodexOAuthConfig
}

// Load parses bootstrap environment variables and validates required inputs.
func Load() (*Config, error) {
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}

	rawKey := strings.TrimSpace(os.Getenv("MASTER_KEY"))
	if rawKey == "" {
		return nil, errors.New("MASTER_KEY is required")
	}

	keyBytes, warning, err := parseMasterKey(rawKey)
	if err != nil {
		return nil, err
	}

	listenAddr := strings.TrimSpace(os.Getenv("LISTEN_ADDR"))
	if listenAddr == "" {
		if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
			listenAddr = ":" + port
		} else {
			listenAddr = ":8080"
		}
	}

	adminListenAddr := strings.TrimSpace(os.Getenv("ADMIN_LISTEN_ADDR"))

	secureCookies := false
	if raw := strings.TrimSpace(os.Getenv("SECURE_COOKIES")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid SECURE_COOKIES %q: %w", raw, err)
		}
		secureCookies = parsed
	}

	readHeaderTimeout := 10 * time.Second
	if raw := strings.TrimSpace(os.Getenv("READ_HEADER_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid READ_HEADER_TIMEOUT %q: %w", raw, err)
		}
		readHeaderTimeout = d
	}

	upstreamTimeout := 10 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("UPSTREAM_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid UPSTREAM_TIMEOUT %q: %w", raw, err)
		}
		upstreamTimeout = d
	}

	shutdownTimeout := 30 * time.Second
	if raw := strings.TrimSpace(os.Getenv("SHUTDOWN_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("invalid SHUTDOWN_TIMEOUT %q: must be a positive duration", raw)
		}
		shutdownTimeout = d
	}

	codexOAuth, err := loadCodexOAuthConfig()
	if err != nil {
		return nil, err
	}

	return &Config{
		DatabaseURL:       dbURL,
		MasterKeyBytes:    keyBytes,
		MasterKeyWarning:  warning,
		ListenAddr:        listenAddr,
		AdminListenAddr:   adminListenAddr,
		SecureCookies:     secureCookies,
		ReadHeaderTimeout: readHeaderTimeout,
		UpstreamTimeout:   upstreamTimeout,
		ShutdownTimeout:   shutdownTimeout,
		CodexOAuth:        codexOAuth,
	}, nil
}

func loadCodexOAuthConfig() (CodexOAuthConfig, error) {
	issuer := strings.TrimRight(strings.TrimSpace(os.Getenv("CODEX_OAUTH_ISSUER")), "/")
	if issuer == "" {
		issuer = DefaultCodexOAuthIssuer
	}
	if err := validateHTTPURL("CODEX_OAUTH_ISSUER", issuer); err != nil {
		return CodexOAuthConfig{}, err
	}
	clientID := strings.TrimSpace(os.Getenv("CODEX_OAUTH_CLIENT_ID"))
	if clientID == "" {
		clientID = DefaultCodexOAuthClientID
	}
	redirectURI := strings.TrimSpace(os.Getenv("CODEX_OAUTH_REDIRECT_URI"))
	if redirectURI != "" {
		if err := validateHTTPURL("CODEX_OAUTH_REDIRECT_URI", redirectURI); err != nil {
			return CodexOAuthConfig{}, err
		}
	}
	return CodexOAuthConfig{
		Issuer:      issuer,
		ClientID:    clientID,
		RedirectURI: redirectURI,
	}, nil
}

func validateHTTPURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid %s %q: must be a valid http/https URL", name, raw)
	}
	return nil
}

func parseMasterKey(raw string) ([]byte, string, error) {
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil && len(decoded) == 32 {
		return decoded, "", nil
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(raw); err == nil && len(decoded) == 32 {
		return decoded, "", nil
	}
	if len(raw) == 64 {
		if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, "", nil
		}
	}

	// Non-conforming long values (passphrases, placeholders) are rejected so a
	// weak human-chosen key is not silently hashed into the master encryption key.
	if len(raw) >= 32 {
		return nil, "", errors.New("MASTER_KEY must decode to exactly 32 bytes as base64 or 64-character hex; a passphrase of 32+ characters is not accepted")
	}
	sum := sha256.Sum256([]byte(raw))
	warning := "MASTER_KEY is shorter than 32 bytes; using SHA-256 derived key — configure a 32-byte base64/hex key in production"
	return sum[:], warning, nil
}
