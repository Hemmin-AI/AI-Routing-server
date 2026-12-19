package api

import (
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

const maxPlaygroundBodyBytes = 1 << 20 // 1 MiB

type playgroundModelPricing struct {
	InputNanoUSDPerMTok      int64 `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok     int64 `json:"output_nano_usd_per_mtok"`
	CacheReadNanoUSDPerMTok  int64 `json:"cache_read_nano_usd_per_mtok"`
	CacheWriteNanoUSDPerMTok int64 `json:"cache_write_nano_usd_per_mtok"`
	ReasoningNanoUSDPerMTok  int64 `json:"reasoning_nano_usd_per_mtok"`
}

type playgroundModelItem struct {
	Name                      string                      `json:"name"`
	Description               string                      `json:"description,omitempty"`
	Targets                   []domain.VirtualModelTarget `json:"targets,omitempty"`
	SupportedReasoningEfforts []string                    `json:"supported_reasoning_efforts,omitempty"`
	DefaultReasoningEffort    string                      `json:"default_reasoning_effort,omitempty"`
	Pricing                   *playgroundModelPricing     `json:"pricing,omitempty"`
}

// PlaygroundModels lists enabled virtual models allowed for the current user's
// policy group. Routing target details are only included for users who can
// manage models (admin.models).
func (h *MeHandlers) PlaygroundModels(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok || user.PolicyGroup == nil {
		writeJSONError(w, http.StatusForbidden, "permission_error", "User has no policy group")
		return
	}
	vms, err := h.providers.ListAllowedVirtualModelsForGroup(r.Context(), *user.PolicyGroup)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	includeTargets := domain.HasPermission(user.PolicyGroup.Permissions, domain.PermAdminModels)
	upstreams, _ := h.providers.ListUpstreamModels(r.Context())
	upstreamByID := make(map[uuid.UUID]domain.UpstreamModel, len(upstreams))
	for _, u := range upstreams {
		upstreamByID[u.ID] = u
	}
	providers, _ := h.providers.ListProviders(r.Context())
	providerByID := make(map[uuid.UUID]domain.ProviderInstance, len(providers))
	for _, pi := range providers {
		providerByID[pi.ID] = pi
	}
	items := make([]playgroundModelItem, 0, len(vms))
	for _, vm := range vms {
		item := playgroundModelItem{Name: vm.Name, Description: vm.Description}
		if includeTargets {
			item.Targets = vm.Targets
		}
		seenEfforts := map[string]struct{}{}
		var efforts []string
		defaultEffort := ""
		for _, target := range vm.Targets {
			if !target.Enabled {
				continue
			}
			up, ok := upstreamByID[target.UpstreamModelID]
			if !ok || !up.Enabled {
				continue
			}
			pi, ok := providerByID[up.ProviderInstanceID]
			if !ok || !pi.Enabled {
				continue
			}
			if item.Pricing == nil {
				item.Pricing = &playgroundModelPricing{
					InputNanoUSDPerMTok:      up.InputNanoUSDPerMTok,
					OutputNanoUSDPerMTok:     up.OutputNanoUSDPerMTok,
					CacheReadNanoUSDPerMTok:  up.CacheReadNanoUSDPerMTok,
					CacheWriteNanoUSDPerMTok: up.CacheWriteNanoUSDPerMTok,
					ReasoningNanoUSDPerMTok:  up.ReasoningNanoUSDPerMTok,
				}
			}
			for _, e := range up.SupportedReasoningEfforts {
				e = strings.ToLower(strings.TrimSpace(e))
				if e == "" {
					continue
				}
				if _, dup := seenEfforts[e]; dup {
					continue
				}
				seenEfforts[e] = struct{}{}
				efforts = append(efforts, e)
			}
			if defaultEffort == "" && up.DefaultReasoningEffort != "" {
				defaultEffort = up.DefaultReasoningEffort
			}
		}
		efforts = domain.SortReasoningEfforts(efforts)
		if defaultEffort != "" && len(efforts) > 0 && !slices.Contains(efforts, defaultEffort) {
			defaultEffort = ""
		}
		item.SupportedReasoningEfforts = efforts
		item.DefaultReasoningEffort = defaultEffort
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": items})
}

// PlaygroundChat proxies a session-based playground chat request to the gateway
// pipeline. The caller must hold the self.playground permission; quota, allowed
// models, RPM limits, and request logging follow normal gateway rules.
func (h *MeHandlers) PlaygroundChat(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	if h.gateway == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "playground_unavailable", "Model playground is not available")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPlaygroundBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "read_error", "Failed to read request body")
		return
	}
	if len(body) > maxPlaygroundBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Playground request body exceeds 1 MiB limit")
		return
	}
	h.gateway.PlaygroundChat(w, r, user, body)
}
