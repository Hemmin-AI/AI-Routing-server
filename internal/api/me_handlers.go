package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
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
}

func (h *MeHandlers) WithPhase2(users *repository.UserRepo, legalRepo *repository.LegalRepo, recorder *logging.Recorder) *MeHandlers {
	h.users = users
	h.legal = legalRepo
	h.recorder = recorder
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

	writeJSON(w, http.StatusOK, map[string]any{
		"user":              user,
		"csrf_token":        sess.CSRFToken,
		"display":           buildDisplaySettings(cfg),
		"effective_logging": effLog,
		"legal_consent":     consentStatus,
	})
}

func (h *MeHandlers) computeLegalConsentStatus(ctx context.Context, cfg domain.SystemSettings, user domain.User) domain.LegalConsentStatus {
	st := domain.LegalConsentStatus{
		LegalEnabled:     cfg.LegalEnabled,
		PendingDocuments: []domain.LegalDocument{},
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
		Locale              string      `json:"locale"`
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
	var reqDocs []domain.LegalDocument
	for _, d := range activeDocs {
		if d.IsRequired {
			reqDocs = append(reqDocs, d)
			if _, ok := acceptedSet[d.ID]; !ok {
				writeJSONError(w, http.StatusBadRequest, "validation_error", "All required legal documents must be accepted")
				return
			}
		}
	}
	sig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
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
		SubLimitMode  string `json:"sub_limit_mode"`
		SubLimitValue int64  `json:"sub_limit_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	key, rawKey, err := h.authSvc.CreateAPIKeyWithOptions(r.Context(), user.ID, req.Name, req.ForcedModel, req.SubLimitMode, req.SubLimitValue)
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
		SubLimitMode  string `json:"sub_limit_mode"`
		SubLimitValue int64  `json:"sub_limit_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	updated, err := h.authSvc.UpdateAPIKeyOptions(r.Context(), keyID, user.ID, req.ForcedModel, req.SubLimitMode, req.SubLimitValue)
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
	allowedModels, err := h.providers.ListAllowedVirtualModelsForGroup(r.Context(), *user.PolicyGroup)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	modelNames := make([]string, 0, len(allowedModels))
	for _, m := range allowedModels {
		modelNames = append(modelNames, m.Name)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"policy_group":           user.PolicyGroup,
		"period_start":           periodStart,
		"period_end":             periodEnd,
		"period_used_tokens":     periodUsage.UsedTokens,
		"period_used_nano_usd":   periodUsage.UsedNanoUSD,
		"period_reserved_tokens": periodUsage.ReservedTokens,
		"period_reserved_usd":    periodUsage.ReservedNanoUSD,
		"topup_tokens":           bal.TopupTokens,
		"topup_nano_usd":         bal.TopupNanoUSD,
		"ledger":                 ledger,
		"allowed_models":         modelNames,
		"display":                buildDisplaySettings(cfg),
	})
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
		Model:  q.Get("model"),
		Status: q.Get("status"),
		Limit:  parseIntQuery(q.Get("limit"), 50),
		Offset: parseIntQuery(q.Get("offset"), 0),
	}
	if rawKeyID := q.Get("api_key_id"); rawKeyID != "" {
		id, ok := parseUUID(rawKeyID)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		filter.APIKeyID = &id
	}
	if from := parseTimeQuery(q.Get("from")); from != nil {
		filter.From = from
	}
	if to := parseTimeQuery(q.Get("to")); to != nil {
		filter.To = to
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
	// Never expose backend egress protocol or routing info to users.
	payload.EgressProtocol = ""
	writeJSON(w, http.StatusOK, map[string]any{"body": payload})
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
	if cfg.ExchangeRateMode == "auto" && cfg.AutoExchangeRate != "" {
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
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	return &t
}

var _ = uuid.Nil
