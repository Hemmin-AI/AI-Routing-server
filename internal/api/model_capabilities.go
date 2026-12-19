package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/discovery"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/go-chi/chi/v5"
)

const maxReasoningEfforts = 16

// CleanReasoningCapabilities lowercases, trims, and de-duplicates effort
// values. A default effort is kept only when it is one of the supported values
// (or when no explicit list was provided).
func CleanReasoningCapabilities(in []string, defaultEffort string) ([]string, string) {
	efforts := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		e := strings.ToLower(strings.TrimSpace(raw))
		if e == "" || len(e) > 32 {
			continue
		}
		if _, dup := seen[e]; dup {
			continue
		}
		if len(efforts) >= maxReasoningEfforts {
			break
		}
		seen[e] = struct{}{}
		efforts = append(efforts, e)
	}
	def := strings.ToLower(strings.TrimSpace(defaultEffort))
	if len(def) > 32 {
		def = ""
	}
	if def != "" && len(efforts) > 0 && !slices.Contains(efforts, def) {
		def = ""
	}
	return efforts, def
}

func normalizeUpstreamReasoningEfforts(m *domain.UpstreamModel) error {
	efforts, def := CleanReasoningCapabilities(m.SupportedReasoningEfforts, m.DefaultReasoningEffort)
	rawDefault := strings.ToLower(strings.TrimSpace(m.DefaultReasoningEffort))
	if rawDefault != "" && len(efforts) > 0 && !slices.Contains(efforts, rawDefault) {
		return fmt.Errorf("default_reasoning_effort %q must be one of supported_reasoning_efforts", rawDefault)
	}
	if rawDefault != "" && len(rawDefault) > 32 {
		return fmt.Errorf("default_reasoning_effort is too long")
	}
	if len(m.SupportedReasoningEfforts) > maxReasoningEfforts {
		// Count non-empty, unique values after cleaning to avoid rejecting harmless duplicates.
		unique := 0
		seen := map[string]struct{}{}
		for _, raw := range m.SupportedReasoningEfforts {
			e := strings.ToLower(strings.TrimSpace(raw))
			if e == "" || len(e) > 32 {
				continue
			}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			unique++
		}
		if unique > maxReasoningEfforts {
			return fmt.Errorf("too many supported_reasoning_efforts (max %d)", maxReasoningEfforts)
		}
	}
	m.SupportedReasoningEfforts = efforts
	m.DefaultReasoningEffort = def
	return nil
}

// RefreshUpstreamModelCapabilities queries the provider's models API for the
// upstream model and updates its reasoning effort metadata when available.
func (h *AdminHandlers) RefreshUpstreamModelCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Upstream model not found")
		return
	}
	model, err := h.providers.GetUpstreamModel(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	provider, err := h.providers.GetProvider(r.Context(), model.ProviderInstanceID)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	creds, err := h.decryptProviderCredentials(provider)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "credentials_unavailable", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	client := h.discovery
	if client == nil {
		client = discovery.NewClient()
	}
	found, exists, metadataFound, err := client.LookupModelCapabilities(ctx, provider, creds, model.UpstreamModelID)
	if err != nil {
		var upstreamErr *discovery.UpstreamError
		if errors.As(err, &upstreamErr) {
			writeJSONError(w, http.StatusBadGateway, "provider_discovery_failed", upstreamErr.Message)
			return
		}
		writeJSONError(w, http.StatusBadGateway, "provider_discovery_failed", err.Error())
		return
	}
	if !exists {
		writeJSONError(w, http.StatusNotFound, "model_not_found_in_provider", "Model was not found in the provider model list")
		return
	}
	if !metadataFound {
		writeJSON(w, http.StatusOK, map[string]any{"model": model, "metadata_found": false})
		return
	}
	efforts, defaultEffort := CleanReasoningCapabilities(found.SupportedReasoningEfforts, found.DefaultReasoningEffort)
	updated, err := h.providers.UpdateUpstreamModelCapabilities(r.Context(), model.ID, efforts, defaultEffort)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": updated, "metadata_found": true})
}
