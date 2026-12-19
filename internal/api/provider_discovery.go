package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/discovery"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/go-chi/chi/v5"
)

const maxImportModels = 500

func (h *AdminHandlers) decryptProviderCredentials(p domain.ProviderInstance) (routing.DecryptedCredentials, error) {
	var creds routing.DecryptedCredentials
	if p.EncryptedCredentials == "" {
		return creds, nil
	}
	if h.cipher == nil {
		return creds, errors.New("credential cipher is not configured")
	}
	raw, err := h.cipher.Decrypt(p.EncryptedCredentials)
	if err != nil {
		return creds, errors.New("failed to decrypt provider credentials")
	}
	if err := json.Unmarshal(raw, &creds); err != nil {
		return creds, errors.New("failed to decode provider credentials")
	}
	return creds, nil
}

// DiscoverProviderModels fetches the model list from the provider's upstream
// models endpoint using its stored credentials. It does not persist anything.
func (h *AdminHandlers) DiscoverProviderModels(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	p, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	creds, err := h.decryptProviderCredentials(p)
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
	models, err := client.ListModels(ctx, p, creds)
	if err != nil {
		var upstreamErr *discovery.UpstreamError
		if errors.As(err, &upstreamErr) {
			writeJSONError(w, http.StatusBadGateway, "provider_discovery_failed", upstreamErr.Message)
			return
		}
		writeJSONError(w, http.StatusBadGateway, "provider_discovery_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider_id": p.ID,
		"models":      models,
	})
}

type importProviderModelsRequest struct {
	Models              []importProviderModelItem `json:"models"`
	CreateVirtualModels bool                      `json:"create_virtual_models"`
}

type importProviderModelItem struct {
	UpstreamModelID           string   `json:"upstream_model_id"`
	DisplayName               string   `json:"display_name"`
	SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
	DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
}

// ImportProviderModels creates upstream models for a provider in bulk (skipping
// those that already exist) and optionally creates matching virtual models.
func (h *AdminHandlers) ImportProviderModels(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	id, ok := parseUUID(chi.URLParam(r, "id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "Provider not found")
		return
	}
	p, err := h.providers.GetProvider(r.Context(), id)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	var req importProviderModelsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if len(req.Models) == 0 {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "models is required")
		return
	}
	if len(req.Models) > maxImportModels {
		writeJSONError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("too many models (max %d)", maxImportModels))
		return
	}
	seen := make(map[string]struct{}, len(req.Models))
	items := make([]repository.UpstreamModelImportItem, 0, len(req.Models))
	for _, m := range req.Models {
		modelID := strings.TrimSpace(m.UpstreamModelID)
		if modelID == "" {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "upstream_model_id is required")
			return
		}
		if len(modelID) > 256 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "upstream_model_id is too long")
			return
		}
		if _, dup := seen[modelID]; dup {
			continue
		}
		seen[modelID] = struct{}{}
		efforts, defaultEffort := CleanReasoningCapabilities(m.SupportedReasoningEfforts, m.DefaultReasoningEffort)
		items = append(items, repository.UpstreamModelImportItem{
			UpstreamModelID:           modelID,
			DisplayName:               strings.TrimSpace(m.DisplayName),
			SupportedReasoningEfforts: efforts,
			DefaultReasoningEffort:    defaultEffort,
		})
	}
	if len(items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "models is required")
		return
	}
	res, err := h.providers.ImportUpstreamModels(r.Context(), p.ID, items, req.CreateVirtualModels)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "provider.models_import", "provider_instance", p.ID.String(), map[string]any{
		"provider_name":    p.Name,
		"requested":        len(items),
		"created_upstream": res.CreatedUpstream,
		"created_virtual":  res.CreatedVirtual,
		"skipped_upstream": res.SkippedUpstream,
		"skipped_virtual":  res.SkippedVirtual,
	})
	writeJSON(w, http.StatusOK, res)
}
