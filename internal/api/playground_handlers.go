package api

import (
	"io"
	"net/http"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

const maxPlaygroundBodyBytes = 1 << 20 // 1 MiB

type playgroundModelItem struct {
	Name        string                      `json:"name"`
	Description string                      `json:"description,omitempty"`
	Targets     []domain.VirtualModelTarget `json:"targets,omitempty"`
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
	items := make([]playgroundModelItem, 0, len(vms))
	for _, vm := range vms {
		item := playgroundModelItem{Name: vm.Name, Description: vm.Description}
		if includeTargets {
			item.Targets = vm.Targets
		}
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
