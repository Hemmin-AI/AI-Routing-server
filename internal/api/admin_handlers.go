package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type AdminHandlers struct {
	settings  *repository.SettingsRepo
	providers *repository.ProviderRepo
	groups    *repository.PolicyGroupRepo
	users     *repository.UserRepo
	keys      *repository.APIKeyRepo
	billing   *billing.Service
	billRepo  *repository.BillingRepo
	logs      *repository.LogRepo
	refresher *billing.ExchangeRateRefresher
	cipher    storage.KeyCipher
	legal     *repository.LegalRepo
	recorder  *logging.Recorder
	retention *logging.RetentionWorker
}

func (h *AdminHandlers) WithPhase2(legalRepo *repository.LegalRepo, recorder *logging.Recorder, retention *logging.RetentionWorker) *AdminHandlers {
	h.legal = legalRepo
	h.recorder = recorder
	h.retention = retention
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
	return &AdminHandlers{
		settings:  settings,
		providers: providers,
		groups:    groups,
		users:     users,
		keys:      keys,
		billing:   billingSvc,
		billRepo:  billRepo,
		logs:      logs,
		refresher: refresher,
		cipher:    cipher,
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
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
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

	if err := h.settings.SetMany(r.Context(), updates); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "settings.update", "system_settings", "global", updates)

	cfg, err := h.settings.GetTyped(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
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

func (h *AdminHandlers) ListProviders(w http.ResponseWriter, r *http.Request) {
	items, err := h.providers.ListProviders(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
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
	if req.Credentials != nil && req.AuthType != domain.AuthTypeNone {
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
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.create", "provider_instance", created.ID.String(), map[string]any{"name": created.Name, "adapter_type": created.AdapterType})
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
	} else if req.Credentials != nil && (req.Credentials.APIKey != "" || req.Credentials.HeaderValue != "" || len(req.Credentials.Extra) > 0) {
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
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.update", "provider_instance", updated.ID.String(), map[string]any{"name": updated.Name, "replace_credentials": replaceCreds})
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
	u, err := url.Parse(strings.TrimSpace(req.BaseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("base_url must be a valid http/https URL")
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

// Policy Groups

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
	if err := validatePolicyGroup(g, actor.PolicyGroup.Permissions); err != nil {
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
	if err := validatePolicyGroup(g, actor.PolicyGroup.Permissions); err != nil {
		mapDomainError(w, err)
		return
	}
	updated, err := h.groups.Update(r.Context(), g)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "policy_group.update", "policy_group", updated.ID.String(), map[string]any{
		"name":        updated.Name,
		"quota_mode":  updated.QuotaMode,
		"quota_limit": updated.QuotaLimit,
		"reset_cycle": updated.ResetCycle,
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
	if err := h.groups.Delete(r.Context(), id); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "policy_group.delete", "policy_group", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func validatePolicyGroup(g domain.PolicyGroup, callerPerms []string) error {
	if strings.TrimSpace(g.Name) == "" {
		return fmt.Errorf("%w: group name is required", domain.ErrValidation)
	}
	if g.QuotaLimit < 0 || g.RPMLimit < 0 || g.TPMLimit < 0 {
		return fmt.Errorf("%w: limits cannot be negative", domain.ErrValidation)
	}
	for _, p := range g.Permissions {
		if !domain.HasPermission(callerPerms, p) {
			return fmt.Errorf("%w: %s", domain.ErrPrivilegeEscalation, p)
		}
	}
	return nil
}

// Users & Balances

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

func (h *AdminHandlers) TopUpUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "User not found")
		return
	}
	var req struct {
		DeltaTokens  int64  `json:"delta_tokens"`
		DeltaNanoUSD int64  `json:"delta_nano_usd"`
		Memo         string `json:"memo"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	bal, err := h.billing.TopUpUser(r.Context(), actor.ID, id, req.DeltaTokens, req.DeltaNanoUSD, req.Memo)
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
	keyID, ok := parseUUID(chi.URLParam(r, "keyId"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Key not found")
		return
	}
	if err := h.keys.RevokeByAdmin(r.Context(), keyID); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "api_key.admin_revoke", "api_key", keyID.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Usage, Logs & Audit

func (h *AdminHandlers) UsageSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := h.logs.GetUsageSummary(r.Context(), nil, nil, nil)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	cfg, _ := h.settings.GetTyped(r.Context())
	users, _ := h.users.List(r.Context())
	providers, _ := h.providers.ListProviders(r.Context())
	upstreams, _ := h.providers.ListUpstreamModels(r.Context())
	vms, _ := h.providers.ListVirtualModels(r.Context())
	defaultGroupQuotaMode := "tokens"
	var defaultGroupQuotaLimit int64
	if defGroup, err := h.groups.GetBySlug(r.Context(), "user"); err == nil {
		defaultGroupQuotaMode = defGroup.QuotaMode
		defaultGroupQuotaLimit = defGroup.QuotaLimit
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary":                        summary,
		"user_count":                     len(users),
		"provider_count":                 len(providers),
		"upstream_model_count":           len(upstreams),
		"virtual_model_count":            len(vms),
		"default_user_group_quota_mode":  defaultGroupQuotaMode,
		"default_user_group_quota_limit": defaultGroupQuotaLimit,
		"display":                        buildDisplaySettings(cfg),
	})
}

func (h *AdminHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := repository.LogFilter{
		Model:  q.Get("model"),
		Status: q.Get("status"),
		Limit:  parseIntQuery(q.Get("limit"), 50),
		Offset: parseIntQuery(q.Get("offset"), 0),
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
	if from := parseTimeQuery(q.Get("from")); from != nil {
		filter.From = from
	}
	if to := parseTimeQuery(q.Get("to")); to != nil {
		filter.To = to
	}

	items, total, err := h.logs.ListAdminLogs(r.Context(), filter)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":  items,
		"total": total,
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
	logID, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Log not found")
		return
	}
	meta, err := h.logs.GetAdminLogByID(r.Context(), logID)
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
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"log":  meta,
		"body": payload,
	})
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

var _ = time.Now
