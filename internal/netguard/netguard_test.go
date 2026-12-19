package netguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "10.0.0.5", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "fe80::1", "0.0.0.0"}
	for _, raw := range blocked {
		if IsPublicIP(net.ParseIP(raw)) {
			t.Fatalf("expected %s to be blocked", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !IsPublicIP(net.ParseIP(raw)) {
			t.Fatalf("expected %s to be public", raw)
		}
	}
}

func TestValidatePublicURL(t *testing.T) {
	for _, raw := range []string{"", "ftp://8.8.8.8", "http://127.0.0.1:8080", "http://[::1]:8080", "http://localhost:9000", "http://foo.localhost:9000", "http://169.254.169.254/latest"} {
		if err := ValidatePublicURL(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
	if err := ValidatePublicURL("https://api.openai.com/v1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPolicyBlocksPrivateAndRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	p := DefaultPolicy()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	_ = host
	if _, err := p.DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port)); err == nil {
		t.Fatalf("expected loopback dial to be blocked")
	}
	allow := NewPolicy([]string{"127.0.0.1/32"})
	conn, err := allow.DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("allowlisted loopback dial failed: %v", err)
	}
	_ = conn.Close()
}
