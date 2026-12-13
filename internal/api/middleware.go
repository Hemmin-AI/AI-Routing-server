package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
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
	authSvc       *auth.Service
	secureCookies bool
}

func NewMiddleware(authSvc *auth.Service, secureCookies bool) *Middleware {
	return &Middleware{authSvc: authSvc, secureCookies: secureCookies}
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
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", err.Error())
	case errors.Is(err, domain.ErrForbidden), errors.Is(err, domain.ErrPrivilegeEscalation):
		writeJSONError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, domain.ErrSignupDisabled):
		writeJSONError(w, http.StatusForbidden, "signup_disabled", err.Error())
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
