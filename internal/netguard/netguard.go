// Package netguard provides SSRF protections for user-supplied provider URLs.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"::/128",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
	"2001:db8::/32",
	// IPv6 prefixes that embed an IPv4 address.
	"64:ff9b::/96",   // NAT64 well-known prefix
	"64:ff9b:1::/48", // NAT64 local-use prefix
	"2002::/16",      // 6to4
	"2001::/32",      // Teredo
	"::/96",          // IPv4-compatible (deprecated)
	"100::/64",       // discard-only
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// Policy controls which IP addresses a user-supplied provider may connect to.
// Empty AllowPrivate means only globally routable addresses are permitted.
type Policy struct {
	AllowCIDRs []netip.Prefix
}

// NewPolicy builds a policy with optional extra CIDRs permitted for
// user-supplied providers (primarily for tests).
func NewPolicy(allowCIDRs []string) *Policy {
	p := &Policy{}
	for _, raw := range allowCIDRs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, err := netip.ParsePrefix(s); err == nil {
			p.AllowCIDRs = append(p.AllowCIDRs, netip.MustParsePrefix(s))
			continue
		}
		if ip, err := netip.ParseAddr(s); err == nil {
			p.AllowCIDRs = append(p.AllowCIDRs, netip.PrefixFrom(ip, ip.BitLen()))
		}
	}
	return p
}

// IsPublicIP reports whether ip is a globally routable unicast address that is
// safe for user-supplied provider connections.
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return addr.IsGlobalUnicast()
}

// IPAllowed reports whether ip is permitted by this policy.
func (p *Policy) IPAllowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if p != nil {
		for _, cidr := range p.AllowCIDRs {
			if cidr.Contains(addr) {
				return true
			}
		}
	}
	return IsPublicIP(ip)
}

// ValidatePublicURL statically validates a user-supplied provider base URL.
// Hostnames are resolved and enforced at dial time by Policy.DialContext.
func ValidatePublicURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("base_url must be a valid http/https URL")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return errors.New("base_url must include a host")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("base_url must not point to a private or loopback address")
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if !IsPublicIP(ip) {
			return errors.New("base_url must not point to a private or loopback address")
		}
		return nil
	}
	if numericHost(host) {
		return errors.New("base_url must not use a non-canonical numeric address")
	}
	return nil
}

// ValidateURL statically validates an http(s) URL against the policy's
// allowlist. Hostnames are resolved and enforced at dial time by DialContext.
func (p *Policy) ValidateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be a valid http/https URL")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return errors.New("url must include a host")
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if p == nil {
			p = DefaultPolicy()
		}
		if !p.IPAllowed(ip) {
			return errors.New("url must not point to a private or loopback address")
		}
		return nil
	}
	if numericHost(host) {
		return errors.New("url must not use a non-canonical numeric address")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if p == nil || !p.allowsLoopback() {
			return errors.New("url must not point to a private or loopback address")
		}
		return nil
	}
	return nil
}

func (p *Policy) allowsLoopback() bool {
	if p == nil {
		return false
	}
	for _, cidr := range p.AllowCIDRs {
		if cidr.Contains(netip.MustParseAddr("127.0.0.1")) || cidr.Contains(netip.MustParseAddr("::1")) {
			return true
		}
	}
	return false
}

func numericHost(host string) bool {
	if host == "" {
		return false
	}
	hasDigit := false
	for _, r := range host {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case r == '.' || r == 'x' || r == 'X':
		default:
			return false
		}
	}
	return hasDigit
}

// DefaultPolicy returns a policy that only allows public IP addresses.
func DefaultPolicy() *Policy { return &Policy{} }

// DialContext resolves addr and dials only an allowed IP, preventing DNS-based
// SSRF and DNS rebinding. Redirects reuse the same dialer via the request context.
func (p *Policy) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	host = strings.Trim(host, "[]")
	var ips []net.IP
	if literal := net.ParseIP(host); literal != nil {
		ips = []net.IP{literal}
	} else if numericHost(host) {
		return nil, fmt.Errorf("connection to %q is blocked: non-canonical numeric address", host)
	} else {
		resolved, lerr := net.DefaultResolver.LookupIPAddr(ctx, host)
		if lerr != nil {
			return nil, fmt.Errorf("resolve %s: %w", host, lerr)
		}
		for _, r := range resolved {
			ips = append(ips, r.IP)
		}
	}
	allowed := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		if p.IPAllowed(ip) {
			allowed = append(allowed, ip)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("connection to %q is blocked: resolved address is not publicly routable", host)
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	var lastErr error
	for _, ip := range allowed {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	if lastErr == nil {
		lastErr = errors.New("no reachable allowed address")
	}
	return nil, lastErr
}
