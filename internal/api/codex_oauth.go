package api

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/go-chi/chi/v5"
)

func (h *AdminHandlers) ensureCodexManager() *codex.Manager {
	if h.codexMgr == nil {
		h.codexMgr = codex.NewManager(codex.DefaultOptions(), h.providers, h.cipher)
		if h.discovery != nil {
			h.discovery.WithCodexOAuth(h.codexMgr)
		}
	}
	return h.codexMgr
}

func writeCodexError(w http.ResponseWriter, err error) {
	var oauthErr *codex.OAuthError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
	case errors.Is(err, codex.ErrNotCodexProvider), errors.Is(err, domain.ErrValidation):
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, codex.ErrInvalidState), errors.Is(err, codex.ErrStateExpired):
		writeJSONError(w, http.StatusBadRequest, "invalid_or_expired_state", err.Error())
	case errors.Is(err, codex.ErrLoginRequired):
		writeJSONError(w, http.StatusBadRequest, "codex_login_required", err.Error())
	case errors.As(err, &oauthErr):
		writeJSONError(w, http.StatusBadGateway, "codex_oauth_failed", oauthErr.Error())
	default:
		writeJSONError(w, http.StatusBadGateway, "codex_oauth_failed", err.Error())
	}
}

// CodexLoginStart begins a Codex OAuth login for a provider instance and
// returns the authorization URL to open in a browser. An optional JSON body
// {"redirect_uri": "..."} overrides the callback URL for reverse-proxy or
// manual callback flows.
func (h *AdminHandlers) CodexLoginStart(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	provider, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
			return
		}
	}
	start, err := h.ensureCodexManager().StartLoginWithRedirect(r.Context(), id, requestOrigin(r), req.RedirectURI)
	if err != nil {
		writeCodexError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.codex_login_start", "provider_instance", id.String(), map[string]any{
		"provider_name": provider.Name,
		"redirect_uri":  start.RedirectURI,
		"expires_at":    start.ExpiresAt,
	})
	writeJSON(w, http.StatusOK, start)
}

// CodexLoginComplete completes a Codex OAuth login using a pasted callback URL
// (or explicit state and code). It allows administrators to finish login when
// the OAuth callback cannot be delivered directly to the router, for example
// behind a reverse proxy or with a localhost Codex CLI redirect URI.
func (h *AdminHandlers) CodexLoginComplete(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	provider, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		CallbackURL string `json:"callback_url"`
		State       string `json:"state"`
		Code        string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	mgr := h.ensureCodexManager()
	params := codex.CallbackParams{
		State: strings.TrimSpace(req.State),
		Code:  strings.TrimSpace(req.Code),
	}
	if raw := strings.TrimSpace(req.CallbackURL); raw != "" {
		parsed, err := codex.ParseCallbackInput(raw)
		if err != nil {
			writeCodexError(w, err)
			return
		}
		params = parsed
	}
	if params.Error != "" {
		if failErr := mgr.FailLoginForProvider(id, params.State, params.Error, params.ErrorDescription); failErr != nil {
			writeCodexError(w, failErr)
			return
		}
		writeJSONError(w, http.StatusBadRequest, "codex_oauth_failed", codexCallbackErrorMessage(params.Error, params.ErrorDescription))
		return
	}
	if params.State == "" || params.Code == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "callback_url or state and code are required")
		return
	}
	res, err := mgr.CompleteLoginForProvider(r.Context(), id, params.State, params.Code)
	if err != nil {
		writeCodexError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.codex_login", "provider_instance", id.String(), map[string]any{
		"provider_name": provider.Name,
		"manual":        true,
		"account_id":    res.AccountID,
		"email":         res.Email,
		"plan_type":     res.PlanType,
	})
	writeJSON(w, http.StatusOK, res)
}

// CodexDeviceLoginStart begins a Codex device-code login (equivalent to
// `codex login --device-auth`). The admin opens the returned verification URL,
// enters the user code, and the background poller stores credentials on success.
func (h *AdminHandlers) CodexDeviceLoginStart(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	provider, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	start, err := h.ensureCodexManager().StartDeviceLogin(r.Context(), id)
	if err != nil {
		writeCodexError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.codex_login_start", "provider_instance", id.String(), map[string]any{
		"provider_name": provider.Name,
		"method":        "device",
		"expires_at":    start.ExpiresAt,
	})
	writeJSON(w, http.StatusOK, start)
}

// CodexLoginStatus reports the provider's connection and latest login state
// without ever returning token material.
func (h *AdminHandlers) CodexLoginStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	status, err := h.ensureCodexManager().Status(r.Context(), id)
	if err != nil {
		writeCodexError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// CodexLogout deletes the provider's stored Codex OAuth credentials.
func (h *AdminHandlers) CodexLogout(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	provider, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if err := h.ensureCodexManager().Logout(r.Context(), id); err != nil {
		writeCodexError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.codex_logout", "provider_instance", id.String(), map[string]any{
		"provider_name": provider.Name,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"provider_id": id,
		"connected":   false,
		"status":      "not_connected",
	})
}

// CodexOAuthCallback handles the public OAuth redirect, validates state,
// exchanges the authorization code, and stores encrypted tokens.
func (h *AdminHandlers) CodexOAuthCallback(w http.ResponseWriter, r *http.Request) {
	mgr := h.ensureCodexManager()
	q := r.URL.Query()
	state := strings.TrimSpace(q.Get("state"))
	if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
		// Surface the provider's denial without echoing any credential material.
		failErr := mgr.FailLogin(state, errParam, q.Get("error_description"))
		msg := codexCallbackErrorMessage(errParam, q.Get("error_description"))
		if failErr != nil {
			msg = failErr.Error()
		}
		writeCodexCallbackResponse(w, r, http.StatusBadRequest, false, msg)
		return
	}
	code := strings.TrimSpace(q.Get("code"))
	if state == "" || code == "" {
		writeCodexCallbackResponse(w, r, http.StatusBadRequest, false, "Missing authorization code or state")
		return
	}
	res, err := mgr.CompleteLogin(r.Context(), state, code)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, codex.ErrInvalidState) || errors.Is(err, codex.ErrStateExpired) || errors.Is(err, domain.ErrValidation) {
			status = http.StatusBadRequest
		}
		writeCodexCallbackResponse(w, r, status, false, err.Error())
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), nil, "provider.codex_login", "provider_instance", res.ProviderID.String(), map[string]any{
		"account_id": res.AccountID,
		"email":      res.Email,
		"plan_type":  res.PlanType,
	})
	writeCodexCallbackResponse(w, r, http.StatusOK, true, "Codex login complete. You can close this window.")
}

func codexCallbackErrorMessage(errCode, desc string) string {
	clean := func(s string, max int) string {
		s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
		if len(s) > max {
			return s[:max] + "…"
		}
		return s
	}
	errCode = clean(errCode, 100)
	desc = clean(desc, 200)
	msg := "Codex authorization failed"
	if errCode != "" {
		msg += ": " + errCode
	}
	if desc != "" {
		msg += " (" + desc + ")"
	}
	return msg
}

func writeCodexCallbackResponse(w http.ResponseWriter, r *http.Request, status int, ok bool, message string) {
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json") {
		if ok {
			writeJSON(w, status, map[string]any{"ok": true, "message": message})
			return
		}
		writeJSONError(w, status, "codex_login_failed", message)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		_, _ = w.Write([]byte("<!doctype html><html><body><h3>" + html.EscapeString(message) + "</h3></body></html>"))
		return
	}
	_, _ = w.Write([]byte("<!doctype html><html><body><h3>Codex login failed</h3><p>" + html.EscapeString(message) + "</p></body></html>"))
}
