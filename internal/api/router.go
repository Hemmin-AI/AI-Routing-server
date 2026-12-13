package api

import (
	"net/http"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type RouterDeps struct {
	MW      *Middleware
	Auth    *AuthHandlers
	Me      *MeHandlers
	Admin   *AdminHandlers
	Gateway *gateway.Handler
	WebUI   http.Handler
}

// BuildMainRouter builds the primary HTTP server router.
// When mountAdmin is false (because ADMIN_LISTEN_ADDR runs on a separate internal port),
// /admin/* routes are not exposed on the main listener.
func BuildMainRouter(d RouterDeps, mountAdmin bool) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})

	// 1. Model Invocation Gateway (/v1/*, /v1beta/*) — API key auth ONLY.
	if d.Gateway != nil {
		d.Gateway.RegisterRoutes(r)
	}

	// 2. Public Authentication endpoints
	r.Route("/api/auth", func(ar chi.Router) {
		ar.Get("/status", d.Auth.Status)
		ar.Post("/signup", d.Auth.Signup)
		ar.Post("/login", d.Auth.Login)
		ar.Post("/logout", d.Auth.Logout)
	})

	// 3. User Self-Service Portal (/me/*) — Session + CSRF ONLY.
	r.Route("/me", func(mr chi.Router) {
		mr.Use(d.MW.RequireSession)
		mr.Use(d.MW.RequireCSRF)

		mr.Get("/profile", d.Me.Profile)

		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Get("/keys", d.Me.ListKeys)
		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Post("/keys", d.Me.CreateKey)
		mr.With(d.MW.RequirePermission(domain.PermSelfKeys)).Delete("/keys/{id}", d.Me.RevokeKey)

		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/usage", d.Me.Usage)
		mr.With(d.MW.RequirePermission(domain.PermSelfUsage)).Get("/logs", d.Me.Logs)
	})

	// 4. Admin Portal (/admin/*) — Session + CSRF + Fine-grained Permissions.
	if mountAdmin {
		mountAdminRoutes(r, d)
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

// BuildAdminRouter builds a dedicated router when ADMIN_LISTEN_ADDR is configured.
func BuildAdminRouter(d RouterDeps) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	r.Route("/api/auth", func(ar chi.Router) {
		ar.Get("/status", d.Auth.Status)
		ar.Post("/signup", d.Auth.Signup)
		ar.Post("/login", d.Auth.Login)
		ar.Post("/logout", d.Auth.Logout)
	})
	mountAdminRoutes(r, d)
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

func isAPIPrefix(p string) bool {
	return strings.HasPrefix(p, "/api/") ||
		strings.HasPrefix(p, "/me/") ||
		strings.HasPrefix(p, "/admin/") ||
		strings.HasPrefix(p, "/v1/") ||
		strings.HasPrefix(p, "/v1beta/") ||
		p == "/v1" || p == "/v1beta" || p == "/me" || p == "/admin"
}

func mountAdminRoutes(r chi.Router, d RouterDeps) {
	r.Route("/admin", func(ar chi.Router) {
		ar.Use(d.MW.RequireSession)
		ar.Use(d.MW.RequireCSRF)
		ar.Use(d.MW.RequireAnyAdmin)

		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Get("/settings", d.Admin.GetSettings)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Put("/settings", d.Admin.UpdateSettings)
		ar.With(d.MW.RequirePermission(domain.PermAdminSettings)).Post("/settings/refresh-rate", d.Admin.RefreshExchangeRate)

		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Get("/providers", d.Admin.ListProviders)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Post("/providers", d.Admin.CreateProvider)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Put("/providers/{id}", d.Admin.UpdateProvider)
		ar.With(d.MW.RequirePermission(domain.PermAdminProviders)).Delete("/providers/{id}", d.Admin.DeleteProvider)

		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Get("/upstream-models", d.Admin.ListUpstreamModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/upstream-models", d.Admin.CreateUpstreamModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Put("/upstream-models/{id}", d.Admin.UpdateUpstreamModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Delete("/upstream-models/{id}", d.Admin.DeleteUpstreamModel)

		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Get("/virtual-models", d.Admin.ListVirtualModels)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Post("/virtual-models", d.Admin.CreateVirtualModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Put("/virtual-models/{id}", d.Admin.UpdateVirtualModel)
		ar.With(d.MW.RequirePermission(domain.PermAdminModels)).Delete("/virtual-models/{id}", d.Admin.DeleteVirtualModel)

		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Get("/policy-groups", d.Admin.ListPolicyGroups)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Post("/policy-groups", d.Admin.CreatePolicyGroup)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Put("/policy-groups/{id}", d.Admin.UpdatePolicyGroup)
		ar.With(d.MW.RequirePermission(domain.PermAdminGroups)).Delete("/policy-groups/{id}", d.Admin.DeletePolicyGroup)

		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Get("/users", d.Admin.ListUsers)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Patch("/users/{id}", d.Admin.UpdateUser)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Get("/users/{id}/keys", d.Admin.ListUserKeys)
		ar.With(d.MW.RequirePermission(domain.PermAdminUsers)).Delete("/users/{id}/keys/{keyId}", d.Admin.RevokeUserKey)

		ar.With(d.MW.RequirePermission(domain.PermAdminBilling)).Post("/users/{id}/topup", d.Admin.TopUpUser)
		ar.With(d.MW.RequirePermission(domain.PermAdminBilling)).Get("/users/{id}/ledger", d.Admin.UserLedger)

		ar.With(d.MW.RequirePermission(domain.PermAdminLogsMetadata)).Get("/usage/summary", d.Admin.UsageSummary)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsMetadata)).Get("/logs", d.Admin.Logs)
		ar.With(d.MW.RequirePermission(domain.PermAdminLogsMetadata)).Get("/audit-logs", d.Admin.AuditLogs)
	})
}
