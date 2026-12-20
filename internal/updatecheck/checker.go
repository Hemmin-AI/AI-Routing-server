// Package updatecheck periodically checks GitHub Releases for newer server versions.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
)

const (
	DefaultRepo    = "Hemmin-AI/AI-Routing-server"
	DefaultAPIBase = "https://api.github.com"
)

// Config controls the release update checker.
type Config struct {
	Enabled        bool
	Repo           string
	Interval       time.Duration
	APIBaseURL     string
	CurrentVersion string
	HTTPClient     *http.Client
}

// Status is the cached result of the latest update check.
type Status struct {
	Enabled         bool   `json:"enabled"`
	Repo            string `json:"repo"`
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url"`
	ReleaseName     string `json:"release_name"`
	ReleaseNotes    string `json:"release_notes"`
	PublishedAt     string `json:"published_at"`
	CheckedAt       string `json:"checked_at"`
	IntervalSeconds int64  `json:"interval_seconds"`
	Error           string `json:"error,omitempty"`
}

// Checker fetches and caches the latest GitHub Release metadata.
type Checker struct {
	cfg    Config
	client *http.Client

	mu     sync.Mutex
	status Status
}

// ConfigFromEnv builds checker configuration from environment variables.
//
// UPDATE_CHECK_ENABLED   default true
// UPDATE_CHECK_INTERVAL  default 24h (Go duration string)
// UPDATE_REPO            default Hemmin-AI/AI-Routing-server
// UPDATE_API_BASE_URL    default https://api.github.com (mirrors/tests)
func ConfigFromEnv() Config {
	enabled := true
	if raw := strings.TrimSpace(os.Getenv("UPDATE_CHECK_ENABLED")); raw != "" {
		if parsed, err := strconv.ParseBool(raw); err == nil {
			enabled = parsed
		}
	}

	interval := 24 * time.Hour
	if raw := strings.TrimSpace(os.Getenv("UPDATE_CHECK_INTERVAL")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed >= time.Second {
			interval = parsed
		}
	}

	repo := strings.TrimSpace(os.Getenv("UPDATE_REPO"))
	if repo == "" {
		repo = DefaultRepo
	}
	apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("UPDATE_API_BASE_URL")), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}

	return Config{
		Enabled:        enabled,
		Repo:           repo,
		Interval:       interval,
		APIBaseURL:     apiBase,
		CurrentVersion: version.Version,
	}
}

// New creates a Checker using cfg. Defaults are applied to zero values.
func New(cfg Config) *Checker {
	if cfg.Repo == "" {
		cfg.Repo = DefaultRepo
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 24 * time.Hour
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = DefaultAPIBase
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	if cfg.CurrentVersion == "" {
		cfg.CurrentVersion = version.Version
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	return &Checker{
		cfg:    cfg,
		client: client,
		status: Status{
			Enabled:         cfg.Enabled,
			Repo:            cfg.Repo,
			CurrentVersion:  cfg.CurrentVersion,
			IntervalSeconds: int64(cfg.Interval.Seconds()),
		},
	}
}

// Start runs the initial check and periodic checks until ctx is cancelled.
func (c *Checker) Start(ctx context.Context) {
	if !c.cfg.Enabled {
		return
	}
	go func() {
		_, _ = c.CheckNow(ctx)
		ticker := time.NewTicker(c.cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = c.CheckNow(ctx)
			}
		}
	}()
}

// Status returns the cached check result.
func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

type releasePayload struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

// CheckNow queries GitHub Releases and updates the cached status.
func (c *Checker) CheckNow(ctx context.Context) (Status, error) {
	if !c.cfg.Enabled {
		return c.Status(), nil
	}

	checkedAt := time.Now().UTC().Format(time.RFC3339)
	next := Status{
		Enabled:         true,
		Repo:            c.cfg.Repo,
		CurrentVersion:  c.cfg.CurrentVersion,
		CheckedAt:       checkedAt,
		IntervalSeconds: int64(c.cfg.Interval.Seconds()),
	}

	release, err := c.fetchLatest(ctx)
	if err != nil {
		next.Error = err.Error()
		c.mu.Lock()
		c.status = next
		c.mu.Unlock()
		return next, err
	}

	next.LatestVersion = strings.TrimSpace(release.TagName)
	next.ReleaseURL = release.HTMLURL
	next.ReleaseName = release.Name
	next.ReleaseNotes = release.Body
	next.PublishedAt = release.PublishedAt
	next.UpdateAvailable = IsNewer(next.LatestVersion, c.cfg.CurrentVersion)

	c.mu.Lock()
	c.status = next
	c.mu.Unlock()
	return next, nil
}

func (c *Checker) fetchLatest(ctx context.Context) (releasePayload, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", c.cfg.APIBaseURL, c.cfg.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return releasePayload{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ai-routing-server/"+c.cfg.CurrentVersion)

	resp, err := c.client.Do(req)
	if err != nil {
		return releasePayload{}, fmt.Errorf("update check request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			return releasePayload{}, fmt.Errorf("github releases API returned %d: %s", resp.StatusCode, msg)
		}
		return releasePayload{}, fmt.Errorf("github releases API returned %d", resp.StatusCode)
	}

	var release releasePayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return releasePayload{}, fmt.Errorf("decode github release: %w", err)
	}
	if release.Draft || release.Prerelease || strings.TrimSpace(release.TagName) == "" {
		return releasePayload{}, errors.New("latest release is missing or not a stable tag")
	}
	return release, nil
}

// IsNewer reports whether latest is a newer semantic version than current.
// Non-semantic current versions (for example "dev") never report an update.
func IsNewer(latest, current string) bool {
	cur, ok := parseSemver(current)
	if !ok {
		return false
	}
	lat, ok := parseSemver(latest)
	if !ok {
		return false
	}
	return compareSemver(lat, cur) > 0
}

type semver struct {
	core [3]int
	pre  string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, false
	}
	var v semver
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return semver{}, false
		}
		v.core[i] = n
	}
	v.pre = pre
	return v, true
}

func compareSemver(a, b semver) int {
	for i := 0; i < 3; i++ {
		if a.core[i] > b.core[i] {
			return 1
		}
		if a.core[i] < b.core[i] {
			return -1
		}
	}
	// A pre-release is lower than the corresponding stable release.
	switch {
	case a.pre == "" && b.pre == "":
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	case a.pre > b.pre:
		return 1
	case a.pre < b.pre:
		return -1
	default:
		return 0
	}
}
