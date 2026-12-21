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
	Channel        string
	APIBaseURL     string
	CurrentVersion string
	HTTPClient     *http.Client
	Notifier       func(Status)
}

// Status is the cached result of the latest update check.
type Status struct {
	Enabled         bool   `json:"enabled"`
	Repo            string `json:"repo"`
	Channel         string `json:"channel"`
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
	client   *http.Client
	wake     chan struct{}
	notifier func(Status)

	mu     sync.Mutex
	cfg    Config
	status Status
}

// ConfigFromEnv builds checker configuration from environment variables.
//
// UPDATE_CHECK_ENABLED   default true
// UPDATE_CHECK_INTERVAL  default 24h (Go duration string)
// UPDATE_CHANNEL         stable (default) or beta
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

	channel := strings.ToLower(strings.TrimSpace(os.Getenv("UPDATE_CHANNEL")))
	if channel != "beta" {
		channel = "stable"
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
		Channel:        channel,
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
	if cfg.Channel != "beta" {
		cfg.Channel = "stable"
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
		client:   client,
		wake:     make(chan struct{}, 1),
		notifier: cfg.Notifier,
		cfg:      cfg,
		status: Status{
			Enabled:         cfg.Enabled,
			Repo:            cfg.Repo,
			Channel:         cfg.Channel,
			CurrentVersion:  cfg.CurrentVersion,
			IntervalSeconds: int64(cfg.Interval.Seconds()),
		},
	}
}

// SetNotifier registers a callback invoked after a check finds an available update.
func (c *Checker) SetNotifier(fn func(Status)) {
	c.mu.Lock()
	c.notifier = fn
	c.mu.Unlock()
}

// Configure updates the checker settings at runtime and wakes the background loop.
func (c *Checker) Configure(enabled bool, interval time.Duration, channel string) {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	channel = strings.ToLower(strings.TrimSpace(channel))
	if channel != "beta" {
		channel = "stable"
	}
	c.mu.Lock()
	c.cfg.Enabled = enabled
	c.cfg.Interval = interval
	c.cfg.Channel = channel
	c.status.Enabled = enabled
	c.status.Channel = channel
	c.status.IntervalSeconds = int64(interval.Seconds())
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Start runs the initial check and periodic checks until ctx is cancelled.
func (c *Checker) Start(ctx context.Context) {
	go func() {
		for {
			cfg := c.snapshotConfig()
			if cfg.Enabled {
				_, _ = c.CheckNow(ctx)
			}
			interval := cfg.Interval
			if interval <= 0 {
				interval = 24 * time.Hour
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-c.wake:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
}

func (c *Checker) snapshotConfig() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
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
	cfg := c.snapshotConfig()
	if !cfg.Enabled {
		return c.Status(), nil
	}

	checkedAt := time.Now().UTC().Format(time.RFC3339)
	next := Status{
		Enabled:         true,
		Repo:            cfg.Repo,
		Channel:         cfg.Channel,
		CurrentVersion:  cfg.CurrentVersion,
		CheckedAt:       checkedAt,
		IntervalSeconds: int64(cfg.Interval.Seconds()),
	}

	release, err := c.fetchLatest(ctx, cfg)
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
	next.UpdateAvailable = IsNewer(next.LatestVersion, cfg.CurrentVersion)

	c.mu.Lock()
	c.status = next
	notifier := c.notifier
	c.mu.Unlock()
	if next.UpdateAvailable && notifier != nil {
		notifier(next)
	}
	return next, nil
}

func (c *Checker) fetchLatest(ctx context.Context, cfg Config) (releasePayload, error) {
	if cfg.Channel == "beta" {
		releases, err := c.fetchReleaseList(ctx, cfg)
		if err != nil {
			return releasePayload{}, err
		}
		for _, release := range releases {
			if !release.Draft && strings.TrimSpace(release.TagName) != "" {
				return release, nil
			}
		}
		return releasePayload{}, errors.New("no publishable release found")
	}

	url := fmt.Sprintf("%s/repos/%s/releases/latest", cfg.APIBaseURL, cfg.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return releasePayload{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ai-routing-server/"+cfg.CurrentVersion)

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

func (c *Checker) fetchReleaseList(ctx context.Context, cfg Config) ([]releasePayload, error) {
	url := fmt.Sprintf("%s/repos/%s/releases?per_page=20", cfg.APIBaseURL, cfg.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ai-routing-server/"+cfg.CurrentVersion)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("update check request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			return nil, fmt.Errorf("github releases API returned %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("github releases API returned %d", resp.StatusCode)
	}
	var releases []releasePayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode github releases: %w", err)
	}
	return releases, nil
}

// CompareVersions compares two semantic versions, returning -1, 0, or 1.
// The bool is false when either version cannot be parsed as semver.
func CompareVersions(a, b string) (int, bool) {
	av, ok := parseSemver(a)
	if !ok {
		return 0, false
	}
	bv, ok := parseSemver(b)
	if !ok {
		return 0, false
	}
	return compareSemver(av, bv), true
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
	}
	return comparePrerelease(a.pre, b.pre)
}

// comparePrerelease implements SemVer 2.0.0 section 11 pre-release precedence.
func comparePrerelease(a, b string) int {
	ai := strings.Split(a, ".")
	bi := strings.Split(b, ".")
	n := len(ai)
	if len(bi) < n {
		n = len(bi)
	}
	for i := 0; i < n; i++ {
		x, y := ai[i], bi[i]
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		xNum := xerr == nil && isAllDigits(x)
		yNum := yerr == nil && isAllDigits(y)
		switch {
		case xNum && yNum:
			if xn > yn {
				return 1
			}
			if xn < yn {
				return -1
			}
		case xNum && !yNum:
			return -1
		case !xNum && yNum:
			return 1
		default:
			if x > y {
				return 1
			}
			if x < y {
				return -1
			}
		}
	}
	switch {
	case len(ai) > len(bi):
		return 1
	case len(ai) < len(bi):
		return -1
	default:
		return 0
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
