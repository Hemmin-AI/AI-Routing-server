package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

const (
	SessionCookieName = "air_session"
	CSRFHeaderName    = "X-CSRF-Token"
)

type ctxKey int

const (
	ctxKeyUser ctxKey = iota
	ctxKeySession
)

func UserFromContext(ctx context.Context) (domain.User, bool) {
	u, ok := ctx.Value(ctxKeyUser).(domain.User)
	return u, ok
}

func SessionFromContext(ctx context.Context) (domain.Session, bool) {
	s, ok := ctx.Value(ctxKeySession).(domain.Session)
	return s, ok
}

type Middleware struct {
	authSvc        *auth.Service
	secureCookies  bool
	settings       *repository.SettingsRepo
	rateLimiter    storage.RateLimiter
	adminNetMgr    *AdminNetworkManager
	trustedProxies []*net.IPNet
}

func NewMiddleware(authSvc *auth.Service, secureCookies bool) *Middleware {
	m := &Middleware{authSvc: authSvc, secureCookies: secureCookies}
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")); raw != "" {
		m.WithTrustedProxies(strings.Split(raw, ","))
	}
	return m
}

// WithTrustedProxies configures the reverse proxy IPs/CIDRs whose
// X-Forwarded-For / X-Real-IP headers are trusted for client IP resolution.
func (m *Middleware) WithTrustedProxies(entries []string) *Middleware {
	m.trustedProxies = nil
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			ip := net.ParseIP(s)
			if ip == nil {
				continue
			}
			if ip.To4() != nil {
				s += "/32"
			} else {
				s += "/128"
			}
		}
		if _, ipnet, err := net.ParseCIDR(s); err == nil {
			m.trustedProxies = append(m.trustedProxies, ipnet)
		}
	}
	return m
}

func (m *Middleware) isTrustedProxy(ip net.IP) bool {
	if ip == nil || len(m.trustedProxies) == 0 {
		return false
	}
	for _, n := range m.trustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func parseRemoteIP(remoteAddr string) net.IP {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return net.ParseIP(host)
}

// TrustedRealIP replaces RemoteAddr with the forwarded client IP only when the
// direct connection originates from a configured trusted proxy. Untrusted
// clients cannot spoof their address via headers.
func (m *Middleware) TrustedRealIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote := parseRemoteIP(r.RemoteAddr)
		if !m.isTrustedProxy(remote) {
			next.ServeHTTP(w, r)
			return
		}
		var chain []string
		for _, hdr := range r.Header.Values("X-Forwarded-For") {
			chain = append(chain, strings.Split(hdr, ",")...)
		}
		client := net.IP(nil)
		for i := len(chain) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.Trim(strings.TrimSpace(chain[i]), "[]"))
			if ip == nil {
				continue
			}
			if m.isTrustedProxy(ip) {
				continue
			}
			client = ip
			break
		}
		if client == nil {
			if raw := strings.TrimSpace(r.Header.Get("X-Real-IP")); raw != "" {
				if ip := net.ParseIP(strings.Trim(raw, "[]")); ip != nil && !m.isTrustedProxy(ip) {
					client = ip
				}
			}
		}
		if client != nil {
			r.RemoteAddr = client.String()
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Middleware) WithPhase3(settings *repository.SettingsRepo, rateLimiter storage.RateLimiter, adminNetMgr *AdminNetworkManager) *Middleware {
	m.settings = settings
	m.rateLimiter = rateLimiter
	m.adminNetMgr = adminNetMgr
	return m
}

// RequireSession validates the browser session cookie (never API keys)
// and reloads the user + policy group on every request so permission/quota changes apply immediately.
func (m *Middleware) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || cookie.Value == "" {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Login session required")
			return
		}
		user, sess, err := m.authSvc.AuthenticateSession(r.Context(), cookie.Value)
		if err != nil {
			if errors.Is(err, domain.ErrForbidden) {
				writeJSONError(w, http.StatusForbidden, "account_disabled", "Account is disabled")
				return
			}
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired session")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser, user)
		ctx = context.WithValue(ctx, ctxKeySession, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireCSRF validates X-CSRF-Token on state-changing requests.
func (m *Middleware) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		sess, ok := SessionFromContext(r.Context())
		if !ok {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Session required")
			return
		}
		provided := r.Header.Get(CSRFHeaderName)
		if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(sess.CSRFToken)) != 1 {
			writeJSONError(w, http.StatusForbidden, "csrf_invalid", "Invalid or missing CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireTOTPCompliance blocks protected web API routes when the administrator requires 2FA
// for the user's role and the user has not yet enrolled TOTP, while allowing /me/profile and /me/2fa/*.
func (m *Middleware) RequireTOTPCompliance(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.settings == nil || m.authSvc == nil {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if p == "/me/profile" || strings.HasPrefix(p, "/me/2fa/") || p == "/me/legal/consent" {
			next.ServeHTTP(w, r)
			return
		}
		user, ok := UserFromContext(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		cfg, err := m.settings.GetTyped(r.Context())
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		st := m.authSvc.ComputeTOTPStatus(cfg, user)
		if st.EnrollmentRequired {
			writeJSONError(w, http.StatusForbidden, "totp_enrollment_required", "Two-factor authentication enrollment is required before continuing")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// EnforceAdminNetwork applies web-managed admin port separation and allowed CIDR filtering.
func (m *Middleware) EnforceAdminNetwork(isMainListener bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if m.settings == nil {
				next.ServeHTTP(w, r)
				return
			}
			cfg, err := m.settings.GetTyped(r.Context())
			if err != nil {
				writeJSONError(w, http.StatusServiceUnavailable, "settings_unavailable", "Admin network policy could not be verified")
				return
			}
			if isMainListener && cfg.AdminNetworkMode == domain.AdminNetworkSeparatePort {
				// Fail closed: if the dedicated listener is configured, never
				// serve admin routes on the main listener, even if binding the
				// separate listener failed.
				writeJSONError(w, http.StatusNotFound, "not_found", "Admin endpoints are served on the dedicated admin listener")
				return
			}
			if cfg.AdminNetworkMode == domain.AdminNetworkInternalOnly {
				clientIP := ExtractClientIP(r)
				if !ipMatchesCIDRs(clientIP, cfg.AdminAllowedCIDRs) {
					writeJSONError(w, http.StatusForbidden, "admin_network_restricted", "Admin access is restricted to allowed internal networks")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RateLimitByIP throttles sensitive auth/query endpoints per remote IP address.
func (m *Middleware) RateLimitByIP(bucket string, limit int, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if m.rateLimiter == nil || limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			ipKey := rateLimitIPKey(ExtractClientIP(r))
			allowed, err := m.rateLimiter.Allow(r.Context(), fmt.Sprintf("rl:%s:%s", bucket, ipKey), limit, window)
			if err == nil && !allowed {
				writeJSONError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many requests; please wait and try again")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func rateLimitIPKey(ip net.IP) string {
	if ip == nil {
		return "unknown"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	// Aggregate IPv6 clients to their /64 prefix so address rotation within a
	// single allocation cannot bypass rate limits.
	if v16 := ip.To16(); v16 != nil {
		return v16.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

// LimitBody caps the request body size for the wrapped routes.
func (m *Middleware) LimitBody(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && maxBytes > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireJSONAndSameOrigin blocks cross-site form submissions (login CSRF)
// on unauthenticated state-changing JSON endpoints.
func (m *Middleware) RequireJSONAndSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" || r.Header.Get("Transfer-Encoding") != "" {
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if !strings.HasPrefix(ct, "application/json") {
				writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
				return
			}
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
				writeJSONError(w, http.StatusForbidden, "origin_invalid", "Cross-origin request rejected")
				return
			}
		} else if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
			u, err := url.Parse(ref)
			if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
				writeJSONError(w, http.StatusForbidden, "origin_invalid", "Cross-origin request rejected")
				return
			}
		}
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
			writeJSONError(w, http.StatusForbidden, "origin_invalid", "Cross-site request rejected")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Middleware) RequirePermission(perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := UserFromContext(r.Context())
			if !ok || user.PolicyGroup == nil {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Session required")
				return
			}
			if !domain.HasPermission(user.PolicyGroup.Permissions, perm) {
				writeJSONError(w, http.StatusForbidden, "forbidden", "Missing required permission: "+perm)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (m *Middleware) RequireAnyPermission(perms ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := UserFromContext(r.Context())
			if !ok || user.PolicyGroup == nil {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Session required")
				return
			}
			for _, perm := range perms {
				if domain.HasPermission(user.PolicyGroup.Permissions, perm) {
					next.ServeHTTP(w, r)
					return
				}
			}
			writeJSONError(w, http.StatusForbidden, "forbidden", "Missing required permission")
			return
		})
	}
}

func (m *Middleware) RequireAnyAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok || user.PolicyGroup == nil {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Session required")
			return
		}
		if !domain.HasAnyAdminPermission(user.PolicyGroup.Permissions) {
			writeJSONError(w, http.StatusForbidden, "forbidden", "Admin permission required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func mapDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
	case errors.Is(err, domain.ErrTOTPRequired):
		writeJSONError(w, http.StatusUnauthorized, "totp_required", err.Error())
	case errors.Is(err, domain.ErrTOTPEnrollmentRequired):
		writeJSONError(w, http.StatusForbidden, "totp_enrollment_required", err.Error())
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", err.Error())
	case errors.Is(err, domain.ErrDomainNotAllowed):
		writeJSONError(w, http.StatusForbidden, "domain_not_allowed", err.Error())
	case errors.Is(err, domain.ErrBYOKDisabled):
		writeJSONError(w, http.StatusForbidden, "byok_disabled", err.Error())
	case errors.Is(err, domain.ErrForbidden), errors.Is(err, domain.ErrPrivilegeEscalation):
		writeJSONError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, domain.ErrSignupDisabled):
		writeJSONError(w, http.StatusForbidden, "signup_disabled", err.Error())
	case errors.Is(err, domain.ErrInviteInvalid):
		writeJSONError(w, http.StatusBadRequest, "invite_invalid", err.Error())
	case errors.Is(err, domain.ErrEmailVerificationRequired):
		writeJSONError(w, http.StatusBadRequest, "email_verification_required", err.Error())
	case errors.Is(err, domain.ErrConsentOutdated):
		writeJSONError(w, http.StatusConflict, "consent_outdated", err.Error())
	case errors.Is(err, domain.ErrTooManyAttempts):
		writeJSONError(w, http.StatusTooManyRequests, "too_many_attempts", err.Error())
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrLastAdminProtected), errors.Is(err, domain.ErrSystemGroupProtected):
		writeJSONError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, domain.ErrValidation):
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func parseUUID(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	return id, err == nil
}
