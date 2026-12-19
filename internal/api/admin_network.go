package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// AdminNetworkManager dynamically starts, rebinds, or stops a dedicated Admin HTTP listener
// when the administrator enables web-managed port separation (admin_network_mode = "separate_port").
type AdminNetworkManager struct {
	mu                sync.RWMutex
	deps              RouterDeps
	readHeaderTimeout time.Duration
	staticSeparate    bool // true when ADMIN_LISTEN_ADDR env var already runs a static separate listener
	srv               *http.Server
	activeAddr        string
	activeConfigAddr  string
}

func NewAdminNetworkManager(deps RouterDeps, readHeaderTimeout time.Duration, staticSeparate bool) *AdminNetworkManager {
	if readHeaderTimeout <= 0 {
		readHeaderTimeout = 10 * time.Second
	}
	return &AdminNetworkManager{
		deps:              deps,
		readHeaderTimeout: readHeaderTimeout,
		staticSeparate:    staticSeparate,
	}
}

func (m *AdminNetworkManager) IsSeparateActive() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.staticSeparate || (m.srv != nil && m.activeAddr != "")
}

func (m *AdminNetworkManager) ActiveSeparateAddr() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeAddr
}

// Apply transitions the dynamic separate admin listener cleanly. If binding a new port fails,
// the previous state remains untouched so the administrator cannot be locked out.
// Previous listeners are shut down asynchronously so a settings request served by the
// old admin listener can return without waiting for Shutdown timeout.
func (m *AdminNetworkManager) Apply(ctx context.Context, mode, addr string) error {
	if m == nil || m.staticSeparate {
		return nil
	}
	mode = strings.TrimSpace(mode)
	addr = strings.TrimSpace(addr)

	m.mu.Lock()
	defer m.mu.Unlock()

	if mode != domain.AdminNetworkSeparatePort {
		old := m.srv
		m.srv = nil
		m.activeAddr = ""
		m.activeConfigAddr = ""
		if old != nil {
			shutdownAdminServerAsync(old)
		}
		return nil
	}

	if addr == "" {
		return fmt.Errorf("%w: admin_separate_addr is required when admin_network_mode is separate_port", domain.ErrValidation)
	}
	// Compare configured addresses (not net.Listener's normalized bind address) so
	// re-saving ":9090" or "localhost:9090" reuses the running listener.
	if m.srv != nil && m.activeConfigAddr == addr {
		return nil
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("%w: cannot bind separate admin port %q: %v", domain.ErrValidation, addr, err)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           BuildAdminRouter(m.deps),
		ReadHeaderTimeout: m.readHeaderTimeout,
	}
	old := m.srv
	m.srv = srv
	m.activeAddr = ln.Addr().String()
	m.activeConfigAddr = addr

	go func() {
		log.Printf("AI-Routing-server dynamic Admin listener active on %s", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("dynamic Admin listener error on %s: %v", ln.Addr().String(), err)
		}
	}()
	if old != nil {
		shutdownAdminServerAsync(old)
	}
	return nil
}

func shutdownAdminServerAsync(srv *http.Server) {
	if srv == nil {
		return
	}
	go func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
}

func (m *AdminNetworkManager) Shutdown(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	old := m.srv
	m.srv = nil
	m.activeAddr = ""
	m.activeConfigAddr = ""
	m.mu.Unlock()
	if old != nil {
		_ = old.Shutdown(ctx)
	}
}

// ValidateCIDRList verifies that all CIDR/IP entries parse cleanly.
func ValidateCIDRList(cidrs []string) ([]string, error) {
	cleaned := make([]string, 0, len(cidrs))
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			ip := net.ParseIP(s)
			if ip == nil {
				return nil, fmt.Errorf("%w: invalid IP/CIDR %q", domain.ErrValidation, s)
			}
			if ip.To4() != nil {
				s += "/32"
			} else {
				s += "/128"
			}
		} else {
			if _, _, err := net.ParseCIDR(s); err != nil {
				return nil, fmt.Errorf("%w: invalid CIDR %q", domain.ErrValidation, s)
			}
		}
		cleaned = append(cleaned, s)
	}
	return cleaned, nil
}

// ExtractClientIP resolves the caller's IP address from RemoteAddr.
func ExtractClientIP(r *http.Request) net.IP {
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return net.ParseIP(host)
}

func ipMatchesCIDRs(ip net.IP, cidrs []string) bool {
	if ip == nil {
		return false
	}
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			if parsed := net.ParseIP(s); parsed != nil && parsed.Equal(ip) {
				return true
			}
			continue
		}
		if _, network, err := net.ParseCIDR(s); err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
