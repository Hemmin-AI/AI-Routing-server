package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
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
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": sess.CSRFToken,
		"display":    buildDisplaySettings(cfg),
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
		SubLimitMode  string `json:"sub_limit_mode"`
		SubLimitValue int64  `json:"sub_limit_value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}
	key, rawKey, err := h.authSvc.CreateAPIKey(r.Context(), user.ID, req.Name, req.SubLimitMode, req.SubLimitValue)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":     key,
		"raw_key": rawKey,
	})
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
