package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
)

func TestTrustedRealIPIgnoresUntrustedForwardedHeaders(t *testing.T) {
	mw := api.NewMiddleware(nil, false) // no trusted proxies
	var got string
	h := mw.TrustedRealIP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = api.ExtractClientIP(r).String()
	}))
	req := httptest.NewRequest("POST", "/api/auth/login", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	req.Header.Set("X-Forwarded-For", "10.0.0.5")
	req.Header.Set("X-Real-IP", "10.0.0.6")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "203.0.113.10" {
		t.Fatalf("untrusted forwarded header changed client IP: got %q", got)
	}
}

func TestTrustedRealIPUsesForwardedIPFromTrustedProxy(t *testing.T) {
	mw := api.NewMiddleware(nil, false).WithTrustedProxies([]string{"10.0.0.0/8"})
	var got string
	h := mw.TrustedRealIP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = api.ExtractClientIP(r).String()
	}))
	req := httptest.NewRequest("POST", "/api/auth/login", nil)
	req.RemoteAddr = "10.0.0.2:443"
	req.Header.Set("X-Forwarded-For", "198.51.100.77, 10.0.0.3")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "198.51.100.77" {
		t.Fatalf("trusted proxy client IP wrong: got %q", got)
	}

	// A direct client cannot spoof even if it supplies XFF.
	req2 := httptest.NewRequest("POST", "/api/auth/login", nil)
	req2.RemoteAddr = "198.51.100.99:5555"
	req2.Header.Set("X-Forwarded-For", "10.0.0.1")
	h.ServeHTTP(httptest.NewRecorder(), req2)
	if got != "198.51.100.99" {
		t.Fatalf("direct client spoofing not ignored: got %q", got)
	}
}
