package updatecheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.2.0", "v0.1.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.1", "v0.1.0", true},
		{"v0.1.0", "v0.2.0", false},
		{"v1.0.0", "v0.9.9", true},
		{"v0.2.0", "dev", false},
		{"v0.2.0-rc.1", "v0.1.0", true},
		{"v0.2.0", "v0.2.0-rc.1", true},
		{"not-a-version", "v0.1.0", false},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestCheckerCheckNow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/demo/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.2.0",
			"name":         "v0.2.0",
			"body":         "release notes",
			"html_url":     "https://example.test/releases/v0.2.0",
			"published_at": "2026-12-20T00:00:00Z",
		})
	}))
	defer srv.Close()

	c := New(Config{
		Enabled:        true,
		Repo:           "acme/demo",
		Interval:       time.Hour,
		APIBaseURL:     srv.URL,
		CurrentVersion: "v0.1.0",
	})
	status, err := c.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("CheckNow error: %v", err)
	}
	if !status.UpdateAvailable || status.LatestVersion != "v0.2.0" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.ReleaseNotes != "release notes" || status.ReleaseURL == "" || status.CheckedAt == "" {
		t.Fatalf("missing release metadata: %+v", status)
	}
	if got := c.Status(); got.LatestVersion != "v0.2.0" {
		t.Fatalf("cached status mismatch: %+v", got)
	}
}

func TestCheckerDisabled(t *testing.T) {
	c := New(Config{Enabled: false, CurrentVersion: "v0.1.0"})
	status, err := c.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status.Enabled || status.UpdateAvailable {
		t.Fatalf("expected disabled status, got %+v", status)
	}
}

func TestCheckerBetaChannelAndConfigure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/demo/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "v0.3.0-rc.1", "name": "RC", "prerelease": true, "html_url": "https://example.test/rc"},
				{"tag_name": "v0.2.0", "name": "Stable", "prerelease": false, "html_url": "https://example.test/stable"},
			})
		case "/repos/acme/demo/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"name":     "Stable",
				"html_url": "https://example.test/stable",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{Enabled: true, Repo: "acme/demo", Interval: time.Hour, Channel: "stable", APIBaseURL: srv.URL, CurrentVersion: "v0.1.0"})
	st, err := c.CheckNow(context.Background())
	if err != nil || st.LatestVersion != "v0.2.0" || st.Channel != "stable" {
		t.Fatalf("stable check unexpected: %+v err=%v", st, err)
	}
	c.Configure(true, 2*time.Hour, "beta")
	st, err = c.CheckNow(context.Background())
	if err != nil || st.LatestVersion != "v0.3.0-rc.1" || st.Channel != "beta" || st.IntervalSeconds != 7200 {
		t.Fatalf("beta check unexpected: %+v err=%v", st, err)
	}
	c.Configure(false, time.Hour, "stable")
	st, err = c.CheckNow(context.Background())
	if err != nil || st.Enabled {
		t.Fatalf("disabled check unexpected: %+v err=%v", st, err)
	}
}
