package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
	"github.com/google/uuid"
)

type updateSettingsResponse struct {
	Enabled            bool   `json:"enabled"`
	IntervalHours      int    `json:"interval_hours"`
	Channel            string `json:"channel"`
	NotifyWebhookURL   string `json:"notify_webhook_url"`
	NotifyEmailEnabled bool   `json:"notify_email_enabled"`
	AutoApplyEnabled   bool   `json:"auto_apply_enabled"`
	AutoApplyTime      string `json:"auto_apply_time"`
}

type systemUpdateResponse struct {
	Version  version.Info           `json:"version"`
	Update   updatecheck.Status     `json:"update"`
	Updater  updater.Availability   `json:"updater"`
	Settings updateSettingsResponse `json:"settings"`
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
		Version:  version.Current(),
		Update:   updateStatus,
		Updater:  avail,
		Settings: h.buildUpdateSettings(r.Context(), updateStatus),
	}
}

func (h *AdminHandlers) buildUpdateSettings(ctx context.Context, status updatecheck.Status) updateSettingsResponse {
	intervalHours := int(status.IntervalSeconds / 3600)
	if intervalHours < 1 {
		intervalHours = 24
	}
	channel := status.Channel
	if channel == "" {
		channel = "stable"
	}
	out := updateSettingsResponse{
		Enabled:       status.Enabled,
		IntervalHours: intervalHours,
		Channel:       channel,
		AutoApplyTime: "03:00",
	}
	if h.settings != nil {
		if sys, err := h.settings.GetTyped(ctx); err == nil {
			out.Enabled = sys.UpdateCheckEnabled
			out.IntervalHours = sys.UpdateCheckIntervalHours
			out.Channel = sys.UpdateChannel
			out.NotifyWebhookURL = sys.UpdateNotifyWebhookURL
			out.NotifyEmailEnabled = sys.UpdateNotifyEmailEnabled
			out.AutoApplyEnabled = sys.UpdateAutoApplyEnabled
			out.AutoApplyTime = sys.UpdateAutoApplyTime
		}
	}
	return out
}

// GetSystemUpdate returns build metadata, the cached release check, and updater availability.
func (h *AdminHandlers) GetSystemUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.systemUpdateResponse(r))
}

func updateWebhookPolicy() *netguard.Policy {
	raw := strings.TrimSpace(os.Getenv("UPDATE_WEBHOOK_ALLOWED_PRIVATE_CIDRS"))
	if raw == "" {
		return netguard.DefaultPolicy()
	}
	return netguard.NewPolicy(strings.Split(raw, ","))
}

// UpdateSystemUpdateSettings persists update checker settings and applies them live.
func (h *AdminHandlers) UpdateSystemUpdateSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	var req struct {
		Enabled            *bool   `json:"enabled"`
		IntervalHours      *int    `json:"interval_hours"`
		Channel            *string `json:"channel"`
		BackupKeep         *int    `json:"backup_keep"`
		NotifyWebhookURL   *string `json:"notify_webhook_url"`
		NotifyEmailEnabled *bool   `json:"notify_email_enabled"`
		AutoApplyEnabled   *bool   `json:"auto_apply_enabled"`
		AutoApplyTime      *string `json:"auto_apply_time"`
		Password           string  `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	updates := map[string]any{}
	if req.Enabled != nil {
		updates["update_check_enabled"] = *req.Enabled
	}
	if req.IntervalHours != nil {
		if *req.IntervalHours < 1 || *req.IntervalHours > 168 {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "interval_hours must be between 1 and 168")
			return
		}
		updates["update_check_interval_hours"] = *req.IntervalHours
	}
	if req.Channel != nil {
		channel := strings.ToLower(strings.TrimSpace(*req.Channel))
		if channel != "stable" && channel != "beta" {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "channel must be 'stable' or 'beta'")
			return
		}
		updates["update_channel"] = channel
	}
	if req.NotifyWebhookURL != nil {
		webhook := strings.TrimSpace(*req.NotifyWebhookURL)
		if webhook != "" {
			parsed, err := url.Parse(webhook)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				writeJSONError(w, http.StatusBadRequest, "validation_error", "notify_webhook_url must be an http(s) URL")
				return
			}
			if verr := updateWebhookPolicy().ValidateURL(webhook); verr != nil {
				writeJSONError(w, http.StatusBadRequest, "validation_error", "notify_webhook_url rejected: "+verr.Error())
				return
			}
		}
		updates["update_notify_webhook_url"] = webhook
	}
	autoApplyFieldTouched := req.AutoApplyEnabled != nil || req.AutoApplyTime != nil
	if autoApplyFieldTouched {
		if !ok || actor.PolicyGroup == nil || !domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminUpdate) {
			writeJSONError(w, http.StatusForbidden, "forbidden", "admin.update permission is required to change auto-apply settings")
			return
		}
		currentCfg, _ := h.settings.GetTyped(r.Context())
		nextEnabled := currentCfg.UpdateAutoApplyEnabled
		if req.AutoApplyEnabled != nil {
			nextEnabled = *req.AutoApplyEnabled
		}
		needsPassword := (req.AutoApplyEnabled != nil && *req.AutoApplyEnabled) ||
			(req.AutoApplyTime != nil && nextEnabled) ||
			(req.Channel != nil && (currentCfg.UpdateAutoApplyEnabled || nextEnabled))
		if needsPassword && !h.verifyActorPassword(r.Context(), actor, req.Password) {
			writeJSONError(w, http.StatusForbidden, "reauth_failed", "Password confirmation failed")
			return
		}
	} else if req.Channel != nil && ok && actor.PolicyGroup != nil {
		if currentCfg, cerr := h.settings.GetTyped(r.Context()); cerr == nil && currentCfg.UpdateAutoApplyEnabled &&
			!domain.HasPermission(actor.PolicyGroup.Permissions, domain.PermAdminUpdate) {
			writeJSONError(w, http.StatusForbidden, "forbidden", "admin.update permission is required to change the channel while auto-apply is enabled")
			return
		}
	}
	if req.NotifyEmailEnabled != nil {
		updates["update_notify_email_enabled"] = *req.NotifyEmailEnabled
	}
	if req.AutoApplyEnabled != nil {
		updates["update_auto_apply_enabled"] = *req.AutoApplyEnabled
	}
	if req.AutoApplyTime != nil {
		autoTime := strings.TrimSpace(*req.AutoApplyTime)
		if !autoApplyTimePattern.MatchString(autoTime) {
			writeJSONError(w, http.StatusBadRequest, "validation_error", "auto_apply_time must be HH:MM in UTC")
			return
		}
		updates["update_auto_apply_time"] = autoTime
	}
	if req.BackupKeep != nil && (*req.BackupKeep < 1 || *req.BackupKeep > 50) {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "backup_keep must be between 1 and 50")
		return
	}
	if len(updates) == 0 && req.BackupKeep == nil {
		writeJSONError(w, http.StatusBadRequest, "validation_error", "no update settings provided")
		return
	}
	if req.BackupKeep != nil {
		if h.updater == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Local updater service is not configured")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_, err := h.updater.SetBackupKeep(ctx, *req.BackupKeep)
		cancel()
		if err != nil {
			if errors.Is(err, updater.ErrUnavailable) {
				writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Local updater service is not reachable on this deployment")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "update_settings_failed", err.Error())
			return
		}
	}
	if h.settings != nil {
		if err := h.settings.SetMany(r.Context(), updates); err != nil {
			mapDomainError(w, err)
			return
		}
	}
	if h.updateCheck != nil {
		current := h.updateCheck.Status()
		enabled := current.Enabled
		interval := time.Duration(current.IntervalSeconds) * time.Second
		channel := current.Channel
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if req.IntervalHours != nil {
			interval = time.Duration(*req.IntervalHours) * time.Hour
		}
		if req.Channel != nil {
			channel = strings.ToLower(strings.TrimSpace(*req.Channel))
		}
		h.updateCheck.Configure(enabled, interval, channel)
	}
	if ok && h.logs != nil {
		details := map[string]any{}
		for k, v := range updates {
			if k == "update_notify_webhook_url" {
				// Do not persist the full webhook URL (may contain tokens) in audit logs.
				details["update_notify_webhook_changed"] = true
				continue
			}
			details[k] = v
		}
		if req.BackupKeep != nil {
			details["backup_keep"] = *req.BackupKeep
		}
		_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "system.update_settings", "system_settings", "updater", details)
	}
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

var autoApplyTimePattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

const (
	maxReauthFailures = 5
	reauthLockout     = 15 * time.Minute
)

func (h *AdminHandlers) verifyActorPassword(ctx context.Context, actor domain.User, password string) bool {
	if h.users == nil {
		return false
	}
	now := time.Now()
	h.reauthMu.Lock()
	if st, exists := h.reauthFailed[actor.ID]; exists && now.Before(st.lockedUntil) {
		h.reauthMu.Unlock()
		return false
	}
	h.reauthMu.Unlock()

	valid := false
	if strings.TrimSpace(password) != "" {
		if fresh, err := h.users.GetWithGroupByID(ctx, actor.ID); err == nil {
			if ok, verr := crypto.VerifyPassword(password, fresh.PasswordHash); verr == nil && ok {
				valid = true
			}
		}
	}

	h.reauthMu.Lock()
	defer h.reauthMu.Unlock()
	if h.reauthFailed == nil {
		h.reauthFailed = map[uuid.UUID]reauthAttempt{}
	}
	if valid {
		delete(h.reauthFailed, actor.ID)
		return true
	}
	st := h.reauthFailed[actor.ID]
	st.failures++
	if st.failures >= maxReauthFailures {
		st.lockedUntil = now.Add(reauthLockout)
		st.failures = 0
	}
	h.reauthFailed[actor.ID] = st
	return false
}

// ApplySystemUpdate asks the local root updater to install a target release.
func (h *AdminHandlers) ApplySystemUpdate(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	var req struct {
		Version  string `json:"version"`
		Confirm  bool   `json:"confirm"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if !req.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirmation_required", "Set confirm=true after reviewing the update and backup notice")
		return
	}
	if !ok || !h.verifyActorPassword(r.Context(), actor, req.Password) {
		writeJSONError(w, http.StatusForbidden, "reauth_failed", "Password confirmation failed")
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
	writeJSON(w, http.StatusAccepted, h.systemUpdateResponseWithState(r.Context(), updater.Availability{Available: true, State: st}))
}

// RollbackSystemUpdate asks the local updater to restore the previous binary.
func (h *AdminHandlers) RollbackSystemUpdate(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	var req struct {
		Confirm  bool   `json:"confirm"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload")
		return
	}
	if !req.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirmation_required", "Set confirm=true to roll back the server binary")
		return
	}
	if !ok || !h.verifyActorPassword(r.Context(), actor, req.Password) {
		writeJSONError(w, http.StatusForbidden, "reauth_failed", "Password confirmation failed")
		return
	}
	if h.updater == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Updater is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	st, err := h.updater.Rollback(ctx)
	if err != nil {
		if errors.Is(err, updater.ErrUnavailable) {
			writeJSONError(w, http.StatusServiceUnavailable, "updater_unavailable", "Local updater service is not reachable on this deployment")
			return
		}
		if errors.Is(err, updater.ErrBusy) {
			writeJSONError(w, http.StatusConflict, "update_in_progress", "An update or rollback is already in progress")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "rollback_failed", err.Error())
		return
	}
	if ok && h.logs != nil {
		_ = h.logs.InsertAuditLog(r.Context(), &actor.ID, "system.update.rollback", "updater", "manual", map[string]any{
			"current_version": version.Version,
		})
	}
	writeJSON(w, http.StatusAccepted, h.systemUpdateResponseWithState(r.Context(), updater.Availability{Available: true, State: st}))
}

func (h *AdminHandlers) updateCheckStatus() updatecheck.Status {
	if h.updateCheck == nil {
		return updatecheck.Status{Enabled: false, CurrentVersion: version.Version}
	}
	return h.updateCheck.Status()
}

func (h *AdminHandlers) systemUpdateResponseWithState(ctx context.Context, avail updater.Availability) systemUpdateResponse {
	updateStatus := h.updateCheckStatus()
	return systemUpdateResponse{
		Version:  version.Current(),
		Update:   updateStatus,
		Updater:  avail,
		Settings: h.buildUpdateSettings(ctx, updateStatus),
	}
}
