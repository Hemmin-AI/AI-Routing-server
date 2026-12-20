package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
)

// Lifecycle coordinates graceful draining of long-running gateway requests.
type Lifecycle struct {
	mu       sync.Mutex
	draining bool
	inflight sync.WaitGroup
}

// NewLifecycle creates a lifecycle tracker for main server requests.
func NewLifecycle() *Lifecycle {
	return &Lifecycle{}
}

// EnterDrain switches the server into draining mode. New gateway requests are
// rejected with 503 while already accepted requests are allowed to finish.
func (l *Lifecycle) EnterDrain() {
	l.mu.Lock()
	l.draining = true
	l.mu.Unlock()
}

// Draining reports whether the server is currently draining.
func (l *Lifecycle) Draining() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.draining
}

// Wait blocks until all tracked in-flight requests finish or ctx expires.
func (l *Lifecycle) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		l.inflight.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func isDrainablePath(path string) bool {
	return path == "/v1" || strings.HasPrefix(path, "/v1/") ||
		path == "/v1beta" || strings.HasPrefix(path, "/v1beta/") ||
		path == "/me/playground/chat"
}

// Middleware rejects new generation requests during drain and tracks active ones.
func (l *Lifecycle) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isDrainablePath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		l.mu.Lock()
		if l.draining {
			l.mu.Unlock()
			w.Header().Set("Retry-After", "5")
			writeJSONError(w, http.StatusServiceUnavailable, "maintenance", "Server is draining for maintenance; retry shortly")
			return
		}
		l.inflight.Add(1)
		l.mu.Unlock()
		defer l.inflight.Done()
		next.ServeHTTP(w, r)
	})
}
