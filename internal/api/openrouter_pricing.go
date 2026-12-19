package api

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/openrouter"
)

// validateUpstreamPricing normalizes pricing tier input, converts legacy
// long-context fields into a tier when no tiers are supplied, and mirrors the
// first tier into the legacy fields for backward compatibility.
func validateUpstreamPricing(m *domain.UpstreamModel) error {
	if len(m.PricingTiers) == 0 && m.LongContextThresholdTokens > 0 {
		m.PricingTiers = []domain.PricingTier{{
			MinPromptTokens:      m.LongContextThresholdTokens + 1,
			InputNanoUSDPerMTok:  m.LongContextInputNanoUSDPerMTok,
			OutputNanoUSDPerMTok: m.LongContextOutputNanoUSDPerMTok,
		}}
	}
	seen := make(map[int64]struct{}, len(m.PricingTiers))
	tiers := make([]domain.PricingTier, 0, len(m.PricingTiers))
	for _, t := range m.PricingTiers {
		if t.MinPromptTokens <= 0 {
			return fmt.Errorf("pricing_tiers.min_prompt_tokens must be a positive integer")
		}
		if t.InputNanoUSDPerMTok < 0 || t.OutputNanoUSDPerMTok < 0 ||
			t.CacheReadNanoUSDPerMTok < 0 || t.CacheWriteNanoUSDPerMTok < 0 ||
			t.ReasoningNanoUSDPerMTok < 0 || t.EmbeddingNanoUSDPerMTok < 0 {
			return fmt.Errorf("pricing_tiers rates must be non-negative")
		}
		if _, dup := seen[t.MinPromptTokens]; dup {
			return fmt.Errorf("duplicate pricing tier threshold: %d", t.MinPromptTokens)
		}
		seen[t.MinPromptTokens] = struct{}{}
		tiers = append(tiers, t)
	}
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].MinPromptTokens < tiers[j].MinPromptTokens })
	m.PricingTiers = tiers
	if len(tiers) == 0 {
		m.LongContextThresholdTokens = 0
		m.LongContextInputNanoUSDPerMTok = 0
		m.LongContextOutputNanoUSDPerMTok = 0
	} else {
		first := tiers[0]
		m.LongContextThresholdTokens = first.MinPromptTokens
		m.LongContextInputNanoUSDPerMTok = first.InputNanoUSDPerMTok
		m.LongContextOutputNanoUSDPerMTok = first.OutputNanoUSDPerMTok
	}
	return nil
}

func (h *AdminHandlers) openRouterClient() *openrouter.Client {
	if h.openRouter != nil {
		return h.openRouter
	}
	return openrouter.NewClient()
}

// ListOpenRouterModels proxies the OpenRouter model catalogue with converted
// pricing and pricing tiers.
func (h *AdminHandlers) ListOpenRouterModels(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	models, err := h.openRouterClient().ListModels(r.Context(), refresh)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "openrouter_fetch_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

// ApplyOpenRouterPricing matches every upstream model against the OpenRouter
// catalogue and updates pricing (including pricing tiers) for matched models.
func (h *AdminHandlers) ApplyOpenRouterPricing(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	catalog, err := h.openRouterClient().ListModels(r.Context(), false)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "openrouter_fetch_failed", err.Error())
		return
	}
	items, err := h.providers.ListUpstreamModels(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}

	updates := make([]domain.UpstreamModel, 0, len(items))
	updatedNames := make([]string, 0, len(items))
	unmatched := make([]string, 0)
	ambiguous := make([]string, 0)
	for _, item := range items {
		best, cands := openrouter.FindBest(catalog, item.UpstreamModelID)
		if best == nil {
			label := item.UpstreamModelID
			if item.ProviderName != "" {
				label = item.ProviderName + " / " + item.UpstreamModelID
			}
			if len(cands) > 1 {
				ambiguous = append(ambiguous, label)
			} else {
				unmatched = append(unmatched, label)
			}
			continue
		}
		updated := item
		openrouter.ApplyPricing(&updated, *best)
		updates = append(updates, updated)
		updatedNames = append(updatedNames, item.UpstreamModelID)
	}
	if err := h.providers.UpdateUpstreamModelsPricing(r.Context(), updates); err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "upstream_models.openrouter_pricing", "upstream_model", "", map[string]any{
		"catalog_size":   len(catalog),
		"matched":        len(updates),
		"unmatched":      len(unmatched),
		"ambiguous":      len(ambiguous),
		"updated_models": updatedNames,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"catalog_size":     len(catalog),
		"matched":          len(updates),
		"unmatched":        len(unmatched),
		"ambiguous":        len(ambiguous),
		"updated_models":   updatedNames,
		"unmatched_models": unmatched,
		"ambiguous_models": ambiguous,
	})
}
