package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
)

type systemUpdateResponse struct {
	Version version.Info         `json:"version"`
	Update  updatecheck.Status   `json:"update"`
	Updater updater.Availability `json:"updater"`
}

func (h *AdminHandlers) systemUpdateResponse(r *http.Request) systemUpdateResponse {
	updateStatus := updatecheck.Status{Enabled: false, CurrentVersion: version.Version}
	if h.updateCheck != nil {
		updateStatus = h.updateCheck.Status()
	}
	var avail updater.Availability
	if h.updater != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		avail = h.updater.Availability(ctx)
	} else {
		avail = updater.Availability{
			Available: false,
			Error:     "updater client is not configured",
			State:     updater.State{State: updater.StateIdle},
		}
	}
	return systemUpdateResponse{
		Version: version.Current(),
		Update:  updateStatus,
		Updater: avail,
	}
}

// GetSystemUpdate returns build metadata, the cached release check, and updater availability.
func (h *AdminHandlers) GetSystemUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.systemUpdateResponse(r))
}

// CheckSystemUpdate triggers an immediate GitHub Releases check.
func (h *AdminHandlers) CheckSystemUpdate(w http.ResponseWriter, r *http.Request) {
	if h.updateCheck == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "update_check_unavailable", "Update checker is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	_, _ = h.updateCheck.CheckNow(ctx)
	writeJSON(w, http.StatusOK, h.systemUpdateResponse(r))
}

// ApplySystemUpdate asks the local root updater to install a target release.
func (h *AdminHandlers) ApplySystemUpdate(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	var req struct {
		Version string `json:"version"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if !req.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirmation_required", "Set confirm=true after reviewing the update and backup notice")
		return
	}
	target := strings.TrimSpace(req.Version)
	if target == "" && h.updateCheck != nil {
		target = strings.TrimSpace(h.updateCheck.Status().LatestVersion)
	}
	if target == "" {
		target = "latest"
	}
	if h.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Updater is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	st, err := h.updater.Trigger(ctx, target)
	if err != nil {
		if errors.Is(err, updater.ErrUnavailable) {
			writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Local updater service is not reachable on this deployment")
			return
		}
		if errors.Is(err, updater.ErrBusy) {
			writeJSONError(w, http.StatusConflict, "update_in_progress", "An update is already in progress")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "update_failed", err.Error())
		return
	}
	if ok && h.logs != nil {
		_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "system.update.apply", "updater", target, map[string]any{
			"target_version":  target,
			"current_version": version.Version,
		})
	}
	writeJSON(w, http.StatusAccepted, systemUpdateResponse{
		Version: version.Current(),
		Update:  h.updateCheckStatus(),
		Updater: updater.Availability{Available: true, State: st},
	})
}

func (h *AdminHandlers) updateCheckStatus() updatecheck.Status {
	if h.updateCheck == nil {
		return updatecheck.Status{Enabled: false, CurrentVersion: version.Version}
	}
	return h.updateCheck.Status()
}
