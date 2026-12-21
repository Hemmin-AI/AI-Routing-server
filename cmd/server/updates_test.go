package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
)

func TestPostUpdateWebhook(t *testing.T) {
	t.Setenv("UPDATE_WEBHOOK_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	st := updatecheck.Status{
		CurrentVersion: "v0.3.0",
		LatestVersion:  "v0.4.0",
		ReleaseURL:     "https://example.test/releases/v0.4.0",
		PublishedAt:    "2026-12-20T00:00:00Z",
		ReleaseNotes:   "notes",
	}
	if err := postUpdateWebhook(context.Background(), srv.URL, st); err != nil {
		t.Fatalf("postUpdateWebhook: %v", err)
	}
	if got["version"] != "v0.4.0" || got["current_version"] != "v0.3.0" {
		t.Fatalf("unexpected webhook payload: %+v", got)
	}
	if err := postUpdateWebhook(context.Background(), "ftp://example.test", st); err == nil {
		t.Fatal("expected invalid scheme rejection")
	}
}
