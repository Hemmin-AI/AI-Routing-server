package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/discovery"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"
	"github.com/Hemmin-AI/AI-Routing-server/internal/openrouter"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type AdminHandlers struct {
	settings     *repository.SettingsRepo
	providers    *repository.ProviderRepo
	groups       *repository.PolicyGroupRepo
	users        *repository.UserRepo
	keys         *repository.APIKeyRepo
	billing      *billing.Service
	billRepo     *repository.BillingRepo
	logs         *repository.LogRepo
	refresher    *billing.ExchangeRateRefresher
	cipher       storage.KeyCipher
	legal        *repository.LegalRepo
	recorder     *logging.Recorder
	retention    *logging.RetentionWorker
	phase3Auth   *repository.Phase3AuthRepo
	authSvc      *auth.Service
	bodyStore    storage.BodyStore
	adminNetMgr  *AdminNetworkManager
	discovery    *discovery.Client
	codexMgr     *codex.Manager
	openRouter   *openrouter.Client
	updateCheck  *updatecheck.Checker
	updater      *updater.Client
	reauthMu     sync.Mutex
	reauthFailed map[uuid.UUID]reauthAttempt
}

type reauthAttempt struct {
	failures    int
	lockedUntil time.Time
}

func (h *AdminHandlers) WithUpdate(checker *updatecheck.Checker, updaterClient *updater.Client) *AdminHandlers {
	h.updateCheck = checker
	h.updater = updaterClient
	return h
}

func (h *AdminHandlers) WithPhase2(legalRepo *repository.LegalRepo, recorder *logging.Recorder, retention *logging.RetentionWorker) *AdminHandlers {
	h.legal = legalRepo
	h.recorder = recorder
	h.retention = retention
	return h
}

func (h *AdminHandlers) WithPhase3(
	phase3Auth *repository.Phase3AuthRepo,
	authSvc *auth.Service,
	bodyStore storage.BodyStore,
	adminNetMgr *AdminNetworkManager,
) *AdminHandlers {
	h.phase3Auth = phase3Auth
	h.authSvc = authSvc
	h.bodyStore = bodyStore
	h.adminNetMgr = adminNetMgr
	return h
}

// WithCodexOAuth attaches the Codex OAuth manager used by login/status/logout
// and model discovery.
func (h *AdminHandlers) WithCodexOAuth(mgr *codex.Manager) *AdminHandlers {
	if mgr == nil {
		return h
	}
	h.codexMgr = mgr
	if h.discovery == nil {
		h.discovery = discovery.NewClient()
	}
	h.discovery.WithCodexOAuth(mgr)
	return h
}

func NewAdminHandlers(
	settings *repository.SettingsRepo,
	providers *repository.ProviderRepo,
	groups *repository.PolicyGroupRepo,
	users *repository.UserRepo,
	keys *repository.APIKeyRepo,
	billingSvc *billing.Service,
	billRepo *repository.BillingRepo,
	logs *repository.LogRepo,
	refresher *billing.ExchangeRateRefresher,
	cipher storage.KeyCipher,
) *AdminHandlers {
	codexMgr := codex.NewManager(codex.DefaultOptions(), providers, cipher)
	return &AdminHandlers{
		settings:   settings,
		providers:  providers,
		groups:     groups,
		users:      users,
		keys:       keys,
		billing:    billingSvc,
		billRepo:   billRepo,
		logs:       logs,
		refresher:  refresher,
		cipher:     cipher,
		discovery:  discovery.NewClient().WithCodexOAuth(codexMgr),
		codexMgr:   codexMgr,
		openRouter: openrouter.NewClient(),
	}
}

func (h *AdminHandlers) GetSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *AdminHandlers) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var req struct {
		SelfSignupEnabled      *bool                  `json:"self_signup_enabled"`
		DisplayCurrency        *string                `json:"display_currency"`
		ExchangeRateMode       *string                `json:"exchange_rate_mode"`
		FixedExchangeRate      *string                `json:"fixed_exchange_rate"`
		Timezone               *string                `json:"timezone"`
		Anthropic1MBetaHeader  *string                `json:"anthropic_1m_beta_header"`
		LogForceEnabled        *bool                  `json:"log_force_enabled"`
		LogUserOptInAllowed    *bool                  `json:"log_user_opt_in_allowed"`
		LogSelfViewAllowed     *bool                  `json:"log_self_view_allowed"`
		LogSelfDeleteAllowed   *bool                  `json:"log_self_delete_allowed"`
		LogSelfUsageAllowed    *bool                  `json:"log_self_usage_allowed"`
		LogRetentionDays       *int                   `json:"log_retention_days"`
		MaskingEnabled         *bool                  `json:"masking_enabled"`
		MaskingPresets         *domain.MaskingPresets `json:"masking_presets"`
		MaskingCustomRules     *[]domain.MaskingRule  `json:"masking_custom_rules"`
		LegalEnabled           *bool                  `json:"legal_enabled"`
		ResponsesStateTTLHours *int                   `json:"responses_state_ttl_hours"`
		BYOKEnabled            *bool                  `json:"byok_enabled"`
		AdminNetworkMode       *string                `json:"admin_network_mode"`
		AdminSeparateAddr      *string                `json:"admin_separate_addr"`
		AdminAllowedCIDRs      *[]string              `json:"admin_allowed_cidrs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}

	currentCfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}

	updates := map[string]any{}
	if req.SelfSignupEnabled != nil {
		updates["self_signup_enabled"] = *req.SelfSignupEnabled
	}
	if req.DisplayCurrency != nil {
		c := strings.ToUpper(strings.TrimSpace(*req.DisplayCurrency))
		if !billing.IsSupportedCurrency(c) {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Unsupported display_currency")
			return
		}
		updates["display_currency"] = c
	}
	if req.ExchangeRateMode != nil {
		m := strings.TrimSpace(*req.ExchangeRateMode)
		if m != "fixed" && m != "auto" {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "exchange_rate_mode must be 'fixed' or 'auto'")
			return
		}
		updates["exchange_rate_mode"] = m
	}
	if req.FixedExchangeRate != nil {
		v, err := strconv.ParseFloat(strings.TrimSpace(*req.FixedExchangeRate), 64)
		if err != nil || v <= 0 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "fixed_exchange_rate must be a positive number")
			return
		}
		updates["fixed_exchange_rate"] = strings.TrimSpace(*req.FixedExchangeRate)
	}
	if req.Timezone != nil {
		tz := strings.TrimSpace(*req.Timezone)
		if _, err := billing.ResolveLocation(tz); err != nil {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid timezone")
			return
		}
		if tz == "" {
			tz = "system"
		}
		updates["timezone"] = tz
	}
	if req.Anthropic1MBetaHeader != nil {
		updates["anthropic_1m_beta_header"] = strings.TrimSpace(*req.Anthropic1MBetaHeader)
	}
	if req.LogForceEnabled != nil {
		updates["log_force_enabled"] = *req.LogForceEnabled
	}
	if req.LogUserOptInAllowed != nil {
		updates["log_user_opt_in_allowed"] = *req.LogUserOptInAllowed
	}
	if req.LogSelfViewAllowed != nil {
		updates["log_self_view_allowed"] = *req.LogSelfViewAllowed
	}
	if req.LogSelfDeleteAllowed != nil {
		updates["log_self_delete_allowed"] = *req.LogSelfDeleteAllowed
	}
	if req.LogSelfUsageAllowed != nil {
		updates["log_self_usage_allowed"] = *req.LogSelfUsageAllowed
	}
	if req.LogRetentionDays != nil {
		if *req.LogRetentionDays < 0 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "log_retention_days must be >= 0")
			return
		}
		updates["log_retention_days"] = *req.LogRetentionDays
	}
	if req.MaskingEnabled != nil {
		updates["masking_enabled"] = *req.MaskingEnabled
	}
	if req.MaskingPresets != nil {
		updates["masking_presets"] = *req.MaskingPresets
	}
	if req.MaskingCustomRules != nil {
		if err := logging.ValidateCustomRules(*req.MaskingCustomRules); err != nil {
			mapDomainError(w, err)
			return
		}
		updates["masking_custom_rules"] = *req.MaskingCustomRules
	}
	if req.LegalEnabled != nil {
		updates["legal_enabled"] = *req.LegalEnabled
	}
	if req.ResponsesStateTTLHours != nil {
		if *req.ResponsesStateTTLHours < 1 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "responses_state_ttl_hours must be >= 1")
			return
		}
		updates["responses_state_ttl_hours"] = *req.ResponsesStateTTLHours
	}
	if req.BYOKEnabled != nil {
		updates["byok_enabled"] = *req.BYOKEnabled
	}

	// Admin network separation settings
	nextNetMode := currentCfg.AdminNetworkMode
	nextSepAddr := currentCfg.AdminSeparateAddr
	if req.AdminNetworkMode != nil {
		m := strings.TrimSpace(*req.AdminNetworkMode)
		if m != domain.AdminNetworkSamePort && m != domain.AdminNetworkInternalOnly && m != domain.AdminNetworkSeparatePort {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid admin_network_mode")
			return
		}
		nextNetMode = m
		updates["admin_network_mode"] = m
	}
	if req.AdminSeparateAddr != nil {
		nextSepAddr = strings.TrimSpace(*req.AdminSeparateAddr)
		updates["admin_separate_addr"] = nextSepAddr
	}
	if req.AdminAllowedCIDRs != nil {
		cleaned, cerr := ValidateCIDRList(*req.AdminAllowedCIDRs)
		if cerr != nil {
			mapDomainError(w, cerr)
			return
		}
		updates["admin_allowed_cidrs"] = cleaned
	}

	// Network mode transitions are ordered so the admin surface is never left
	// exposed without policy: when enabling separate_port, bind the new listener
	// before persisting; when leaving separate_port, persist first and only then
	// stop the old listener.
	netChanged := req.AdminNetworkMode != nil || req.AdminSeparateAddr != nil
	prevNetMode := currentCfg.AdminNetworkMode
	prevNetAddr := currentCfg.AdminSeparateAddr
	boundNewSeparate := false
	if netChanged && h.adminNetMgr != nil && nextNetMode == domain.AdminNetworkSeparatePort {
		if err := h.adminNetMgr.Apply(r.Context(), nextNetMode, nextSepAddr); err != nil {
			mapDomainError(w, err)
			return
		}
		boundNewSeparate = true
	}

	if err := h.settings.SetMany(r.Context(), updates); err != nil {
		if boundNewSeparate && h.adminNetMgr != nil {
			_ = h.adminNetMgr.Apply(r.Context(), prevNetMode, prevNetAddr)
		}
		mapDomainError(w, err)
		return
	}
	if netChanged && h.adminNetMgr != nil && nextNetMode != domain.AdminNetworkSeparatePort {
		_ = h.adminNetMgr.Apply(r.Context(), nextNetMode, nextSepAddr)
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "settings.update", "system_settings", "global", updates)

	nextCurrency := currentCfg.DisplayCurrency
	if req.DisplayCurrency != nil {
		nextCurrency = strings.ToUpper(strings.TrimSpace(*req.DisplayCurrency))
	}
	nextExchangeMode := currentCfg.ExchangeRateMode
	if req.ExchangeRateMode != nil {
		nextExchangeMode = strings.TrimSpace(*req.ExchangeRateMode)
	}
	currencyChanged := !strings.EqualFold(nextCurrency, currentCfg.DisplayCurrency)
	modeBecameAuto := nextExchangeMode == "auto" && currentCfg.ExchangeRateMode != "auto"
	if nextExchangeMode == "auto" && h.refresher != nil &&
		(currencyChanged || modeBecameAuto || !strings.EqualFold(currentCfg.AutoExchangeRateCurrency, nextCurrency)) {
		// Fetch the new currency's rate immediately; on failure the mismatched
		// cached rate is not used because display settings are currency-tagged.
		_, _ = h.refresher.RefreshNow(r.Context())
	}

	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// Phase 3 Auth, Domain, 2FA, BYOK, SMTP, OIDC & SAML web-managed config

func (h *AdminHandlers) UpdateAuthConfig(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	current, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}

	var req struct {
		SelfSignupEnabled         *bool              `json:"self_signup_enabled"`
		BYOKEnabled               *bool              `json:"byok_enabled"`
		DomainRestrictionEnabled  *bool              `json:"domain_restriction_enabled"`
		AllowedEmailDomains       *[]string          `json:"allowed_email_domains"`
		EmailVerificationRequired *bool              `json:"email_verification_required"`
		TOTPEnabled               *bool              `json:"totp_enabled"`
		TOTPAdminPolicy           *string            `json:"totp_admin_policy"`
		TOTPUserPolicy            *string            `json:"totp_user_policy"`
		SMTPEnabled               *bool              `json:"smtp_enabled"`
		SMTPConfig                *domain.SMTPConfig `json:"smtp_config"`
		SMTPPassword              *string            `json:"smtp_password"`
		OIDCEnabled               *bool              `json:"oidc_enabled"`
		OIDCConfig                *domain.OIDCConfig `json:"oidc_config"`
		OIDCClientSecret          *string            `json:"oidc_client_secret"`
		SAMLEnabled               *bool              `json:"saml_enabled"`
		SAMLConfig                *domain.SAMLConfig `json:"saml_config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}

	updates := map[string]any{}
	auditSummary := map[string]any{}

	if req.SelfSignupEnabled != nil {
		updates["self_signup_enabled"] = *req.SelfSignupEnabled
		auditSummary["self_signup_enabled"] = *req.SelfSignupEnabled
	}
	if req.BYOKEnabled != nil {
		updates["byok_enabled"] = *req.BYOKEnabled
		auditSummary["byok_enabled"] = *req.BYOKEnabled
	}
	if req.DomainRestrictionEnabled != nil {
		updates["domain_restriction_enabled"] = *req.DomainRestrictionEnabled
		auditSummary["domain_restriction_enabled"] = *req.DomainRestrictionEnabled
	}
	if req.AllowedEmailDomains != nil {
		cleaned := make([]string, 0, len(*req.AllowedEmailDomains))
		for _, d := range *req.AllowedEmailDomains {
			d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
			if d != "" {
				cleaned = append(cleaned, d)
			}
		}
		updates["allowed_email_domains"] = cleaned
		auditSummary["allowed_email_domains_count"] = len(cleaned)
	}

	nextSMTPEnabled := current.SMTPEnabled
	if req.SMTPEnabled != nil {
		nextSMTPEnabled = *req.SMTPEnabled
		updates["smtp_enabled"] = nextSMTPEnabled
		auditSummary["smtp_enabled"] = nextSMTPEnabled
	}
	nextEmailVerify := current.EmailVerificationRequired
	if req.EmailVerificationRequired != nil {
		nextEmailVerify = *req.EmailVerificationRequired
	}
	if nextEmailVerify && !nextSMTPEnabled {
		writeJSONError(w, http.StatusBadRequest, "smtp_required", "SMTP mail server must be enabled before requiring email verification")
		return
	}
	if req.EmailVerificationRequired != nil {
		updates["email_verification_required"] = nextEmailVerify
		auditSummary["email_verification_required"] = nextEmailVerify
	}

	if req.TOTPEnabled != nil {
		updates["totp_enabled"] = *req.TOTPEnabled
		auditSummary["totp_enabled"] = *req.TOTPEnabled
	}
	if req.TOTPAdminPolicy != nil {
		p := strings.TrimSpace(*req.TOTPAdminPolicy)
		if p != "optional" && p != "required" {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "totp_admin_policy must be 'optional' or 'required'")
			return
		}
		updates["totp_admin_policy"] = p
		auditSummary["totp_admin_policy"] = p
	}
	if req.TOTPUserPolicy != nil {
		p := strings.TrimSpace(*req.TOTPUserPolicy)
		if p != "optional" && p != "required" {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "totp_user_policy must be 'optional' or 'required'")
			return
		}
		updates["totp_user_policy"] = p
		auditSummary["totp_user_policy"] = p
	}

	newSMTPPassword := req.SMTPPassword != nil && strings.TrimSpace(*req.SMTPPassword) != ""
	if req.SMTPConfig != nil {
		c := *req.SMTPConfig
		if c.Port <= 0 {
			c.Port = 587
		}
		if c.TLSMode != "starttls" && c.TLSMode != "implicit_tls" && c.TLSMode != "none" {
			c.TLSMode = "starttls"
		}
		updates["smtp_config"] = c
		auditSummary["smtp_host"] = c.Host
		// Never send the stored SMTP password to a newly configured host/user.
		if !newSMTPPassword && (strings.TrimSpace(c.Host) != strings.TrimSpace(current.SMTPConfig.Host) ||
			strings.TrimSpace(c.Username) != strings.TrimSpace(current.SMTPConfig.Username)) {
			updates["smtp_password_enc"] = ""
			auditSummary["smtp_password_cleared"] = true
		}
	}
	if newSMTPPassword {
		enc, err := h.cipher.Encrypt([]byte(*req.SMTPPassword))
		if err != nil {
			mapDomainError(w, err)
			return
		}
		updates["smtp_password_enc"] = enc
		auditSummary["smtp_password_updated"] = true
	}

	if req.OIDCEnabled != nil {
		updates["oidc_enabled"] = *req.OIDCEnabled
		auditSummary["oidc_enabled"] = *req.OIDCEnabled
	}
	newOIDCSecret := req.OIDCClientSecret != nil && strings.TrimSpace(*req.OIDCClientSecret) != ""
	if req.OIDCConfig != nil {
		c := *req.OIDCConfig
		if strings.TrimSpace(c.ProviderName) == "" {
			c.ProviderName = "SSO"
		}
		if strings.TrimSpace(c.Scopes) == "" {
			c.Scopes = "openid email profile"
		}
		for _, u := range []string{c.IssuerURL, c.AuthorizationEndpoint, c.TokenEndpoint, c.UserInfoEndpoint, c.JWKSURI} {
			if uerr := auth.ValidateSSOURL(u); uerr != nil {
				writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid OIDC URL: "+uerr.Error())
				return
			}
		}
		updates["oidc_config"] = c
		auditSummary["oidc_issuer_url"] = c.IssuerURL
		// Changing the issuer or any token/userinfo/jwks endpoint would let an
		// admin redirect the stored client secret; require re-entry instead.
		oldCfg := current.OIDCConfig
		if !newOIDCSecret && (strings.TrimRight(strings.TrimSpace(c.IssuerURL), "/") != strings.TrimRight(strings.TrimSpace(oldCfg.IssuerURL), "/") ||
			strings.TrimSpace(c.AuthorizationEndpoint) != strings.TrimSpace(oldCfg.AuthorizationEndpoint) ||
			strings.TrimSpace(c.TokenEndpoint) != strings.TrimSpace(oldCfg.TokenEndpoint) ||
			strings.TrimSpace(c.UserInfoEndpoint) != strings.TrimSpace(oldCfg.UserInfoEndpoint) ||
			strings.TrimSpace(c.JWKSURI) != strings.TrimSpace(oldCfg.JWKSURI)) {
			updates["oidc_client_secret_enc"] = ""
			auditSummary["oidc_secret_cleared"] = true
		}
	}
	if newOIDCSecret {
		enc, err := h.cipher.Encrypt([]byte(*req.OIDCClientSecret))
		if err != nil {
			mapDomainError(w, err)
			return
		}
		updates["oidc_client_secret_enc"] = enc
		auditSummary["oidc_secret_updated"] = true
	}

	if req.SAMLEnabled != nil {
		updates["saml_enabled"] = *req.SAMLEnabled
		auditSummary["saml_enabled"] = *req.SAMLEnabled
	}
	if req.SAMLConfig != nil {
		c := *req.SAMLConfig
		if strings.TrimSpace(c.ProviderName) == "" {
			c.ProviderName = "SAML SSO"
		}
		// Auto-extract EntityID, SSO URL, and X.509 certificate when IdP metadata XML is pasted
		if strings.TrimSpace(c.IdPMetadataXML) != "" && (strings.TrimSpace(c.IdPEntityID) == "" || strings.TrimSpace(c.IdPSSOURL) == "" || strings.TrimSpace(c.IdPCertPEM) == "") {
			if eid, ssoURL, certPEM, perr := auth.ParseSAMLIdPMetadata(c.IdPMetadataXML); perr == nil {
				if strings.TrimSpace(c.IdPEntityID) == "" {
					c.IdPEntityID = eid
				}
				if strings.TrimSpace(c.IdPSSOURL) == "" {
					c.IdPSSOURL = ssoURL
				}
				if strings.TrimSpace(c.IdPCertPEM) == "" {
					c.IdPCertPEM = certPEM
				}
			}
		}
		updates["saml_config"] = c
		auditSummary["saml_idp_entity_id"] = c.IdPEntityID
	}

	if err := h.settings.SetMany(r.Context(), updates); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "auth_config.update", "system_settings", "auth", auditSummary)

	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *AdminHandlers) TestSMTP(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		ToEmail      string             `json:"to_email"`
		SMTPConfig   *domain.SMTPConfig `json:"smtp_config"`
		SMTPPassword string             `json:"smtp_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	smtpCfg := cfg.SMTPConfig
	sameStoredTarget := true
	if req.SMTPConfig != nil {
		smtpCfg = *req.SMTPConfig
		sameStoredTarget = strings.TrimSpace(smtpCfg.Host) == strings.TrimSpace(cfg.SMTPConfig.Host) &&
			strings.TrimSpace(smtpCfg.Username) == strings.TrimSpace(cfg.SMTPConfig.Username)
	}
	pass := req.SMTPPassword
	if pass == "" && sameStoredTarget && h.authSvc != nil {
		pass, _ = h.authSvc.DecryptSMTPPassword(cfg)
	}
	if err := auth.SendSMTPMail(
		r.Context(),
		smtpCfg,
		pass,
		req.ToEmail,
		"[AI-Routing-server] SMTP Connection Test",
		"This is a test message from AI-Routing-server confirming your SMTP configuration works.",
	); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to_email": req.ToEmail})
}

func (h *AdminHandlers) TestOIDC(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		OIDCConfig *domain.OIDCConfig `json:"oidc_config"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	oidcCfg := cfg.OIDCConfig
	if req.OIDCConfig != nil {
		oidcCfg = *req.OIDCConfig
	}
	disc, err := auth.DiscoverOIDC(r.Context(), oidcCfg)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jwksCount := 0
	if disc.JWKSURI != "" {
		keys, kerr := auth.FetchJWKS(r.Context(), disc.JWKSURI)
		if kerr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "JWKS fetch failed: " + kerr.Error(), "discovery": disc})
			return
		}
		jwksCount = len(keys)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"discovery":  disc,
		"jwks_count": jwksCount,
	})
}

func (h *AdminHandlers) TestSAML(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		SAMLConfig *domain.SAMLConfig `json:"saml_config"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	samlCfg := cfg.SAMLConfig
	if req.SAMLConfig != nil {
		samlCfg = *req.SAMLConfig
	}
	res := auth.TestSAMLConfig(samlCfg)
	status := http.StatusOK
	if !res.Valid {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, res)
}

func (h *AdminHandlers) TestMasking(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MaskingPresets     domain.MaskingPresets `json:"masking_presets"`
		MaskingCustomRules []domain.MaskingRule  `json:"masking_custom_rules"`
		SampleText         string                `json:"sample_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if err := logging.ValidateCustomRules(req.MaskingCustomRules); err != nil {
		mapDomainError(w, err)
		return
	}
	masker, err := logging.NewMasker(req.MaskingPresets, req.MaskingCustomRules)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	masked, count, matched := masker.MaskText(req.SampleText)
	writeJSON(w, http.StatusOK, map[string]any{
		"masked_text":   masked,
		"match_count":   count,
		"matched_rules": matched,
	})
}

func (h *AdminHandlers) RetentionPreview(w http.ResponseWriter, r *http.Request) {
	if h.retention == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Retention worker not configured")
		return
	}
	var overrideDays *int
	if rawDays := strings.TrimSpace(r.URL.Query().Get("retention_days")); rawDays != "" {
		v, err := strconv.Atoi(rawDays)
		if err != nil || v < 0 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "retention_days must be a non-negative integer")
			return
		}
		overrideDays = &v
	}
	preview, err := h.retention.Preview(r.Context(), overrideDays)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *AdminHandlers) RunRetention(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.retention == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Retention worker not configured")
		return
	}
	bodies, states, err := h.retention.RunOnce(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "logs.run_retention", "conversation_bodies", "batch", map[string]any{
		"expired_bodies": bodies,
		"expired_states": states,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"expired_bodies": bodies,
		"expired_states": states,
	})
}

func (h *AdminHandlers) RefreshExchangeRate(w http.ResponseWriter, r *http.Request) {
	rate, err := h.refresher.RefreshNow(r.Context())
	cfg, _ := h.settings.GetTyped(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"rate":     rate,
			"error":    err.Error(),
			"settings": cfg,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rate":     rate,
		"settings": cfg,
	})
}

// Providers

func (h *AdminHandlers) enrichProviderHints(p *domain.ProviderInstance) {
	if p == nil || p.EncryptedCredentials == "" || h.cipher == nil {
		return
	}
	raw, err := h.cipher.Decrypt(p.EncryptedCredentials)
	if err != nil {
		return
	}
	var creds routing.DecryptedCredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return
	}
	p.KeyCount, p.KeyPoolHints = routing.SummarizeCredentials(creds)
}

func (h *AdminHandlers) ListProviders(w http.ResponseWriter, r *http.Request) {
	items, err := h.providers.ListProviders(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	for i := range items {
		h.enrichProviderHints(&items[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": items})
}

type providerRequest struct {
	Name         string                        `json:"name"`
	AdapterType  string                        `json:"adapter_type"`
	BaseURL      string                        `json:"base_url"`
	AuthType     string                        `json:"auth_type"`
	Credentials  *routing.DecryptedCredentials `json:"credentials"`
	ExtraHeaders map[string]string             `json:"extra_headers"`
	Enabled      bool                          `json:"enabled"`
}

func hasSubmittedProviderCreds(c *routing.DecryptedCredentials) bool {
	if c == nil {
		return false
	}
	if strings.TrimSpace(c.APIKey) != "" || strings.TrimSpace(c.HeaderValue) != "" || len(c.Extra) > 0 {
		return true
	}
	for _, entry := range c.APIKeys {
		if strings.TrimSpace(entry.APIKey) != "" {
			return true
		}
	}
	return false
}

func (h *AdminHandlers) CreateProvider(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var req providerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if err := validateProviderInput(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}

	encCreds := ""
	if req.AuthType != domain.AuthTypeNone && hasSubmittedProviderCreds(req.Credentials) {
		raw, _ := json.Marshal(req.Credentials)
		enc, err := h.cipher.Encrypt(raw)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		encCreds = enc
	}

	created, err := h.providers.CreateProvider(r.Context(), domain.ProviderInstance{
		Name:                 strings.TrimSpace(req.Name),
		AdapterType:          req.AdapterType,
		BaseURL:              strings.TrimSpace(req.BaseURL),
		AuthType:             req.AuthType,
		EncryptedCredentials: encCreds,
		ExtraHeaders:         req.ExtraHeaders,
		Enabled:              req.Enabled,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.enrichProviderHints(&created)
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.create", "provider_instance", created.ID.String(), map[string]any{
		"name":         created.Name,
		"adapter_type": created.AdapterType,
		"key_count":    created.KeyCount,
	})
	writeJSON(w, http.StatusCreated, created)
}

func (h *AdminHandlers) UpdateProvider(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	var req providerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if err := validateProviderInput(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}

	replaceCreds := false
	encCreds := ""
	if req.AuthType == domain.AuthTypeNone {
		replaceCreds = true
		encCreds = ""
	} else if hasSubmittedProviderCreds(req.Credentials) {
		raw, _ := json.Marshal(req.Credentials)
		enc, err := h.cipher.Encrypt(raw)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		replaceCreds = true
		encCreds = enc
	}

	updated, err := h.providers.UpdateProvider(r.Context(), domain.ProviderInstance{
		ID:                   id,
		Name:                 strings.TrimSpace(req.Name),
		AdapterType:          req.AdapterType,
		BaseURL:              strings.TrimSpace(req.BaseURL),
		AuthType:             req.AuthType,
		EncryptedCredentials: encCreds,
		ExtraHeaders:         req.ExtraHeaders,
		Enabled:              req.Enabled,
	}, replaceCreds)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.enrichProviderHints(&updated)
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.update", "provider_instance", updated.ID.String(), map[string]any{
		"name":                updated.Name,
		"replace_credentials": replaceCreds,
		"key_count":           updated.KeyCount,
	})
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) DeleteProvider(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	if err := h.providers.DeleteProvider(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.delete", "provider_instance", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func providerSSRFPolicy() *netguard.Policy {
	raw := strings.TrimSpace(os.Getenv("PROVIDER_ALLOWED_PRIVATE_CIDRS"))
	if raw == "" {
		return netguard.DefaultPolicy()
	}
	return netguard.NewPolicy(strings.Split(raw, ","))
}

func validateProviderInput(req providerRequest) error {
	if strings.TrimSpace(req.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if !domain.ValidAdapterType(req.AdapterType) {
		return fmt.Errorf("invalid adapter_type")
	}
	if !domain.ValidAuthType(req.AuthType) {
		return fmt.Errorf("invalid auth_type")
	}
	if req.AuthType == domain.AuthTypeCodexOAuth && req.AdapterType != domain.ProtocolOpenAIResponses {
		return fmt.Errorf("codex_oauth requires adapter_type openai_responses")
	}
	u, err := url.Parse(strings.TrimSpace(req.BaseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("base_url must be a valid http/https URL")
	}
	if err := providerSSRFPolicy().ValidateURL(req.BaseURL); err != nil {
		return fmt.Errorf("base_url rejected: %v", err)
	}
	return nil
}

// Upstream models

func (h *AdminHandlers) ListUpstreamModels(w http.ResponseWriter, r *http.Request) {
	items, err := h.providers.ListUpstreamModels(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"upstream_models": items})
}

func (h *AdminHandlers) CreateUpstreamModel(w http.ResponseWriter, r *http.Request) {
	var m domain.UpstreamModel
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if m.ProviderInstanceID == uuid.Nil || strings.TrimSpace(m.UpstreamModelID) == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "provider_instance_id and upstream_model_id are required")
		return
	}
	m.UpstreamModelID = strings.TrimSpace(m.UpstreamModelID)
	if err := validateUpstreamPricing(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err := normalizeUpstreamReasoningEfforts(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	created, err := h.providers.CreateUpstreamModel(r.Context(), m)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *AdminHandlers) UpdateUpstreamModel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Upstream model not found")
		return
	}
	var m domain.UpstreamModel
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	m.ID = id
	m.UpstreamModelID = strings.TrimSpace(m.UpstreamModelID)
	if err := validateUpstreamPricing(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if err := normalizeUpstreamReasoningEfforts(&m); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	updated, err := h.providers.UpdateUpstreamModel(r.Context(), m)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) DeleteUpstreamModel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Upstream model not found")
		return
	}
	if err := h.providers.DeleteUpstreamModel(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Virtual models

func (h *AdminHandlers) ListVirtualModels(w http.ResponseWriter, r *http.Request) {
	items, err := h.providers.ListVirtualModels(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"virtual_models": items})
}

func (h *AdminHandlers) CreateVirtualModel(w http.ResponseWriter, r *http.Request) {
	var vm domain.VirtualModel
	if err := json.NewDecoder(r.Body).Decode(&vm); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	vm.Name = strings.TrimSpace(vm.Name)
	if vm.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	created, err := h.providers.CreateVirtualModel(r.Context(), vm)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *AdminHandlers) UpdateVirtualModel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Virtual model not found")
		return
	}
	var vm domain.VirtualModel
	if err := json.NewDecoder(r.Body).Decode(&vm); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	vm.ID = id
	vm.Name = strings.TrimSpace(vm.Name)
	if vm.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	updated, err := h.providers.UpdateVirtualModel(r.Context(), vm)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) DeleteVirtualModel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Virtual model not found")
		return
	}
	if err := h.providers.DeleteVirtualModel(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Policy Groups & Templates

func (h *AdminHandlers) PolicyGroupTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": repository.DefaultPolicyGroupTemplates()})
}

func (h *AdminHandlers) ListPolicyGroups(w http.ResponseWriter, r *http.Request) {
	items, err := h.groups.List(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy_groups": items})
}

func (h *AdminHandlers) CreatePolicyGroup(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var g domain.PolicyGroup
	if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if err := validatePolicyGroup(g, *actor.PolicyGroup); err != nil {
		mapDomainError(w, err)
		return
	}
	created, err := h.groups.Create(r.Context(), g)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "policy_group.create", "policy_group", created.ID.String(), map[string]any{"slug": created.Slug, "name": created.Name})
	writeJSON(w, http.StatusCreated, created)
}

func (h *AdminHandlers) UpdatePolicyGroup(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Policy group not found")
		return
	}
	var g domain.PolicyGroup
	if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	g.ID = id
	existing, gerr := h.groups.GetByID(r.Context(), id)
	if gerr != nil {
		mapDomainError(w, gerr)
		return
	}
	if existing.IsSystem {
		mapDomainError(w, domain.ErrSystemGroupProtected)
		return
	}
	if verr := validateGroupAssignment(*actor.PolicyGroup, existing); verr != nil {
		mapDomainError(w, verr)
		return
	}
	if err := validatePolicyGroup(g, *actor.PolicyGroup); err != nil {
		mapDomainError(w, err)
		return
	}
	updated, err := h.groups.Update(r.Context(), g)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "policy_group.update", "policy_group", updated.ID.String(), map[string]any{
		"name":               updated.Name,
		"quota_mode":         updated.QuotaMode,
		"quota_limit":        updated.QuotaLimit,
		"reset_cycle":        updated.ResetCycle,
		"log_view_group_cnt": len(updated.LogViewGroupIDs),
	})
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) DeletePolicyGroup(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Policy group not found")
		return
	}
	existing, gerr := h.groups.GetByID(r.Context(), id)
	if gerr != nil {
		mapDomainError(w, gerr)
		return
	}
	if verr := validateGroupAssignment(*actor.PolicyGroup, existing); verr != nil {
		mapDomainError(w, verr)
		return
	}
	if err := h.groups.Delete(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "policy_group.delete", "policy_group", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// validateGroupAssignment verifies that the caller may grant or manage all
// permissions and log-view scopes held by the target group.
func validateGroupAssignment(callerGroup, targetGroup domain.PolicyGroup) error {
	for _, p := range targetGroup.Permissions {
		if !domain.HasPermission(callerGroup.Permissions, p) {
			return fmt.Errorf("%w: %s", domain.ErrPrivilegeEscalation, p)
		}
	}
	if len(targetGroup.LogViewGroupIDs) > 0 {
		targetHasScopedBody := slices.Contains(targetGroup.Permissions, domain.PermAdminLogsScopedBody)
		targetHasScopedMeta := slices.Contains(targetGroup.Permissions, domain.PermAdminLogsScopedMetadata)
		// A global logs permission only waives the subset check when it covers
		// every scoped log permission held by the target group.
		globalCovers := (!targetHasScopedBody || domain.HasPermission(callerGroup.Permissions, domain.PermAdminLogsBody)) &&
			(!targetHasScopedMeta || domain.HasPermission(callerGroup.Permissions, domain.PermAdminLogsMetadata))
		if !globalCovers {
			for _, targetGID := range targetGroup.LogViewGroupIDs {
				if !slices.Contains(callerGroup.LogViewGroupIDs, targetGID) {
					return fmt.Errorf("%w: cannot grant log viewing scope for group %s", domain.ErrPrivilegeEscalation, targetGID)
				}
			}
		}
	}
	return nil
}

func validatePolicyGroup(g domain.PolicyGroup, callerGroup domain.PolicyGroup) error {
	if strings.TrimSpace(g.Name) == "" {
		return fmt.Errorf("%w: group name is required", domain.ErrValidation)
	}
	if g.QuotaLimit < 0 || g.RPMLimit < 0 || g.TPMLimit < 0 {
		return fmt.Errorf("%w: limits cannot be negative", domain.ErrValidation)
	}
	return validateGroupAssignment(callerGroup, g)
}

// Users, 2FA Reset, Invites & Balances

func (h *AdminHandlers) ListUsers(w http.ResponseWriter, r *http.Request) {
	items, err := h.users.List(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	type userWithBalance struct {
		domain.User
		TopupTokens  int64 `json:"topup_tokens"`
		TopupNanoUSD int64 `json:"topup_nano_usd"`
	}
	out := make([]userWithBalance, 0, len(items))
	for _, u := range items {
		bal, _ := h.billRepo.GetBalance(r.Context(), u.ID)
		out = append(out, userWithBalance{
			User:         u,
			TopupTokens:  bal.TopupTokens,
			TopupNanoUSD: bal.TopupNanoUSD,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (h *AdminHandlers) UpdateUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	var req struct {
		PolicyGroupID uuid.UUID `json:"policy_group_id"`
		IsActive      bool      `json:"is_active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if id == actor.ID {
		mapDomainError(w, fmt.Errorf("%w: administrators cannot modify their own account here", domain.ErrPrivilegeEscalation))
		return
	}
	targetUser, uerr := h.users.GetWithGroupByID(r.Context(), id)
	if uerr != nil {
		mapDomainError(w, uerr)
		return
	}
	if targetUser.PolicyGroup != nil {
		if verr := validateGroupAssignment(*actor.PolicyGroup, *targetUser.PolicyGroup); verr != nil {
			mapDomainError(w, verr)
			return
		}
	}
	// Prevent assigning users to a group the actor cannot manage (permissions + log scope).
	targetGroup, gerr := h.groups.GetByID(r.Context(), req.PolicyGroupID)
	if gerr != nil {
		mapDomainError(w, gerr)
		return
	}
	if verr := validateGroupAssignment(*actor.PolicyGroup, targetGroup); verr != nil {
		mapDomainError(w, verr)
		return
	}
	updated, err := h.users.UpdatePolicyGroupAndActive(r.Context(), id, req.PolicyGroupID, req.IsActive)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "user.update", "user", updated.ID.String(), map[string]any{
		"policy_group_id": updated.PolicyGroupID.String(),
		"is_active":       updated.IsActive,
	})
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) ResetUser2FA(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	if id == actor.ID {
		mapDomainError(w, fmt.Errorf("%w: administrators cannot reset their own 2FA here", domain.ErrPrivilegeEscalation))
		return
	}
	targetUser, uerr := h.users.GetWithGroupByID(r.Context(), id)
	if uerr != nil {
		mapDomainError(w, uerr)
		return
	}
	if targetUser.PolicyGroup != nil {
		if verr := validateGroupAssignment(*actor.PolicyGroup, *targetUser.PolicyGroup); verr != nil {
			mapDomainError(w, verr)
			return
		}
	}
	if err := h.users.DisableTOTP(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "user.admin_reset_2fa", "user", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *AdminHandlers) ListInvites(w http.ResponseWriter, r *http.Request) {
	if h.phase3Auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"invites": []domain.InviteLink{}})
		return
	}
	actor, _ := UserFromContext(r.Context())
	groups, gerr := h.groups.List(r.Context())
	if gerr != nil {
		mapDomainError(w, gerr)
		return
	}
	groupByID := make(map[uuid.UUID]domain.PolicyGroup, len(groups))
	for _, g := range groups {
		groupByID[g.ID] = g
	}
	includeCodes := r.URL.Query().Get("include_code") == "true" &&
		actor.PolicyGroup != nil && domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAll)
	items, err := h.phase3Auth.ListInvites(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	filtered := make([]domain.InviteLink, 0, len(items))
	for _, inv := range items {
		if actor.PolicyGroup == nil {
			break
		}
		targetGroup, ok := groupByID[inv.PolicyGroupID]
		if !ok || validateGroupAssignment(*actor.PolicyGroup, targetGroup) != nil {
			continue
		}
		if !includeCodes {
			inv.Code = ""
		}
		filtered = append(filtered, inv)
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": filtered})
}

func (h *AdminHandlers) CreateInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.phase3Auth == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Invite repository not configured")
		return
	}
	var req struct {
		PolicyGroupID       uuid.UUID `json:"policy_group_id"`
		InitialTopupTokens  int64     `json:"initial_topup_tokens"`
		InitialTopupNanoUSD int64     `json:"initial_topup_nano_usd"`
		InvitedEmail        string    `json:"invited_email"`
		Memo                string    `json:"memo"`
		MaxUses             int       `json:"max_uses"`
		ExpiresInHours      int       `json:"expires_in_hours"`
		SendEmail           bool      `json:"send_email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if req.InitialTopupTokens < 0 || req.InitialTopupNanoUSD < 0 || req.MaxUses < 0 {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "Negative values are not allowed")
		return
	}
	if req.PolicyGroupID == uuid.Nil {
		def, err := h.groups.GetBySlug(r.Context(), "user")
		if err != nil {
			mapDomainError(w, err)
			return
		}
		req.PolicyGroupID = def.ID
	}
	targetGroup, err := h.groups.GetByID(r.Context(), req.PolicyGroupID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if verr := validateGroupAssignment(*actor.PolicyGroup, targetGroup); verr != nil {
		mapDomainError(w, verr)
		return
	}
	if (req.InitialTopupTokens > 0 || req.InitialTopupNanoUSD > 0) &&
		!domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminBilling) {
		mapDomainError(w, fmt.Errorf("%w: admin.billing permission is required to set initial balances on invites", domain.ErrPrivilegeEscalation))
		return
	}
	if req.MaxUses == 0 && strings.TrimSpace(req.InvitedEmail) != "" {
		req.MaxUses = 1
	}

	code, _, _, err := crypto.GenerateRandomToken("inv_", 18)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var expiresAt *time.Time
	if req.ExpiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(req.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}

	actorID := actor.ID
	created, err := h.phase3Auth.CreateInvite(r.Context(), domain.InviteLink{
		Code:                code,
		CreatedBy:           &actorID,
		PolicyGroupID:       req.PolicyGroupID,
		InitialTopupTokens:  req.InitialTopupTokens,
		InitialTopupNanoUSD: req.InitialTopupNanoUSD,
		InvitedEmail:        strings.TrimSpace(req.InvitedEmail),
		Memo:                strings.TrimSpace(req.Memo),
		MaxUses:             req.MaxUses,
		ExpiresAt:           expiresAt,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}

	emailSent := false
	emailErr := ""
	if req.SendEmail && created.InvitedEmail != "" && h.authSvc != nil {
		cfg, _ := h.settings.GetTyped(r.Context())
		if cfg.SMTPEnabled {
			pass, _ := h.authSvc.DecryptSMTPPassword(cfg)
			inviteURL := requestOrigin(r) + "/?invite=" + url.QueryEscape(created.Code)
			body := fmt.Sprintf("AI-Routing-server 초대가 도착했습니다.\n아래 링크에서 가입을 완료하세요:\n%s\n\nYou have been invited to AI-Routing-server. Sign up here:\n%s", inviteURL, inviteURL)
			if serr := auth.SendSMTPMail(r.Context(), cfg.SMTPConfig, pass, created.InvitedEmail, "[AI-Routing-server] Invitation", body); serr != nil {
				emailErr = serr.Error()
			} else {
				emailSent = true
			}
		} else {
			emailErr = "SMTP is not enabled"
		}
	}

	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "invite.create", "invite_link", created.ID.String(), map[string]any{
		"policy_group_id": created.PolicyGroupID.String(),
		"max_uses":        created.MaxUses,
		"invited_email":   created.InvitedEmail,
		"email_sent":      emailSent,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite":      created,
		"email_sent":  emailSent,
		"email_error": emailErr,
	})
}

func (h *AdminHandlers) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.phase3Auth == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "Invite not found")
		return
	}
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Invite not found")
		return
	}
	inv, ierr := h.phase3Auth.GetInviteByID(r.Context(), id)
	if ierr != nil {
		mapDomainError(w, ierr)
		return
	}
	invGroup, gerr := h.groups.GetByID(r.Context(), inv.PolicyGroupID)
	if gerr != nil {
		mapDomainError(w, gerr)
		return
	}
	if verr := validateGroupAssignment(*actor.PolicyGroup, invGroup); verr != nil {
		mapDomainError(w, verr)
		return
	}
	if err := h.phase3Auth.RevokeInvite(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "invite.revoke", "invite_link", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *AdminHandlers) TopUpUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	var req struct {
		DeltaTokens    int64  `json:"delta_tokens"`
		DeltaNanoUSD   int64  `json:"delta_nano_usd"`
		Memo           string `json:"memo"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	}
	bal, err := h.billing.TopUpUserIdempotent(r.Context(), actor.ID, id, req.DeltaTokens, req.DeltaNanoUSD, req.Memo, idempotencyKey)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bal)
}

func (h *AdminHandlers) UserLedger(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	entries, err := h.billRepo.ListLedgerByUser(r.Context(), id, 100)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ledger": entries})
}

func (h *AdminHandlers) ListUserKeys(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	keys, err := h.keys.ListByUser(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *AdminHandlers) RevokeUserKey(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	userID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	keyID, ok := parseUUID(chi.URLParam(r, "keyId"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Key not found")
		return
	}
	key, kerr := h.keys.GetByID(r.Context(), keyID)
	if kerr != nil {
		mapDomainError(w, kerr)
		return
	}
	if key.UserID != userID {
		writeJSONError(w, http.StatusNotFound, "not_found", "Key not found")
		return
	}
	targetUser, uerr := h.users.GetWithGroupByID(r.Context(), userID)
	if uerr != nil {
		mapDomainError(w, uerr)
		return
	}
	if targetUser.PolicyGroup != nil {
		if verr := validateGroupAssignment(*actor.PolicyGroup, *targetUser.PolicyGroup); verr != nil {
			mapDomainError(w, verr)
			return
		}
	}
	if err := h.keys.RevokeForUser(r.Context(), keyID, userID); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "api_key.admin_revoke", "api_key", keyID.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Usage, Scoped Log Explorer, Hard Delete, Dataset Export & Audit

func metadataScopeForActor(actor domain.User) domain.AdminLogScope {
	if actor.PolicyGroup == nil {
		return domain.AdminLogScope{}
	}
	if domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsMetadata) {
		return domain.AdminLogScope{AllowAll: true}
	}
	return domain.AdminLogScope{
		AllowAll:        false,
		AllowedGroupIDs: actor.PolicyGroup.LogViewGroupIDs,
	}
}

func bodyScopeForActor(actor domain.User) domain.AdminLogScope {
	if actor.PolicyGroup == nil {
		return domain.AdminLogScope{}
	}
	if domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsBody) {
		return domain.AdminLogScope{AllowAll: true}
	}
	if !domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsScopedBody) {
		return domain.AdminLogScope{}
	}
	return domain.AdminLogScope{
		AllowAll:        false,
		AllowedGroupIDs: actor.PolicyGroup.LogViewGroupIDs,
	}
}

func (h *AdminHandlers) UsageSummary(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var perms []string
	if actor.PolicyGroup != nil {
		perms = actor.PolicyGroup.Permissions
	}
	hasGlobalUsage := domain.HasPermission(perms, domain.PermAdminBilling) || domain.HasPermission(perms, domain.PermAdminLogsMetadata)
	hasScopedUsage := domain.HasPermission(perms, domain.PermAdminLogsScopedMetadata)
	hasUsersPerm := domain.HasPermission(perms, domain.PermAdminUsers)
	q := r.URL.Query()
	from := parseTimeQuery(q.Get("from"))
	to := parseTimeQuery(q.Get("to"))

	var (
		summary     repository.UsageSummary
		sharedUsage repository.UsageSummary
		byokUsage   repository.UsageSummary
		userCount   int
		err         error
		overview    repository.AdminOverviewStats
		hasOverview bool
	)
	if hasGlobalUsage {
		summary, err = h.logs.GetUsageSummary(r.Context(), nil, from, to)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		sharedUsage, byokUsage, _ = h.logs.GetUsageSummarySplit(r.Context(), nil)
		users, _ := h.users.List(r.Context())
		userCount = len(users)
		granularity := "day"
		if from != nil && to != nil && to.Sub(*from) <= 48*time.Hour {
			granularity = "hour"
		}
		overview, err = h.logs.GetAdminOverviewStats(r.Context(), nil, from, to, granularity)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		hasOverview = true
	} else if hasScopedUsage {
		scope := metadataScopeForActor(actor)
		summary, err = h.logs.GetUsageSummaryScoped(r.Context(), scope)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		sharedUsage, byokUsage, _ = h.logs.GetUsageSummarySplitScoped(r.Context(), scope)
		scopedUsers, _ := h.users.ListScopedForLogs(r.Context(), scope)
		userCount = len(scopedUsers)
		granularity := "day"
		if from != nil && to != nil && to.Sub(*from) <= 48*time.Hour {
			granularity = "hour"
		}
		overview, err = h.logs.GetAdminOverviewStats(r.Context(), &scope, from, to, granularity)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		hasOverview = true
	} else if hasUsersPerm {
		users, _ := h.users.List(r.Context())
		userCount = len(users)
	}

	cfg, _ := h.settings.GetTyped(r.Context())
	providers, _ := h.providers.ListProviders(r.Context())
	upstreams, _ := h.providers.ListUpstreamModels(r.Context())
	vms, _ := h.providers.ListVirtualModels(r.Context())
	defaultGroupQuotaMode := "tokens"
	var defaultGroupQuotaLimit int64
	if defGroup, err := h.groups.GetBySlug(r.Context(), "user"); err == nil {
		defaultGroupQuotaMode = defGroup.QuotaMode
		defaultGroupQuotaLimit = defGroup.QuotaLimit
	}

	response := map[string]any{
		"summary":                        summary,
		"shared_usage":                   sharedUsage,
		"byok_usage":                     byokUsage,
		"user_count":                     userCount,
		"provider_count":                 len(providers),
		"upstream_model_count":           len(upstreams),
		"virtual_model_count":            len(vms),
		"default_user_group_quota_mode":  defaultGroupQuotaMode,
		"default_user_group_quota_limit": defaultGroupQuotaLimit,
		"display":                        buildDisplaySettings(cfg),
	}
	if hasOverview {
		usageByID := make(map[uuid.UUID]repository.AdminProviderUsageStat, len(overview.Providers))
		for _, stat := range overview.Providers {
			usageByID[stat.ProviderInstanceID] = stat
		}
		providerRows := make([]map[string]any, 0, len(providers))
		for _, p := range providers {
			stat := usageByID[p.ID]
			row := map[string]any{
				"id":       p.ID,
				"name":     p.Name,
				"enabled":  p.Enabled,
				"requests": stat.Requests,
				"errors":   stat.Errors,
			}
			if stat.LastErrorAt != nil {
				row["last_error_at"] = stat.LastErrorAt
			}
			providerRows = append(providerRows, row)
		}
		response["overview"] = map[string]any{
			"totals":        overview.Totals,
			"trend":         overview.Trend,
			"by_model":      overview.ByModel,
			"recent_errors": overview.RecentErrors,
			"providers":     providerRows,
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// LogAccounts returns accounts, visible policy groups, and providers within the caller's AdminLogScope
// so scoped group auditors can drill down Account -> Key -> Record without requiring admin.users.
func (h *AdminHandlers) LogAccounts(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	scope := metadataScopeForActor(actor)
	users, err := h.users.ListScopedForLogs(r.Context(), scope)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	allGroups, _ := h.groups.List(r.Context())
	visibleGroups := []domain.PolicyGroup{}
	for _, g := range allGroups {
		if scope.AllowAll || slices.Contains(scope.AllowedGroupIDs, g.ID) {
			visibleGroups = append(visibleGroups, g)
		}
	}
	provs, _ := h.providers.ListProviders(r.Context())
	type provOpt struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}
	provOpts := make([]provOpt, 0, len(provs))
	for _, p := range provs {
		provOpts = append(provOpts, provOpt{ID: p.ID, Name: p.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scope_all":     scope.AllowAll,
		"users":         users,
		"policy_groups": visibleGroups,
		"providers":     provOpts,
	})
}

func (h *AdminHandlers) LogAccountKeys(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	scope := metadataScopeForActor(actor)
	uid, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	if !scope.AllowAll {
		target, err := h.users.GetWithGroupByID(r.Context(), uid)
		if err != nil || !slices.Contains(scope.AllowedGroupIDs, target.PolicyGroupID) {
			writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
			return
		}
	}
	keys, err := h.keys.ListByUser(r.Context(), uid)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *AdminHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	scope := metadataScopeForActor(actor)
	q := r.URL.Query()
	filter := repository.LogFilter{
		KeyQuery:        strings.TrimSpace(q.Get("key_query")),
		Model:           q.Get("model"),
		Status:          q.Get("status"),
		IngressProtocol: q.Get("ingress_protocol"),
		Scope:           &scope,
		Limit:           parseIntQuery(q.Get("limit"), 50),
		Offset:          parseIntQuery(q.Get("offset"), 0),
	}
	if rawUID := q.Get("user_id"); rawUID != "" {
		uid, ok := parseUUID(rawUID)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid user_id")
			return
		}
		filter.UserID = &uid
	}
	if rawKID := q.Get("api_key_id"); rawKID != "" {
		kid, ok := parseUUID(rawKID)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid api_key_id")
			return
		}
		filter.APIKeyID = &kid
	}
	if rawGID := q.Get("policy_group_id"); rawGID != "" {
		gid, ok := parseUUID(rawGID)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid policy_group_id")
			return
		}
		filter.PolicyGroupID = &gid
	}
	if rawPID := q.Get("provider_instance_id"); rawPID != "" {
		pid, ok := parseUUID(rawPID)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid provider_instance_id")
			return
		}
		filter.ProviderInstanceID = &pid
	}
	if rawBYOK := strings.TrimSpace(q.Get("is_byok")); rawBYOK == "true" || rawBYOK == "false" {
		b := rawBYOK == "true"
		filter.IsBYOK = &b
	}
	if rawIncDel := strings.TrimSpace(q.Get("include_soft_deleted")); rawIncDel == "false" {
		b := false
		filter.IncludeSoftDeleted = &b
	}
	if rawMin := strings.TrimSpace(q.Get("min_cost_usd")); rawMin != "" {
		if v, err := strconv.ParseFloat(rawMin, 64); err == nil && v >= 0 {
			nano := int64(v * float64(domain.NanoUSDPerUSD))
			filter.MinCostNanoUSD = &nano
		}
	}
	if rawMax := strings.TrimSpace(q.Get("max_cost_usd")); rawMax != "" {
		if v, err := strconv.ParseFloat(rawMax, 64); err == nil && v >= 0 {
			nano := int64(v * float64(domain.NanoUSDPerUSD))
			filter.MaxCostNanoUSD = &nano
		}
	}
	if from := parseTimeQuery(q.Get("from")); from != nil {
		filter.From = from
	}
	if to := parseTimeQuery(q.Get("to")); to != nil {
		filter.To = to
	}
	if sid := strings.TrimSpace(q.Get("session_id")); sid != "" {
		filter.SessionID = sid
	}

	items, total, err := h.logs.ListAdminLogs(r.Context(), filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":      items,
		"total":     total,
		"scope_all": scope.AllowAll,
	})
}

func adminLogFilterFromQuery(q url.Values, scope domain.AdminLogScope) (repository.LogFilter, bool) {
	filter := repository.LogFilter{
		KeyQuery:        strings.TrimSpace(q.Get("key_query")),
		Model:           q.Get("model"),
		Status:          q.Get("status"),
		IngressProtocol: q.Get("ingress_protocol"),
		Scope:           &scope,
		Limit:           parseIntQuery(q.Get("limit"), 50),
		Offset:          parseIntQuery(q.Get("offset"), 0),
	}
	if rawUID := q.Get("user_id"); rawUID != "" {
		uid, ok := parseUUID(rawUID)
		if !ok {
			return filter, false
		}
		filter.UserID = &uid
	}
	if rawKID := q.Get("api_key_id"); rawKID != "" {
		kid, ok := parseUUID(rawKID)
		if !ok {
			return filter, false
		}
		filter.APIKeyID = &kid
	}
	if rawGID := q.Get("policy_group_id"); rawGID != "" {
		gid, ok := parseUUID(rawGID)
		if !ok {
			return filter, false
		}
		filter.PolicyGroupID = &gid
	}
	if rawPID := q.Get("provider_instance_id"); rawPID != "" {
		pid, ok := parseUUID(rawPID)
		if !ok {
			return filter, false
		}
		filter.ProviderInstanceID = &pid
	}
	if rawBYOK := strings.TrimSpace(q.Get("is_byok")); rawBYOK == "true" || rawBYOK == "false" {
		b := rawBYOK == "true"
		filter.IsBYOK = &b
	}
	if rawIncDel := strings.TrimSpace(q.Get("include_soft_deleted")); rawIncDel == "false" {
		b := false
		filter.IncludeSoftDeleted = &b
	}
	if rawMin := strings.TrimSpace(q.Get("min_cost_usd")); rawMin != "" {
		if v, err := strconv.ParseFloat(rawMin, 64); err == nil && v >= 0 {
			nano := int64(v * float64(domain.NanoUSDPerUSD))
			filter.MinCostNanoUSD = &nano
		}
	}
	if rawMax := strings.TrimSpace(q.Get("max_cost_usd")); rawMax != "" {
		if v, err := strconv.ParseFloat(rawMax, 64); err == nil && v >= 0 {
			nano := int64(v * float64(domain.NanoUSDPerUSD))
			filter.MaxCostNanoUSD = &nano
		}
	}
	if from := parseTimeQuery(q.Get("from")); from != nil {
		filter.From = from
	}
	if to := parseTimeQuery(q.Get("to")); to != nil {
		filter.To = to
	}
	if sid := strings.TrimSpace(q.Get("session_id")); sid != "" {
		filter.SessionID = sid
	}
	return filter, true
}

func (h *AdminHandlers) LogSessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	scope := metadataScopeForActor(actor)
	filter, ok := adminLogFilterFromQuery(r.URL.Query(), scope)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid filter parameter")
		return
	}
	items, total, err := h.logs.ListAdminSessions(r.Context(), filter, filter.Limit, filter.Offset)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":  items,
		"total":     total,
		"scope_all": scope.AllowAll,
	})
}

func (h *AdminHandlers) LogSessionDetail(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	metadataScope := metadataScopeForActor(actor)
	bodyScope := bodyScopeForActor(actor)
	sessionID := strings.TrimSpace(chi.URLParam(r, "sessionId"))
	if sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "session_id is required")
		return
	}
	q := r.URL.Query()
	filter, ok := adminLogFilterFromQuery(q, metadataScope)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid filter parameter")
		return
	}
	limit, offset := parseSessionDetailPage(q)
	filter.SessionID = sessionID
	filter.Limit = limit
	filter.Offset = offset
	items, total, err := h.logs.ListAdminLogs(r.Context(), filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}

	transcript := []logging.ConversationMessage{}
	bodyReads := 0
	canViewBody := bodyScope.AllowAll || len(bodyScope.AllowedGroupIDs) > 0
	if canViewBody && h.recorder != nil {
		for _, item := range items {
			if !item.BodyLogged || item.BodyObjectKey == "" || item.BodyExpiredAt != nil || item.BodyHardDeletedAt != nil {
				continue
			}
			meta, merr := h.logs.GetAdminLogByIDScoped(r.Context(), item.ID, bodyScope)
			if merr != nil || !meta.BodyLogged || meta.BodyObjectKey == "" {
				continue
			}
			payload, lerr := h.recorder.Load(r.Context(), meta.BodyObjectKey)
			if lerr != nil {
				continue
			}
			msgs := logging.ExtractConversationMessages(item.IngressProtocol, payload.RequestBody, payload.ResponseBody, payload.CanonicalJSON)
			transcript = logging.MergeConversationTranscript(transcript, msgs)
			bodyReads++
		}
		if bodyReads > 0 {
			_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "log.admin_body_view", "conversation_session", sessionID, map[string]any{
				"session_id":    sessionID,
				"body_count":    bodyReads,
				"scoped_access": !bodyScope.AllowAll,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":        sessionID,
		"logs":              items,
		"transcript":        transcript,
		"body_view_allowed": canViewBody,
		"scope_all":         metadataScope.AllowAll,
		"has_more":          int64(offset+len(items)) < total,
		"total":             total,
		"limit":             limit,
		"offset":            offset,
	})
}

func (h *AdminHandlers) AuditLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, err := h.logs.ListAuditLogs(r.Context(), parseIntQuery(q.Get("limit"), 50), parseIntQuery(q.Get("offset"), 0))
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_logs": items})
}

func (h *AdminHandlers) AdminLogBody(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	scope := bodyScopeForActor(actor)
	logID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Log not found")
		return
	}
	meta, err := h.logs.GetAdminLogByIDScoped(r.Context(), logID, scope)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if !meta.BodyLogged || meta.BodyObjectKey == "" || h.recorder == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "Conversation body not available")
		return
	}
	payload, err := h.recorder.Load(r.Context(), meta.BodyObjectKey)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "log.admin_body_view", "request_log", meta.ID.String(), map[string]any{
		"request_id":     meta.RequestID,
		"target_user_id": meta.UserID.String(),
		"user_deleted":   meta.UserDeletedAt != nil,
		"scoped_access":  !scope.AllowAll,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"log":  meta,
		"body": payload,
	})
}

// HardDeleteLogs permanently purges conversation bodies from BodyStore & request_logs while preserving billing metadata.
func (h *AdminHandlers) HardDeleteLogs(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var req struct {
		LogIDs []uuid.UUID `json:"log_ids"`
		Reason string      `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if len(req.LogIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "log_ids is required")
		return
	}

	scope := metadataScopeForActor(actor)
	if domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsDelete) && !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		scope.AllowAll = true
	}

	refs, err := h.logs.HardDeleteCandidates(r.Context(), req.LogIDs, scope)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	deletedIDs := make([]uuid.UUID, 0, len(refs))
	var deleteErr error
	for _, ref := range refs {
		if cerr := r.Context().Err(); cerr != nil {
			deleteErr = cerr
			break
		}
		if h.bodyStore == nil {
			deleteErr = fmt.Errorf("body store is not configured")
			continue
		}
		if ref.ObjectKey == "" {
			continue
		}
		if derr := h.bodyStore.Delete(r.Context(), ref.ObjectKey); derr != nil {
			deleteErr = derr
			continue
		}
		deletedIDs = append(deletedIDs, ref.LogID)
	}
	if len(deletedIDs) > 0 {
		markCtx := r.Context()
		var cancel context.CancelFunc
		if markCtx.Err() != nil {
			markCtx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
		}
		if merr := h.logs.MarkBodiesHardDeleted(markCtx, deletedIDs); merr != nil {
			mapDomainError(w, merr)
			return
		}
		_ = h.logs.InsertAuditLog(context.Background(), &actor.ID, "log.admin_body_hard_delete", "conversation_bodies", "batch", map[string]any{
			"deleted_count": len(deletedIDs),
			"reason":        strings.TrimSpace(req.Reason),
		})
	}
	if deleteErr != nil {
		writeJSONError(w, http.StatusInternalServerError, "hard_delete_failed", "Failed to delete one or more conversation bodies; retry the request")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_count": len(deletedIDs),
	})
}

type purgeLogsRequest struct {
	Mode      string `json:"mode"`
	From      string `json:"from"`
	To        string `json:"to"`
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"`
}

func purgeFilterFromValues(actor domain.User, mode, fromRaw, toRaw, userIDRaw, sessionIDRaw string) (repository.LogPurgeFilter, error) {
	if mode != "bodies" && mode != "logs" {
		return repository.LogPurgeFilter{}, fmt.Errorf("mode must be bodies or logs")
	}
	filter := repository.LogPurgeFilter{SessionID: strings.TrimSpace(sessionIDRaw)}
	if raw := strings.TrimSpace(fromRaw); raw != "" {
		parsed := parseTimeQuery(raw)
		if parsed == nil {
			return repository.LogPurgeFilter{}, fmt.Errorf("invalid from timestamp")
		}
		filter.From = parsed
	}
	if raw := strings.TrimSpace(toRaw); raw != "" {
		parsed := parseTimeQuery(raw)
		if parsed == nil {
			return repository.LogPurgeFilter{}, fmt.Errorf("invalid to timestamp")
		}
		filter.To = parsed
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return repository.LogPurgeFilter{}, fmt.Errorf("from must be before to")
	}
	if raw := strings.TrimSpace(userIDRaw); raw != "" {
		id, ok := parseUUID(raw)
		if !ok {
			return repository.LogPurgeFilter{}, fmt.Errorf("invalid user_id")
		}
		filter.UserID = &id
	}
	scope := metadataScopeForActor(actor)
	if actor.PolicyGroup != nil && domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsDelete) && !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		scope.AllowAll = true
	}
	filter.Scope = scope
	return filter, nil
}

// PurgeLogsPreview counts request logs, conversation bodies, and response
// states matching an administrative purge filter.
func (h *AdminHandlers) PurgeLogsPreview(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	q := r.URL.Query()
	filter, err := purgeFilterFromValues(actor, q.Get("mode"), q.Get("from"), q.Get("to"), q.Get("user_id"), q.Get("session_id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if !filter.Scope.AllowAll && len(filter.Scope.AllowedGroupIDs) == 0 {
		writeJSONError(w, http.StatusForbidden, "forbidden", "No authorized log scope")
		return
	}
	stats, err := h.logs.CountPurgeTargets(r.Context(), filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// PurgeLogs permanently deletes matching conversation bodies ("bodies" mode)
// or request logs together with their bodies and response states ("logs" mode).
func (h *AdminHandlers) PurgeLogs(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var req purgeLogsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	filter, err := purgeFilterFromValues(actor, req.Mode, req.From, req.To, req.UserID, req.SessionID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if !filter.Scope.AllowAll && len(filter.Scope.AllowedGroupIDs) == 0 {
		writeJSONError(w, http.StatusForbidden, "forbidden", "No authorized log scope")
		return
	}

	const batchSize = 500
	var deletedLogs, deletedBodies, deletedStates int64
	for {
		if r.Context().Err() != nil {
			writeJSONError(w, http.StatusServiceUnavailable, "request_cancelled", "Purge was cancelled before completion; retry the request")
			return
		}
		refs, err := h.logs.ListPurgeBatch(r.Context(), filter, req.Mode, batchSize)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		if len(refs) == 0 {
			break
		}
		ids := make([]uuid.UUID, 0, len(refs))
		for _, ref := range refs {
			if ref.ObjectKey != "" {
				if h.bodyStore == nil {
					writeJSONError(w, http.StatusInternalServerError, "body_store_unavailable", "Body store is not configured")
					return
				}
				if derr := h.bodyStore.Delete(r.Context(), ref.ObjectKey); derr != nil {
					writeJSONError(w, http.StatusInternalServerError, "purge_failed", "Failed to delete a stored conversation body; retry the request")
					return
				}
				deletedBodies++
			}
			ids = append(ids, ref.LogID)
		}
		if req.Mode == "bodies" {
			states, merr := h.logs.MarkBodiesHardDeletedWithCount(r.Context(), ids)
			if merr != nil {
				mapDomainError(w, merr)
				return
			}
			deletedStates += states
		} else {
			logs, states, derr := h.logs.DeleteRequestLogsByIDs(r.Context(), ids)
			if derr != nil {
				mapDomainError(w, derr)
				return
			}
			deletedLogs += logs
			deletedStates += states
		}
		if len(refs) < batchSize {
			break
		}
	}

	_ = h.logs.InsertAuditLog(context.Background(), &actor.ID, "log.admin_purge", "request_log", "batch", map[string]any{
		"mode":                    req.Mode,
		"from":                    strings.TrimSpace(req.From),
		"to":                      strings.TrimSpace(req.To),
		"user_id":                 strings.TrimSpace(req.UserID),
		"session_id":              strings.TrimSpace(req.SessionID),
		"deleted_request_logs":    deletedLogs,
		"deleted_bodies":          deletedBodies,
		"deleted_response_states": deletedStates,
		"reason":                  strings.TrimSpace(req.Reason),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_request_logs":    deletedLogs,
		"deleted_bodies":          deletedBodies,
		"deleted_response_states": deletedStates,
	})
}

// ExportLogs exports recorded conversations to SFT messages_jsonl or raw_trace_jsonl with optional masking re-application.
func (h *AdminHandlers) ExportLogs(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	var req struct {
		Format             string `json:"format"`
		From               string `json:"from"`
		To                 string `json:"to"`
		Model              string `json:"model"`
		UserID             string `json:"user_id"`
		PolicyGroupID      string `json:"policy_group_id"`
		APIKeyID           string `json:"api_key_id"`
		OnlySuccess        bool   `json:"only_success"`
		ExcludeSoftDeleted bool   `json:"exclude_soft_deleted"`
		ReapplyMasking     bool   `json:"reapply_masking"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if req.Format == "" {
		req.Format = "messages_jsonl"
	}
	if req.UserID != "" {
		if _, ok := parseUUID(req.UserID); !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid user_id")
			return
		}
	}
	if req.PolicyGroupID != "" {
		if _, ok := parseUUID(req.PolicyGroupID); !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid policy_group_id")
			return
		}
	}
	if req.APIKeyID != "" {
		if _, ok := parseUUID(req.APIKeyID); !ok {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid api_key_id")
			return
		}
	}
	if req.From != "" && parseTimeQuery(req.From) == nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid from timestamp")
		return
	}
	if req.To != "" && parseTimeQuery(req.To) == nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "Invalid to timestamp")
		return
	}

	scope := metadataScopeForActor(actor)
	if domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminLogsExport) && !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		scope.AllowAll = true
	}

	incSoftDel := !req.ExcludeSoftDeleted
	filter := repository.LogFilter{
		Model:              req.Model,
		OnlySuccess:        req.OnlySuccess,
		IncludeSoftDeleted: &incSoftDel,
		Scope:              &scope,
	}
	if req.UserID != "" {
		if uid, ok := parseUUID(req.UserID); ok {
			filter.UserID = &uid
		}
	}
	if req.PolicyGroupID != "" {
		if gid, ok := parseUUID(req.PolicyGroupID); ok {
			filter.PolicyGroupID = &gid
		}
	}
	if req.APIKeyID != "" {
		if kid, ok := parseUUID(req.APIKeyID); ok {
			filter.APIKeyID = &kid
		}
	}
	if from := parseTimeQuery(req.From); from != nil {
		filter.From = from
	}
	if to := parseTimeQuery(req.To); to != nil {
		filter.To = to
	}

	logs, err := h.logs.ListLogsForExport(r.Context(), filter, 5000)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}

	if h.recorder == nil {
		mapDomainError(w, fmt.Errorf("%w: conversation recorder not configured", domain.ErrValidation))
		return
	}
	tmp, err := os.CreateTemp("", "ai-routing-export-*.jsonl")
	if err != nil {
		mapDomainError(w, err)
		return
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	count, err := logging.ExportJSONL(r.Context(), tmp, cfg, logs, h.recorder, logging.ExportOptions{
		Format:         req.Format,
		ReapplyMasking: req.ReapplyMasking,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		mapDomainError(w, err)
		return
	}

	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "log.dataset_export", "conversation_bodies", req.Format, map[string]any{
		"format":               req.Format,
		"exported_count":       count,
		"only_success":         req.OnlySuccess,
		"exclude_soft_deleted": req.ExcludeSoftDeleted,
		"reapply_masking":      req.ReapplyMasking,
		"model_filter":         req.Model,
	})

	filename := fmt.Sprintf("ai-routing-%s-%s.jsonl", req.Format, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("X-Export-Count", strconv.Itoa(count))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, tmp)
}

// Legal Documents

func (h *AdminHandlers) LegalTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": legal.DefaultLegalTemplates()})
}

func (h *AdminHandlers) ListLegalDocuments(w http.ResponseWriter, r *http.Request) {
	if h.legal == nil {
		writeJSON(w, http.StatusOK, map[string]any{"documents": []domain.LegalDocument{}})
		return
	}
	docs, err := h.legal.ListAll(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	cfg, _ := h.settings.GetTyped(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"legal_enabled":   cfg.LegalEnabled,
		"documents":       docs,
		"logging_summary": logging.SystemLoggingSummary(cfg),
	})
}

func (h *AdminHandlers) CreateLegalDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.legal == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Legal repository not configured")
		return
	}
	var doc domain.LegalDocument
	if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	created, err := h.legal.Create(r.Context(), doc)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "legal.create", "legal_document", created.ID.String(), map[string]any{
		"slug": created.Slug, "version": created.Version, "is_required": created.IsRequired,
	})
	writeJSON(w, http.StatusCreated, created)
}

func (h *AdminHandlers) UpdateLegalDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.legal == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Legal repository not configured")
		return
	}
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Legal document not found")
		return
	}
	var req struct {
		DocType      string                             `json:"doc_type"`
		IsRequired   bool                               `json:"is_required"`
		Enabled      bool                               `json:"enabled"`
		DisplayOrder int                                `json:"display_order"`
		Translations map[string]domain.LegalTranslation `json:"translations"`
		BumpVersion  bool                               `json:"bump_version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if req.DocType == "" {
		req.DocType = "custom"
	}
	updated, err := h.legal.Update(r.Context(), domain.LegalDocument{
		ID:           id,
		DocType:      req.DocType,
		IsRequired:   req.IsRequired,
		Enabled:      req.Enabled,
		DisplayOrder: req.DisplayOrder,
		Translations: req.Translations,
	}, req.BumpVersion)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "legal.update", "legal_document", updated.ID.String(), map[string]any{
		"slug": updated.Slug, "version": updated.Version, "bump_version": req.BumpVersion,
	})
	writeJSON(w, http.StatusOK, updated)
}

func (h *AdminHandlers) DeleteLegalDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	if h.legal == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "Legal repository not configured")
		return
	}
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Legal document not found")
		return
	}
	if err := h.legal.Delete(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "legal.delete", "legal_document", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
