package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestLifecycleDrain(t *testing.T) {
	lc := NewLifecycle()
	entered := make(chan struct{})
	release := make(chan struct{})
	r := chi.NewRouter()
	r.Use(lc.Middleware)
	r.Get("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
		done <- rec
	}()
	<-entered

	lc.EnterDrain()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "maintenance") {
		t.Fatalf("expected 503 maintenance, got %d %s", rec.Code, rec.Body.String())
	}

	waitDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		waitDone <- lc.Wait(ctx)
	}()
	select {
	case err := <-waitDone:
		t.Fatalf("Wait returned before in-flight request finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	rec = <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("in-flight request failed: %d", rec.Code)
	}
	if err := <-waitDone; err != nil {
		t.Fatalf("Wait after release: %v", err)
	}
}

func TestReadyzReportsDraining(t *testing.T) {
	lc := NewLifecycle()
	r := chi.NewRouter()
	mountProbeRoutes(r, RouterDeps{Lifecycle: lc})
	lc.EnterDrain()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"draining"`) {
		t.Fatalf("unexpected readyz draining response: %d %s", rec.Code, rec.Body.String())
	}
}
