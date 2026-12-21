package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type MeHandlers struct {
	authSvc     *auth.Service
	keys        *repository.APIKeyRepo
	billingRepo *repository.BillingRepo
	settings    *repository.SettingsRepo
	logs        *repository.LogRepo
	providers   *repository.ProviderRepo
	users       *repository.UserRepo
	legal       *repository.LegalRepo
	recorder    *logging.Recorder
	byok        *repository.BYOKRepo
	cipher      storage.KeyCipher
	resolver    *routing.Resolver
	gateway     *gateway.Handler
	byokPolicy  *netguard.Policy
}

func (h *MeHandlers) WithPhase2(users *repository.UserRepo, legalRepo *repository.LegalRepo, recorder *logging.Recorder) *MeHandlers {
	h.users = users
	h.legal = legalRepo
	h.recorder = recorder
	return h
}

func (h *MeHandlers) WithPhase3(byok *repository.BYOKRepo, cipher storage.KeyCipher, resolver *routing.Resolver) *MeHandlers {
	h.byok = byok
	h.cipher = cipher
	h.resolver = resolver
	return h
}

// WithGateway attaches the gateway handler used by the session-based model playground.
func (h *MeHandlers) WithGateway(gw *gateway.Handler) *MeHandlers {
	h.gateway = gw
	return h
}

// WithBYOKAllowedPrivateCIDRs sets CIDRs that user-supplied BYOK providers are
// additionally allowed to dial. Intended for tests; production uses the strict
// public-address policy.
func (h *MeHandlers) WithBYOKAllowedPrivateCIDRs(cidrs []string) *MeHandlers {
	h.byokPolicy = netguard.NewPolicy(cidrs)
	return h
}

func NewMeHandlers(
	authSvc *auth.Service,
	keys *repository.APIKeyRepo,
	billingRepo *repository.BillingRepo,
	settings *repository.SettingsRepo,
	logs *repository.LogRepo,
	providers *repository.ProviderRepo,
) *MeHandlers {
	return &MeHandlers{
		authSvc:     authSvc,
		keys:        keys,
		billingRepo: billingRepo,
		settings:    settings,
		logs:        logs,
		providers:   providers,
	}
}

func (h *MeHandlers) Profile(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	sess, _ := SessionFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	consentStatus := h.computeLegalConsentStatus(r.Context(), cfg, user)
	totpStatus := h.authSvc.ComputeTOTPStatus(cfg, user)

	writeJSON(w, http.StatusOK, map[string]any{
		"user":                user,
		"csrf_token":          sess.CSRFToken,
		"display":             buildDisplaySettings(cfg),
		"effective_logging":   effLog,
		"legal_consent":       consentStatus,
		"totp_status":         totpStatus,
		"byok_enabled":        cfg.BYOKEnabled && domain.HasPermission(user.PolicyGroup.Permissions, domain.PermSelfBYOK),
		"byok_system_enabled": cfg.BYOKEnabled,
	})
}

func (h *MeHandlers) computeLegalConsentStatus(ctx context.Context, cfg domain.SystemSettings, user domain.User) domain.LegalConsentStatus {
	st := domain.LegalConsentStatus{
		LegalEnabled:     cfg.LegalEnabled,
		PendingDocuments: []domain.LegalDocument{},
	}
	if user.PolicyGroup != nil {
		st.LoggingPolicySignature = logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
	}
	if !cfg.LegalEnabled || h.legal == nil {
		return st
	}
	activeDocs, err := h.legal.ListActive(ctx)
	if err != nil {
		return st
	}
	var reqDocs []domain.LegalDocument
	for _, d := range activeDocs {
		if d.IsRequired {
			reqDocs = append(reqDocs, d)
		}
	}
	if len(reqDocs) == 0 {
		return st
	}

	consented, err := h.legal.GetUserConsentedVersions(ctx, user.ID)
	if err != nil {
		return st
	}
	var missingDocs []domain.LegalDocument
	for _, d := range reqDocs {
		if ver, ok := consented[d.ID]; !ok || ver < d.Version {
			missingDocs = append(missingDocs, d)
		}
	}
	currentSig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
	if len(missingDocs) > 0 {
		st.RequiresConsent = true
		st.Reason = "document_updated"
		st.PendingDocuments = reqDocs
		return st
	}
	if user.ConsentedLoggingSignature != currentSig {
		st.RequiresConsent = true
		st.Reason = "logging_policy_changed"
		st.PendingDocuments = reqDocs
		return st
	}
	return st
}

// TOTP 2FA Self-Service

func (h *MeHandlers) SetupTOTP(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	secret, otpauthURL, err := h.authSvc.BeginTOTPSetup(r.Context(), user)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_url": otpauthURL,
	})
}

func (h *MeHandlers) VerifyTOTP(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	codes, err := h.authSvc.ConfirmTOTPSetup(r.Context(), user, req.Code)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"recovery_codes": codes,
	})
}

func (h *MeHandlers) DisableTOTP(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	if err := h.authSvc.DisableUserTOTP(r.Context(), user, req.Password, req.Code); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Personal Provider Keys (BYOK) — strictly scoped to session user

func (h *MeHandlers) ensureBYOKEnabled(ctx context.Context, user domain.User) error {
	if h.byok == nil || h.cipher == nil {
		return domain.ErrBYOKDisabled
	}
	cfg, err := h.settings.GetTyped(ctx)
	if err != nil {
		return err
	}
	if !cfg.BYOKEnabled {
		return domain.ErrBYOKDisabled
	}
	if user.PolicyGroup == nil || !domain.HasPermission(user.PolicyGroup.Permissions, domain.PermSelfBYOK) {
		return domain.ErrForbidden
	}
	return nil
}

func (h *MeHandlers) ListBYOK(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	if err := h.ensureBYOKEnabled(r.Context(), user); err != nil {
		mapDomainError(w, err)
		return
	}
	items, err := h.byok.ListByUser(r.Context(), user.ID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"byok_keys": items})
}

type byokKeyRequest struct {
	Name          string   `json:"name"`
	AdapterType   string   `json:"adapter_type"`
	BaseURL       string   `json:"base_url"`
	AuthType      string   `json:"auth_type"`
	APIKey        string   `json:"api_key"`
	HeaderName    string   `json:"header_name"`
	HeaderValue   string   `json:"header_value"`
	AllowedModels []string `json:"allowed_models"`
	PreferBYOK    bool     `json:"prefer_byok"`
	Enabled       bool     `json:"enabled"`
}

func (h *MeHandlers) CreateBYOK(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	if err := h.ensureBYOKEnabled(r.Context(), user); err != nil {
		mapDomainError(w, err)
		return
	}
	var req byokKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	if err := validateBYOKRequest(req, true, h.byokPolicy); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	authType := req.AuthType
	if authType == "" {
		authType = domain.AuthTypeAPIKey
	}
	creds := routing.DecryptedCredentials{
		APIKey:      strings.TrimSpace(req.APIKey),
		HeaderName:  strings.TrimSpace(req.HeaderName),
		HeaderValue: strings.TrimSpace(req.HeaderValue),
	}
	rawCreds, _ := json.Marshal(creds)
	enc, err := h.cipher.Encrypt(rawCreds)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	prefix := maskSecretPrefix(creds.APIKey)
	if authType == domain.AuthTypeCustomHeader {
		prefix = creds.HeaderName
	}

	created, err := h.byok.Create(r.Context(), domain.UserProviderKey{
		UserID:               user.ID,
		Name:                 strings.TrimSpace(req.Name),
		AdapterType:          req.AdapterType,
		BaseURL:              strings.TrimSpace(req.BaseURL),
		AuthType:             authType,
		KeyPrefix:            prefix,
		EncryptedCredentials: enc,
		AllowedModels:        cleanStringSlice(req.AllowedModels),
		PreferBYOK:           req.PreferBYOK,
		Enabled:              req.Enabled,
	})
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *MeHandlers) UpdateBYOK(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	if err := h.ensureBYOKEnabled(r.Context(), user); err != nil {
		mapDomainError(w, err)
		return
	}
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	var req byokKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	if err := validateBYOKRequest(req, false, h.byokPolicy); err != nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	authType := req.AuthType
	if authType == "" {
		authType = domain.AuthTypeAPIKey
	}

	replaceCreds := false
	enc := ""
	prefix := ""
	if strings.TrimSpace(req.APIKey) != "" || strings.TrimSpace(req.HeaderValue) != "" {
		creds := routing.DecryptedCredentials{
			APIKey:      strings.TrimSpace(req.APIKey),
			HeaderName:  strings.TrimSpace(req.HeaderName),
			HeaderValue: strings.TrimSpace(req.HeaderValue),
		}
		rawCreds, _ := json.Marshal(creds)
		var err error
		enc, err = h.cipher.Encrypt(rawCreds)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		replaceCreds = true
		prefix = maskSecretPrefix(creds.APIKey)
		if authType == domain.AuthTypeCustomHeader {
			prefix = creds.HeaderName
		}
	}

	updated, err := h.byok.UpdateForUser(r.Context(), domain.UserProviderKey{
		ID:                   id,
		UserID:               user.ID,
		Name:                 strings.TrimSpace(req.Name),
		AdapterType:          req.AdapterType,
		BaseURL:              strings.TrimSpace(req.BaseURL),
		AuthType:             authType,
		KeyPrefix:            prefix,
		EncryptedCredentials: enc,
		AllowedModels:        cleanStringSlice(req.AllowedModels),
		PreferBYOK:           req.PreferBYOK,
		Enabled:              req.Enabled,
	}, replaceCreds)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *MeHandlers) DeleteBYOK(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	if err := h.ensureBYOKEnabled(r.Context(), user); err != nil {
		mapDomainError(w, err)
		return
	}
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	if err := h.byok.DeleteForUser(r.Context(), id, user.ID); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func validateBYOKRequest(req byokKeyRequest, requireSecret bool, policy *netguard.Policy) error {
	if strings.TrimSpace(req.Name) == "" {
		return domain.ErrValidation
	}
	if !domain.ValidAdapterType(req.AdapterType) {
		return domain.ErrValidation
	}
	if policy != nil && len(policy.AllowCIDRs) > 0 {
		// Test/development override: still require a valid http(s) URL.
		u, err := url.Parse(strings.TrimSpace(req.BaseURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return domain.ErrValidation
		}
	} else if err := netguard.ValidatePublicURL(req.BaseURL); err != nil {
		return fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}
	authType := req.AuthType
	if authType == "" {
		authType = domain.AuthTypeAPIKey
	}
	if authType != domain.AuthTypeAPIKey && authType != domain.AuthTypeCustomHeader {
		return domain.ErrValidation
	}
	if requireSecret {
		if authType == domain.AuthTypeAPIKey && strings.TrimSpace(req.APIKey) == "" {
			return domain.ErrValidation
		}
		if authType == domain.AuthTypeCustomHeader && (strings.TrimSpace(req.HeaderName) == "" || strings.TrimSpace(req.HeaderValue) == "") {
			return domain.ErrValidation
		}
	}
	return nil
}

func maskSecretPrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) <= 8 {
		if len(raw) <= 3 {
			return "***"
		}
		return raw[:3] + "…"
	}
	return raw[:8] + "…"
}

func cleanStringSlice(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]struct{}{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func (h *MeHandlers) UpdatePreferences(w http.ResponseWriter, r *http.Request) {
	if h.users == nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "User preferences not configured")
		return
	}
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)

	var req struct {
		DataSharingEnabled *bool `json:"data_sharing_enabled"`
		CompleteOnboarding bool  `json:"complete_onboarding"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	if req.DataSharingEnabled != nil && !effLog.UserChoiceAllowed {
		if *req.DataSharingEnabled || effLog.ForceLogging {
			writeJSONError(w, http.StatusForbidden, "logging_choice_disabled", "Administrator policy controls conversation logging for your group")
			return
		}
	}
	updated, err := h.users.UpdatePreferences(r.Context(), user.ID, req.DataSharingEnabled, req.CompleteOnboarding)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":              updated,
		"effective_logging": logging.Evaluate(cfg, *updated.PolicyGroup, updated),
	})
}

func (h *MeHandlers) ChangePassword(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	if err := h.authSvc.ChangePassword(r.Context(), user, req.CurrentPassword, req.NewPassword); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *MeHandlers) SubmitLegalConsent(w http.ResponseWriter, r *http.Request) {
	if h.legal == nil {
		writeJSONError(w, http.StatusBadRequest, "legal_not_enabled", "Legal documents are not configured")
		return
	}
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req struct {
		AcceptedDocumentIDs []uuid.UUID `json:"accepted_document_ids"`
		AcceptedDocuments   []struct {
			ID      uuid.UUID `json:"id"`
			Version int       `json:"version"`
		} `json:"accepted_documents"`
		AcceptedDocumentVersions map[string]int `json:"accepted_document_versions"`
		LoggingPolicySignature   string         `json:"logging_policy_signature"`
		PolicySignature          string         `json:"policy_signature"`
		Locale                   string         `json:"locale"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	activeDocs, err := h.legal.ListActive(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	acceptedSet := map[uuid.UUID]struct{}{}
	for _, id := range req.AcceptedDocumentIDs {
		acceptedSet[id] = struct{}{}
	}
	acceptedVersions := map[uuid.UUID]int{}
	for _, d := range req.AcceptedDocuments {
		acceptedSet[d.ID] = struct{}{}
		acceptedVersions[d.ID] = d.Version
	}
	for rawID, ver := range req.AcceptedDocumentVersions {
		if id, ok := parseUUID(rawID); ok {
			acceptedSet[id] = struct{}{}
			acceptedVersions[id] = ver
		}
	}
	var reqDocs []domain.LegalDocument
	for _, d := range activeDocs {
		if d.IsRequired {
			reqDocs = append(reqDocs, d)
			if _, ok := acceptedSet[d.ID]; !ok {
				writeJSONError(w, http.StatusBadRequest, "validation_error", "All required legal documents must be accepted")
				return
			}
			if ver, ok := acceptedVersions[d.ID]; !ok || ver != d.Version {
				mapDomainError(w, fmt.Errorf("%w: legal document version changed", domain.ErrConsentOutdated))
				return
			}
		}
	}
	sig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
	submittedSig := strings.TrimSpace(req.LoggingPolicySignature)
	if submittedSig == "" {
		submittedSig = strings.TrimSpace(req.PolicySignature)
	}
	if len(reqDocs) > 0 && submittedSig != sig {
		mapDomainError(w, fmt.Errorf("%w: logging policy changed", domain.ErrConsentOutdated))
		return
	}
	if err := h.legal.RecordConsents(r.Context(), user.ID, reqDocs, req.Locale, sig); err != nil {
		mapDomainError(w, err)
		return
	}
	user.ConsentedLoggingSignature = sig
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"legal_consent": h.computeLegalConsentStatus(r.Context(), cfg, user),
	})
}

func (h *MeHandlers) ListKeys(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	items, err := h.keys.ListByUser(r.Context(), user.ID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": items})
}

func (h *MeHandlers) CreateKey(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	var req struct {
		Name          string `json:"name"`
		ForcedModel   string `json:"forced_model"`
		BYOKMode      string `json:"byok_mode"`
		SubLimitMode  string `json:"sub_limit_mode"`
		SubLimitValue int64  `json:"sub_limit_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	key, rawKey, err := h.authSvc.CreateAPIKeyWithBYOK(r.Context(), user.ID, req.Name, req.ForcedModel, req.BYOKMode, req.SubLimitMode, req.SubLimitValue)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":     key,
		"raw_key": rawKey,
	})
}

func (h *MeHandlers) UpdateKey(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	keyID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	var req struct {
		ForcedModel   string `json:"forced_model"`
		BYOKMode      string `json:"byok_mode"`
		SubLimitMode  string `json:"sub_limit_mode"`
		SubLimitValue int64  `json:"sub_limit_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	updated, err := h.authSvc.UpdateAPIKeyOptionsWithBYOK(r.Context(), keyID, user.ID, req.ForcedModel, req.BYOKMode, req.SubLimitMode, req.SubLimitValue)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": updated})
}

func (h *MeHandlers) RevokeKey(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	keyID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	if err := h.keys.RevokeForUser(r.Context(), keyID, user.ID); err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *MeHandlers) Usage(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfUsageAllowed {
		writeJSONError(w, http.StatusForbidden, "usage_view_disabled", "Self usage viewing is disabled by policy")
		return
	}
	periodStart, periodEnd, err := billing.ComputePeriodWindow(time.Now().UTC(), user.CreatedAt, *user.PolicyGroup, cfg.Timezone)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	periodUsage, err := h.billingRepo.GetPeriodUsage(r.Context(), user.ID, periodStart)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	bal, err := h.billingRepo.GetBalance(r.Context(), user.ID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	ledger, err := h.billingRepo.ListLedgerByUser(r.Context(), user.ID, 50)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	topupTokensTotal, err := h.billingRepo.SumLedgerTokens(r.Context(), user.ID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var modelNames []string
	if h.resolver != nil {
		modelNames, err = h.resolver.ListAllowedModelsForUser(r.Context(), user, nil)
		if err != nil {
			mapDomainError(w, err)
			return
		}
	} else {
		allowedModels, err := h.providers.ListAllowedVirtualModelsForGroup(r.Context(), *user.PolicyGroup)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		modelNames = make([]string, 0, len(allowedModels))
		for _, m := range allowedModels {
			modelNames = append(modelNames, m.Name)
		}
	}

	uid := user.ID
	sharedUsage, byokUsage, _ := h.logs.GetUsageSummarySplit(r.Context(), &uid)
	hasSuccessfulRequest, _ := h.logs.HasSuccessfulRequest(r.Context(), user.ID)
	availability := billing.ComputeUsageAvailability(*user.PolicyGroup, periodUsage, bal)

	writeJSON(w, http.StatusOK, map[string]any{
		"policy_group":                   user.PolicyGroup,
		"period_start":                   periodStart,
		"period_end":                     periodEnd,
		"period_used_tokens":             periodUsage.UsedTokens,
		"period_used_nano_usd":           periodUsage.UsedNanoUSD,
		"period_reserved_tokens":         periodUsage.ReservedTokens,
		"period_reserved_usd":            periodUsage.ReservedNanoUSD,
		"topup_tokens":                   bal.TopupTokens,
		"topup_tokens_total":             topupTokensTotal,
		"topup_nano_usd":                 bal.TopupNanoUSD,
		"ledger":                         ledger,
		"allowed_models":                 modelNames,
		"shared_usage":                   sharedUsage,
		"byok_usage":                     byokUsage,
		"has_successful_request":         hasSuccessfulRequest,
		"quota_state":                    availability.QuotaState,
		"has_available_quota_or_balance": availability.HasAvailableQuotaOrBalance,
		"has_topup_balance":              availability.HasTopupBalance,
		"display":                        buildDisplaySettings(cfg),
	})
}

func (h *MeHandlers) UsageStats(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfUsageAllowed {
		writeJSONError(w, http.StatusForbidden, "usage_view_disabled", "Self usage viewing is disabled by policy")
		return
	}
	q := r.URL.Query()
	from := parseTimeQuery(q.Get("from"))
	to := parseTimeQuery(q.Get("to"))
	if from != nil && to != nil && from.After(*to) {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "from must be before to")
		return
	}
	stats, err := h.logs.GetUserUsageStats(r.Context(), user.ID, from, to)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *MeHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfUsageAllowed {
		writeJSONError(w, http.StatusForbidden, "usage_view_disabled", "Self usage viewing is disabled by policy")
		return
	}
	q := r.URL.Query()
	filter := repository.LogFilter{
		Model:           q.Get("model"),
		Status:          q.Get("status"),
		IngressProtocol: q.Get("ingress_protocol"),
		Limit:           parseIntQuery(q.Get("limit"), 50),
		Offset:          parseIntQuery(q.Get("offset"), 0),
	}
	if rawKeyID := q.Get("api_key_id"); rawKeyID != "" {
		id, ok := parseUUID(rawKeyID)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		filter.APIKeyID = &id
	}
	if rawBYOK := strings.TrimSpace(q.Get("is_byok")); rawBYOK == "true" || rawBYOK == "false" {
		b := rawBYOK == "true"
		filter.IsBYOK = &b
	}
	if origin := strings.TrimSpace(q.Get("origin")); origin == "playground" || origin == "api_key" {
		noKey := origin == "playground"
		filter.NoAPIKey = &noKey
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

	items, total, err := h.logs.ListUserLogs(r.Context(), user.ID, filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":  items,
		"total": total,
	})
}

func userLogFilterFromQuery(q url.Values) (repository.LogFilter, bool) {
	filter := repository.LogFilter{
		Model:           q.Get("model"),
		Status:          q.Get("status"),
		IngressProtocol: q.Get("ingress_protocol"),
		Limit:           parseIntQuery(q.Get("limit"), 50),
		Offset:          parseIntQuery(q.Get("offset"), 0),
	}
	if rawKeyID := q.Get("api_key_id"); rawKeyID != "" {
		id, ok := parseUUID(rawKeyID)
		if !ok {
			return filter, false
		}
		filter.APIKeyID = &id
	}
	if rawBYOK := strings.TrimSpace(q.Get("is_byok")); rawBYOK == "true" || rawBYOK == "false" {
		b := rawBYOK == "true"
		filter.IsBYOK = &b
	}
	if origin := strings.TrimSpace(q.Get("origin")); origin == "playground" || origin == "api_key" {
		noKey := origin == "playground"
		filter.NoAPIKey = &noKey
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

func (h *MeHandlers) LogSessions(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfUsageAllowed {
		writeJSONError(w, http.StatusForbidden, "usage_view_disabled", "Self usage viewing is disabled by policy")
		return
	}
	filter, ok := userLogFilterFromQuery(r.URL.Query())
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	items, total, err := h.logs.ListUserSessions(r.Context(), user.ID, filter, filter.Limit, filter.Offset)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": items,
		"total":    total,
	})
}

func (h *MeHandlers) LogSessionDetail(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfUsageAllowed {
		writeJSONError(w, http.StatusForbidden, "usage_view_disabled", "Self usage viewing is disabled by policy")
		return
	}
	sessionID := strings.TrimSpace(chi.URLParam(r, "sessionId"))
	if sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "session_id is required")
		return
	}
	q := r.URL.Query()
	filter, ok := userLogFilterFromQuery(q)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	limit, offset := parseSessionDetailPage(q)
	filter.SessionID = sessionID
	filter.Limit = limit
	filter.Offset = offset
	items, total, err := h.logs.ListUserLogs(r.Context(), user.ID, filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	// Chronological order for transcript assembly.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}

	transcript := []logging.ConversationMessage{}
	if effLog.SelfViewAllowed && h.recorder != nil {
		for _, item := range items {
			if !item.BodyLogged || item.BodyExpired {
				continue
			}
			meta, merr := h.logs.GetUserLogForBody(r.Context(), item.ID, user.ID)
			if merr != nil || !meta.BodyLogged || meta.BodyObjectKey == "" {
				continue
			}
			payload, lerr := h.recorder.Load(r.Context(), meta.BodyObjectKey)
			if lerr != nil {
				continue
			}
			msgs := logging.ExtractConversationMessages(item.Ingress, payload.RequestBody, payload.ResponseBody, payload.CanonicalJSON)
			transcript = logging.MergeConversationTranscript(transcript, msgs)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":        sessionID,
		"logs":              items,
		"transcript":        transcript,
		"body_view_allowed": effLog.SelfViewAllowed,
		"has_more":          int64(offset+len(items)) < total,
		"total":             total,
		"limit":             limit,
		"offset":            offset,
	})
}

func (h *MeHandlers) LogBody(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfViewAllowed {
		writeJSONError(w, http.StatusForbidden, "body_view_disabled", "Self conversation body viewing is disabled by policy")
		return
	}
	logID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	meta, err := h.logs.GetUserLogForBody(r.Context(), logID, user.ID)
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
	logMeta, err := h.logs.GetUserLogByID(r.Context(), logID, user.ID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	// Never expose backend egress protocol or routing info to users.
	payload.EgressProtocol = ""
	writeJSON(w, http.StatusOK, map[string]any{"log": logMeta, "body": payload})
}

func (h *MeHandlers) SoftDeleteLog(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFromContext(r.Context())
	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	effLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	if !effLog.SelfDeleteAllowed {
		writeJSONError(w, http.StatusForbidden, "self_delete_disabled", "Self conversation deletion is disabled by policy")
		return
	}
	logID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	if err := h.logs.SoftDeleteUserLog(r.Context(), logID, user.ID); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &user.ID, "log.user_soft_delete", "request_log", logID.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func buildDisplaySettings(cfg domain.SystemSettings) map[string]any {
	rate := cfg.FixedExchangeRate
	if cfg.ExchangeRateMode == "auto" && cfg.AutoExchangeRate != "" &&
		strings.EqualFold(strings.TrimSpace(cfg.AutoExchangeRateCurrency), strings.TrimSpace(cfg.DisplayCurrency)) {
		rate = cfg.AutoExchangeRate
	}
	if cfg.DisplayCurrency == "USD" || rate == "" {
		rate = "1.0"
	}
	symbol := "$"
	if info, ok := billing.SupportedCurrencies[cfg.DisplayCurrency]; ok {
		symbol = info.Symbol
	}
	return map[string]any{
		"display_currency":        cfg.DisplayCurrency,
		"currency_symbol":         symbol,
		"exchange_rate_mode":      cfg.ExchangeRateMode,
		"effective_exchange_rate": rate,
		"timezone":                cfg.Timezone,
	}
}

const (
	sessionDetailDefaultLimit = 20
	sessionDetailMaxLimit     = 50
)

// parseSessionDetailPage normalizes session detail pagination params so the
// dialog can fetch conversation turns incrementally (newest page first).
func parseSessionDetailPage(q url.Values) (limit, offset int) {
	limit = parseIntQuery(q.Get("limit"), sessionDetailDefaultLimit)
	if limit <= 0 {
		limit = sessionDetailDefaultLimit
	}
	if limit > sessionDetailMaxLimit {
		limit = sessionDetailMaxLimit
	}
	offset = parseIntQuery(q.Get("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func parseIntQuery(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func parseTimeQuery(raw string) *time.Time {
	if raw == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return &t
	}
	return nil
}

var _ = uuid.Nil
