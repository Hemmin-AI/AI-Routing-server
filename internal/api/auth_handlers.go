package api

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	ssoBindCookieName  = "air_sso_bind"
	mfaBindCookieName  = "air_mfa_bind"
	mfaTokenCookieName = "air_mfa_token"
	mfaCookiePath      = "/api/auth"
	mfaCookieTTL       = 10 * time.Minute
)

type AuthHandlers struct {
	authSvc       *auth.Service
	secureCookies bool
	legal         *repository.LegalRepo
	settings      *repository.SettingsRepo
	phase3        *repository.Phase3AuthRepo
}

func NewAuthHandlers(authSvc *auth.Service, secureCookies bool) *AuthHandlers {
	return &AuthHandlers{authSvc: authSvc, secureCookies: secureCookies}
}

func (h *AuthHandlers) WithPhase2(legalRepo *repository.LegalRepo, settings *repository.SettingsRepo) *AuthHandlers {
	h.legal = legalRepo
	h.settings = settings
	return h
}

func (h *AuthHandlers) WithPhase3(phase3 *repository.Phase3AuthRepo) *AuthHandlers {
	h.phase3 = phase3
	return h
}

func (h *AuthHandlers) ActiveLegal(w http.ResponseWriter, r *http.Request) {
	var cfg domain.SystemSettings
	if h.settings != nil {
		var err error
		cfg, err = h.settings.GetTyped(r.Context())
		if err != nil {
			mapDomainError(w, err)
			return
		}
	}
	docs := []domain.LegalDocument{}
	if h.legal != nil {
		if active, err := h.legal.ListActive(r.Context()); err == nil {
			docs = active
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"legal_enabled":   cfg.LegalEnabled,
		"documents":       docs,
		"logging_summary": logging.SystemLoggingSummary(cfg),
	})
}

func (h *AuthHandlers) Status(w http.ResponseWriter, r *http.Request) {
	st, err := h.authSvc.GetStatus(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *AuthHandlers) ValidateInvite(w http.ResponseWriter, r *http.Request) {
	if h.phase3 == nil {
		writeJSONError(w, http.StatusNotFound, "invite_invalid", "Invite not found")
		return
	}
	code := strings.TrimSpace(chi.URLParam(r, "code"))
	inv, err := h.phase3.GetValidInviteByCode(r.Context(), code)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	signature := ""
	if h.settings != nil {
		if cfg, cerr := h.settings.GetTyped(r.Context()); cerr == nil {
			if group, gerr := h.phase3.GetPolicyGroupLogging(r.Context(), inv.PolicyGroupID); gerr == nil {
				signature = logging.ConsentPolicySignature(cfg, group)
			} else {
				signature = logging.ConsentPolicySignature(cfg, domain.PolicyGroup{})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":                    true,
		"code":                     inv.Code,
		"policy_group_name":        inv.PolicyGroupName,
		"invited_email":            inv.InvitedEmail,
		"initial_topup_tokens":     inv.InitialTopupTokens,
		"initial_topup_nano_usd":   inv.InitialTopupNanoUSD,
		"expires_at":               inv.ExpiresAt,
		"logging_policy_signature": signature,
	})
}

func (h *AuthHandlers) SendVerificationCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	if err := h.authSvc.SendSignupVerificationCode(r.Context(), req.Email); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *AuthHandlers) Signup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email               string      `json:"email"`
		DisplayName         string      `json:"display_name"`
		Password            string      `json:"password"`
		AcceptedDocumentIDs []uuid.UUID `json:"accepted_document_ids"`
		AcceptedDocuments   []struct {
			ID      uuid.UUID `json:"id"`
			Version int       `json:"version"`
		} `json:"accepted_documents"`
		AcceptedDocumentVersions map[string]int `json:"accepted_document_versions"`
		LoggingPolicySignature   string         `json:"logging_policy_signature"`
		PolicySignature          string         `json:"policy_signature"`
		Locale                   string         `json:"locale"`
		InviteCode               string         `json:"invite_code"`
		VerificationCode         string         `json:"verification_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	acceptedDocs := make([]auth.AcceptedDocument, 0, len(req.AcceptedDocuments)+len(req.AcceptedDocumentVersions))
	for _, d := range req.AcceptedDocuments {
		acceptedDocs = append(acceptedDocs, auth.AcceptedDocument{ID: d.ID, Version: d.Version})
	}
	if len(req.AcceptedDocumentVersions) > 0 {
		for rawID, ver := range req.AcceptedDocumentVersions {
			if id, ok := parseUUID(rawID); ok {
				acceptedDocs = append(acceptedDocs, auth.AcceptedDocument{ID: id, Version: ver})
			}
		}
	}
	signature := strings.TrimSpace(req.LoggingPolicySignature)
	if signature == "" {
		signature = strings.TrimSpace(req.PolicySignature)
	}
	bundle, err := h.authSvc.SignupPhase3(r.Context(), auth.SignupInput{
		Email:                  req.Email,
		DisplayName:            req.DisplayName,
		Password:               req.Password,
		AcceptedDocumentIDs:    req.AcceptedDocumentIDs,
		AcceptedDocuments:      acceptedDocs,
		LoggingPolicySignature: signature,
		Locale:                 req.Locale,
		InviteCode:             req.InviteCode,
		VerificationCode:       req.VerificationCode,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.setSessionCookie(w, bundle.SessionToken, bundle.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       bundle.User,
		"csrf_token": bundle.CSRFToken,
	})
}

func (h *AuthHandlers) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	res, err := h.authSvc.LoginWith2FA(r.Context(), req.Email, req.Password)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if res.MFARequired {
		h.setMFAChallengeCookies(w, res.MFAToken, res.MFABindToken)
		writeJSON(w, http.StatusOK, map[string]any{
			"mfa_required": true,
			"mfa_token":    res.MFAToken,
		})
		return
	}
	h.setSessionCookie(w, res.Bundle.SessionToken, res.Bundle.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       res.Bundle.User,
		"csrf_token": res.Bundle.CSRFToken,
	})
}

func (h *AuthHandlers) VerifyLogin2FA(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MFAToken string `json:"mfa_token"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	mfaToken := strings.TrimSpace(req.MFAToken)
	if mfaToken == "" {
		if c, cerr := r.Cookie(mfaTokenCookieName); cerr == nil {
			mfaToken = strings.TrimSpace(c.Value)
		}
	}
	bindToken := ""
	if c, cerr := r.Cookie(mfaBindCookieName); cerr == nil {
		bindToken = c.Value
	}
	bundle, err := h.authSvc.VerifyLogin2FA(r.Context(), mfaToken, bindToken, req.Code)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.clearMFAChallengeCookies(w)
	h.setSessionCookie(w, bundle.SessionToken, bundle.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       bundle.User,
		"csrf_token": bundle.CSRFToken,
	})
}

// OIDC SSO endpoints

func (h *AuthHandlers) OIDCStart(w http.ResponseWriter, r *http.Request) {
	targetURL, bindToken, err := h.authSvc.StartOIDCLogin(r.Context(), requestOrigin(r))
	if err != nil {
		http.Redirect(w, r, "/?sso_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	h.setSSOBindCookie(w, bindToken)
	http.Redirect(w, r, targetURL, http.StatusFound)
}

func (h *AuthHandlers) OIDCCallback(w http.ResponseWriter, r *http.Request) {
	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		desc := strings.TrimSpace(r.URL.Query().Get("error_description"))
		msg := errParam
		if desc != "" {
			msg += ": " + desc
		}
		http.Redirect(w, r, "/?sso_error="+url.QueryEscape(msg), http.StatusFound)
		return
	}
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	bindToken := h.readSSOBindCookie(r)
	h.clearSSOBindCookie(w)
	res, err := h.authSvc.CompleteOIDCCallback(r.Context(), state, code, bindToken)
	if err != nil {
		http.Redirect(w, r, "/?sso_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	if res.MFARequired {
		h.setMFAChallengeCookies(w, res.MFAToken, res.MFABindToken)
		http.Redirect(w, r, "/?mfa_required=1", http.StatusFound)
		return
	}
	h.setSessionCookie(w, res.Bundle.SessionToken, res.Bundle.ExpiresAt)
	http.Redirect(w, r, "/", http.StatusFound)
}

// SAML 2.0 SSO endpoints

func (h *AuthHandlers) SAMLMetadata(w http.ResponseWriter, r *http.Request) {
	xmlDoc, err := h.authSvc.BuildSAMLMetadata(r.Context(), requestOrigin(r))
	if err != nil {
		mapDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xmlDoc))
}

func (h *AuthHandlers) SAMLStart(w http.ResponseWriter, r *http.Request) {
	targetURL, bindToken, err := h.authSvc.StartSAMLLogin(r.Context(), requestOrigin(r))
	if err != nil {
		http.Redirect(w, r, "/?sso_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	h.setSSOBindCookie(w, bindToken)
	http.Redirect(w, r, targetURL, http.StatusFound)
}

func (h *AuthHandlers) SAMLACS(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_form", "Failed to parse SAML ACS form payload")
		return
	}
	samlResp := r.PostFormValue("SAMLResponse")
	if strings.TrimSpace(samlResp) == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "SAMLResponse is required")
		return
	}
	bindToken := h.readSSOBindCookie(r)
	h.clearSSOBindCookie(w)
	res, err := h.authSvc.CompleteSAMLACS(r.Context(), samlResp, requestOrigin(r), bindToken)
	if err != nil {
		if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json") {
			mapDomainError(w, err)
			return
		}
		http.Redirect(w, r, "/?sso_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	if res.MFARequired {
		h.setMFAChallengeCookies(w, res.MFAToken, res.MFABindToken)
		http.Redirect(w, r, "/?mfa_required=1", http.StatusFound)
		return
	}
	h.setSessionCookie(w, res.Bundle.SessionToken, res.Bundle.ExpiresAt)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (h *AuthHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_ = h.authSvc.Logout(r.Context(), c.Value)
		http.SetCookie(w, &http.Cookie{
			Name:     SessionCookieName,
			Value:    "",
			Path:     "/",
			Expires:  time.Unix(0, 0),
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   h.secureCookies,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *AuthHandlers) setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookies,
	})
}

func (h *AuthHandlers) setShortCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     mfaCookiePath,
		MaxAge:   int(mfaCookieTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookies,
	})
}

func (h *AuthHandlers) clearShortCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     mfaCookiePath,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookies,
	})
}

func (h *AuthHandlers) setSSOBindCookie(w http.ResponseWriter, token string) {
	h.setShortCookie(w, ssoBindCookieName, token)
}

func (h *AuthHandlers) readSSOBindCookie(r *http.Request) string {
	if c, err := r.Cookie(ssoBindCookieName); err == nil {
		return c.Value
	}
	return ""
}

func (h *AuthHandlers) clearSSOBindCookie(w http.ResponseWriter) {
	h.clearShortCookie(w, ssoBindCookieName)
}

func (h *AuthHandlers) setMFAChallengeCookies(w http.ResponseWriter, mfaToken, bindToken string) {
	h.setShortCookie(w, mfaTokenCookieName, mfaToken)
	h.setShortCookie(w, mfaBindCookieName, bindToken)
}

func (h *AuthHandlers) clearMFAChallengeCookies(w http.ResponseWriter) {
	h.clearShortCookie(w, mfaTokenCookieName)
	h.clearShortCookie(w, mfaBindCookieName)
}

func requestFromTrustedProxy(r *http.Request) bool {
	raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if raw == "" {
		return false
	}
	remote := parseRemoteIP(r.RemoteAddr)
	if remote == nil {
		return false
	}
	for _, entry := range strings.Split(raw, ",") {
		s := strings.TrimSpace(entry)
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
		if _, ipnet, err := net.ParseCIDR(s); err == nil && ipnet.Contains(remote) {
			return true
		}
	}
	return false
}

func requestOrigin(r *http.Request) string {
	if base := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")); base != "" {
		return strings.TrimRight(base, "/")
	}
	trustedProxy := requestFromTrustedProxy(r)
	scheme := "http"
	if r.TLS != nil || (trustedProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	host := r.Host
	if xfHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfHost != "" && trustedProxy {
		host = xfHost
	}
	if host == "" {
		host = "127.0.0.1:8080"
	}
	return scheme + "://" + host
}
