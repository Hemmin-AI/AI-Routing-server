package api

import (
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

const maxPlaygroundBodyBytes = 1 << 20 // 1 MiB

type playgroundModelItem struct {
	Name                      string                      `json:"name"`
	Description               string                      `json:"description,omitempty"`
	Targets                   []domain.VirtualModelTarget `json:"targets,omitempty"`
	SupportedReasoningEfforts []string                    `json:"supported_reasoning_efforts,omitempty"`
	DefaultReasoningEffort    string                      `json:"default_reasoning_effort,omitempty"`
}

var reasoningEffortRank = map[string]int{
	"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

func sortReasoningEfforts(efforts []string) []string {
	out := append([]string(nil), efforts...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := reasoningEffortRank[out[i]]
		rj, jok := reasoningEffortRank[out[j]]
		if iok && jok {
			return ri < rj
		}
		if iok != jok {
			return iok
		}
		return out[i] < out[j]
	})
	return out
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
			if !ok {
				continue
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
		efforts = sortReasoningEfforts(efforts)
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
