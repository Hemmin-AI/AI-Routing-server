package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type RouterDeps struct {
	MW        *Middleware
	Auth      *AuthHandlers
	Me        *MeHandlers
	Admin     *AdminHandlers
	Gateway   *gateway.Handler
	WebUI     http.Handler
	Ready     func(context.Context) error
	Lifecycle *Lifecycle
}

func mountProbeRoutes(r chi.Router, d RouterDeps) {
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if d.Lifecycle != nil && d.Lifecycle.Draining() {
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status":  "draining",
				"version": version.Version,
			})
			return
		}
		if d.Ready != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := d.Ready(ctx); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"status":  "not_ready",
					"error":   err.Error(),
					"version": version.Version,
				})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ready",
			"version": version.Version,
			"commit":  version.Commit,
		})
	})
	r.Get("/api/version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, version.Current())
	})
}

// BuildMainRouter builds the primary HTTP server router.
// When mountAdmin is false (because ADMIN_LISTEN_ADDR runs on a separate internal port),
// /admin/* routes are not exposed on the main listener.
func BuildMainRouter(d RouterDeps, mountAdmin bool) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	if d.MW != nil {
		r.Use(d.MW.TrustedRealIP)
	}
	if d.Lifecycle != nil {
		r.Use(d.Lifecycle.Middleware)
	}
	r.Use(spaNavigationMiddleware(d.WebUI, mountAdmin, d.MW))

	mountProbeRoutes(r, d)

	// 1. Model Invocation Gateway (/v1/*, /v1beta/*) — API key auth ONLY.
	if d.Gateway != nil {
		d.Gateway.RegisterRoutes(r)
	}

	// 2. Public Authentication, Invites, SSO/SAML & Legal endpoints
	mountAuthRoutes(r, d)
	r.Get("/api/legal/active", d.Auth.ActiveLegal)

	// 3. User Self-Service Portal (/me/*) — Session + CSRF + 2FA Compliance.
	r.Route("/me", func(mr chi.Router) {
		mr.Use(d.MW.RequireSession)
		mr.Use(d.MW.RequireCSRF)
		mr.Use(d.MW.RequireTOTPCompliance)
		mr.Use(d.MW.LimitBody(1 << 20))

		mr.Get("/profile", d.Me.Profile)
		mr.Put("/preferences", d.Me.UpdatePreferences)
		mr.With(d.MW.RateLimitByIP("me_password", 10, time.Minute)).Post("/password", d.Me.ChangePassword)
		mr.Post("/legal/consent", d.Me.SubmitLegalConsent)

		mr.With(d.MW.RateLimitByIP("me_2fa_setup", 20, time.Minute)).Post("/2fa/setup", d.Me.SetupTOTP)
		mr.With(d.MW.RateLimitByIP("me_2fa_verify", 20, time.Minute)).Post("/2fa/verify", d.Me.VerifyTOTP)
		mr.With(d.MW.RateLimitByIP("me_2fa_disable", 10, time.Minute)).Post("/2fa/disable", d.Me.DisableTOTP)

		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Get("/keys", d.Me.ListKeys)
		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Post("/keys", d.Me.CreateKey)
		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Patch("/keys/{id}", d.Me.UpdateKey)
		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Delete("/keys/{id}", d.Me.RevokeKey)

		mr.With(d.MW.RequirePermission(domain.PermSelfBYOK)).Get("/byok", d.Me.ListBYOK)
		mr.With(d.MW.RequirePermission(domain.PermSelfBYOK)).Post("/byok", d.Me.CreateBYOK)
		mr.With(d.MW.RequirePermission(domain.PermSelfBYOK)).Put("/byok/{id}", d.Me.UpdateBYOK)
		mr.With(d.MW.RequirePermission(domain.PermSelfBYOK)).Delete("/byok/{id}", d.Me.DeleteBYOK)

		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/usage", d.Me.Usage)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/usage/stats", d.Me.UsageStats)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/logs", d.Me.Logs)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/logs/sessions", d.Me.LogSessions)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/logs/sessions/{sessionId}", d.Me.LogSessionDetail)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/logs/{id}/body", d.Me.LogBody)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Delete("/logs/{id}", d.Me.SoftDeleteLog)

		mr.With(d.MW.RequirePermission(domain.PermSelfPlayground)).Get("/playground/models", d.Me.PlaygroundModels)
		mr.With(d.MW.RequirePermission(domain.PermSelfPlayground)).Post("/playground/chat", d.Me.PlaygroundChat)
	})

	// 4. Admin Portal (/admin/*) — Session + CSRF + Network Policy + 2FA + Fine-grained Permissions.
	if mountAdmin {
		mountAdminRoutes(r, d, true)
	}

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if isAPIPrefix(req.URL.Path) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Endpoint not found")
			return
		}
		if d.WebUI != nil {
			d.WebUI.ServeHTTP(w, req)
			return
		}
		writeJSONError(w, http.StatusNotFound, "not_found", "Not found")
	})
	return r
}

// BuildAdminRouter builds a dedicated router when ADMIN_LISTEN_ADDR or dynamic separate admin port is configured.
func BuildAdminRouter(d RouterDeps) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	if d.MW != nil {
		r.Use(d.MW.TrustedRealIP)
	}
	if d.Lifecycle != nil {
		r.Use(d.Lifecycle.Middleware)
	}
	r.Use(spaNavigationMiddleware(d.WebUI, true, nil))

	mountProbeRoutes(r, d)
	mountAuthRoutes(r, d)
	r.Get("/api/legal/active", d.Auth.ActiveLegal)

	// Allow /me/profile, legal consent, preferences, and 2FA endpoints on the
	// dedicated admin port so admin UI bootstrap, onboarding, legal re-consent,
	// and 2FA enrollment work cleanly with the same auth policy as the main port.
	r.Route("/me", func(mr chi.Router) {
		mr.Use(d.MW.RequireSession)
		mr.Use(d.MW.RequireCSRF)
		mr.Use(d.MW.RequireTOTPCompliance)
		mr.Use(d.MW.LimitBody(1 << 20))
		mr.Get("/profile", d.Me.Profile)
		mr.Put("/preferences", d.Me.UpdatePreferences)
		mr.With(d.MW.RateLimitByIP("me_password", 10, time.Minute)).Post("/password", d.Me.ChangePassword)
		mr.Post("/legal/consent", d.Me.SubmitLegalConsent)
		mr.With(d.MW.RateLimitByIP("me_2fa_setup", 20, time.Minute)).Post("/2fa/setup", d.Me.SetupTOTP)
		mr.With(d.MW.RateLimitByIP("me_2fa_verify", 20, time.Minute)).Post("/2fa/verify", d.Me.VerifyTOTP)
		mr.With(d.MW.RateLimitByIP("me_2fa_disable", 10, time.Minute)).Post("/2fa/disable", d.Me.DisableTOTP)
	})

	mountAdminRoutes(r, d, false)
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if isAPIPrefix(req.URL.Path) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Endpoint not found")
			return
		}
		if d.WebUI != nil {
			d.WebUI.ServeHTTP(w, req)
			return
		}
		writeJSONError(w, http.StatusNotFound, "not_found", "Not found")
	})
	return r
}

func mountAuthRoutes(r chi.Router, d RouterDeps) {
	r.Route("/api/auth", func(ar chi.Router) {
		ar.Use(d.MW.LimitBody(64 << 10))
		ar.Get("/status", d.Auth.Status)
		ar.With(d.MW.RateLimitByIP("auth_invite", 60, time.Minute)).Get("/invite/{code}", d.Auth.ValidateInvite)
		ar.With(d.MW.RequireJSONAndSameOrigin, d.MW.RateLimitByIP("auth_verify_code", 15, time.Minute)).Post("/send-verification-code", d.Auth.SendVerificationCode)
		ar.With(d.MW.RequireJSONAndSameOrigin, d.MW.RateLimitByIP("auth_signup", 30, time.Minute)).Post("/signup", d.Auth.Signup)
		ar.With(d.MW.RequireJSONAndSameOrigin, d.MW.RateLimitByIP("auth_login", 30, time.Minute)).Post("/login", d.Auth.Login)
		ar.With(d.MW.RequireJSONAndSameOrigin, d.MW.RateLimitByIP("auth_2fa", 30, time.Minute)).Post("/login/2fa", d.Auth.VerifyLogin2FA)
		ar.With(d.MW.RequireJSONAndSameOrigin).Post("/logout", d.Auth.Logout)

		ar.With(d.MW.RateLimitByIP("auth_sso", 60, time.Minute)).Get("/sso/oidc/start", d.Auth.OIDCStart)
		ar.With(d.MW.RateLimitByIP("auth_sso", 60, time.Minute)).Get("/sso/oidc/callback", d.Auth.OIDCCallback)
		ar.With(d.MW.RateLimitByIP("auth_sso", 60, time.Minute)).Get("/sso/saml/metadata", d.Auth.SAMLMetadata)
		ar.With(d.MW.RateLimitByIP("auth_sso", 60, time.Minute)).Get("/sso/saml/start", d.Auth.SAMLStart)
		ar.With(d.MW.RateLimitByIP("auth_sso", 60, time.Minute)).Post("/sso/saml/acs", d.Auth.SAMLACS)
	})
	if d.Admin != nil {
		r.With(d.MW.RateLimitByIP("codex_oauth_callback", 60, time.Minute)).Get(codex.CallbackPath, d.Admin.CodexOAuthCallback)
	}
}

func isBrowserHTMLNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	if !strings.Contains(accept, "text/html") {
		return false
	}
	if dest := strings.ToLower(r.Header.Get("Sec-Fetch-Dest")); dest != "" && dest != "document" {
		return false
	}
	return true
}

func spaNavigationMiddleware(webUI http.Handler, allowAdmin bool, mw *Middleware) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if webUI != nil && allowAdmin && isBrowserHTMLNavigation(r) {
				p := r.URL.Path
				if p == "/admin" || strings.HasPrefix(p, "/admin/") {
					if mw != nil && mw.adminNetMgr != nil && mw.adminNetMgr.IsSeparateActive() {
						next.ServeHTTP(w, r)
						return
					}
					webUI.ServeHTTP(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isAPIPrefix(p string) bool {
	return strings.HasPrefix(p, "/api/") ||
		strings.HasPrefix(p, "/me/") ||
		strings.HasPrefix(p, "/admin/") ||
		strings.HasPrefix(p, "/v1/") ||
		strings.HasPrefix(p, "/v1beta/") ||
		p == "/v1" || p == "/v1beta" || p == "/me" || p == "/admin"
}

func mountAdminRoutes(r chi.Router, d RouterDeps, isMainListener bool) {
	r.Route("/admin", func(ar chi.Router) {
		ar.Use(d.MW.EnforceAdminNetwork(isMainListener))
		ar.Use(d.MW.RequireSession)
		ar.Use(d.MW.RequireCSRF)
		ar.Use(d.MW.RequireTOTPCompliance)
		ar.Use(d.MW.RequireAnyAdmin)
		ar.Use(d.MW.LimitBody(1 << 20))

		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/settings", d.Admin.GetSettings)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Put("/settings", d.Admin.UpdateSettings)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/settings/refresh-rate", d.Admin.RefreshExchangeRate)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/system/update", d.Admin.GetSystemUpdate)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Put("/system/update/settings", d.Admin.UpdateSystemUpdateSettings)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/system/update/check", d.Admin.CheckSystemUpdate)
		ar.With(d.MW.RequirePermission(domain.PermAdminUpdate), d.MW.RateLimitByIP("admin_update_reapply", 10, time.Minute)).Post("/system/update/apply", d.Admin.ApplySystemUpdate)
		ar.With(d.MW.RequirePermission(domain.PermAdminUpdate), d.MW.RateLimitByIP("admin_update_reapply", 10, time.Minute)).Post("/system/update/rollback", d.Admin.RollbackSystemUpdate)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Put("/auth/config", d.Admin.UpdateAuthConfig)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/auth/smtp/test", d.Admin.TestSMTP)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/auth/oidc/test", d.Admin.TestOIDC)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/auth/saml/test", d.Admin.TestSAML)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/masking/test", d.Admin.TestMasking)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/logs/retention-preview", d.Admin.RetentionPreview)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/logs/run-retention", d.Admin.RunRetention)

		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/legal-templates", d.Admin.LegalTemplates)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/legal-documents", d.Admin.ListLegalDocuments)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/legal-documents", d.Admin.CreateLegalDocument)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Put("/legal-documents/{id}", d.Admin.UpdateLegalDocument)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Delete("/legal-documents/{id}", d.Admin.DeleteLegalDocument)

		ar.With(d.MW.RequireAnyPermission(domain.PermAdminProviders, domain.PermAdminModels)).Get("/providers", d.Admin.ListProviders)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers", d.Admin.CreateProvider)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Put("/providers/{id}", d.Admin.UpdateProvider)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Delete("/providers/{id}", d.Admin.DeleteProvider)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminProviders, domain.PermAdminModels)).Post("/providers/{id}/discover-models", d.Admin.DiscoverProviderModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/providers/{id}/models/import", d.Admin.ImportProviderModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers/{id}/codex/login/start", d.Admin.CodexLoginStart)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers/{id}/codex/device/start", d.Admin.CodexDeviceLoginStart)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers/{id}/codex/login/complete", d.Admin.CodexLoginComplete)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Get("/providers/{id}/codex/login/status", d.Admin.CodexLoginStatus)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers/{id}/codex/logout", d.Admin.CodexLogout)

		ar.With(d.MW.RequireAnyPermission(domain.PermAdminProviders, domain.PermAdminModels)).Get("/upstream-models", d.Admin.ListUpstreamModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/upstream-models", d.Admin.CreateUpstreamModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Put("/upstream-models/{id}", d.Admin.UpdateUpstreamModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Delete("/upstream-models/{id}", d.Admin.DeleteUpstreamModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/upstream-models/{id}/refresh-capabilities", d.Admin.RefreshUpstreamModelCapabilities)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminProviders, domain.PermAdminModels)).Get("/pricing/openrouter/models", d.Admin.ListOpenRouterModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/upstream-models/openrouter-pricing", d.Admin.ApplyOpenRouterPricing)

		ar.With(d.MW.RequireAnyPermission(domain.PermAdminModels, domain.PermAdminGroups)).Get("/virtual-models", d.Admin.ListVirtualModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/virtual-models", d.Admin.CreateVirtualModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Put("/virtual-models/{id}", d.Admin.UpdateVirtualModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Delete("/virtual-models/{id}", d.Admin.DeleteVirtualModel)

		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Get("/policy-group-templates", d.Admin.PolicyGroupTemplates)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminGroups, domain.PermAdminUsers, domain.PermAdminBilling)).Get("/policy-groups", d.Admin.ListPolicyGroups)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Post("/policy-groups", d.Admin.CreatePolicyGroup)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Put("/policy-groups/{id}", d.Admin.UpdatePolicyGroup)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Delete("/policy-groups/{id}", d.Admin.DeletePolicyGroup)

		ar.With(d.MW.RequireAnyPermission(domain.PermAdminUsers, domain.PermAdminBilling)).Get("/users", d.Admin.ListUsers)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Patch("/users/{id}", d.Admin.UpdateUser)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Post("/users/{id}/reset-2fa", d.Admin.ResetUser2FA)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Get("/users/{id}/keys", d.Admin.ListUserKeys)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Delete("/users/{id}/keys/{keyId}", d.Admin.RevokeUserKey)

		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Get("/invites", d.Admin.ListInvites)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Post("/invites", d.Admin.CreateInvite)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Delete("/invites/{id}", d.Admin.RevokeInvite)

		ar.With(d.MW.RequirePermission(domain.PermAdminBilling)).Post("/users/{id}/topup", d.Admin.TopUpUser)
		ar.With(d.MW.RequirePermission(domain.PermAdminBilling)).Get("/users/{id}/ledger", d.Admin.UserLedger)

		ar.Get("/usage/summary", d.Admin.UsageSummary)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsMetadata, domain.PermAdminLogsScopedMetadata)).Get("/logs/accounts", d.Admin.LogAccounts)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsMetadata, domain.PermAdminLogsScopedMetadata)).Get("/logs/accounts/{id}/keys", d.Admin.LogAccountKeys)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsMetadata, domain.PermAdminLogsScopedMetadata)).Get("/logs", d.Admin.Logs)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsMetadata, domain.PermAdminLogsScopedMetadata)).Get("/logs/sessions", d.Admin.LogSessions)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsMetadata, domain.PermAdminLogsScopedMetadata)).Get("/logs/sessions/{sessionId}", d.Admin.LogSessionDetail)
		ar.With(d.MW.RequireAnyPermission(domain.PermAdminLogsBody, domain.PermAdminLogsScopedBody)).Get("/logs/{id}/body", d.Admin.AdminLogBody)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsDelete)).Get("/logs/purge-preview", d.Admin.PurgeLogsPreview)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsDelete), d.MW.RateLimitByIP("admin_logs_purge", 10, time.Minute)).Post("/logs/purge", d.Admin.PurgeLogs)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsDelete)).Post("/logs/hard-delete", d.Admin.HardDeleteLogs)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsExport)).Post("/logs/export", d.Admin.ExportLogs)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsMetadata)).Get("/audit-logs", d.Admin.AuditLogs)
	})
}
