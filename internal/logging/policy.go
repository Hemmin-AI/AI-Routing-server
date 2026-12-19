package logging

import (
	"fmt"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func resolveOverride(override *bool, systemDefault bool) bool {
	if override != nil {
		return *override
	}
	return systemDefault
}

// Evaluate computes the effective conversation logging policy (①~⑥) for a user's policy group.
func Evaluate(cfg domain.SystemSettings, group domain.PolicyGroup, user domain.User) domain.EffectiveLoggingPolicy {
	force := resolveOverride(group.LogForceOverride, cfg.LogForceEnabled)
	userChoice := resolveOverride(group.LogUserChoiceOverride, cfg.LogUserOptInAllowed)
	selfView := resolveOverride(group.LogSelfViewOverride, cfg.LogSelfViewAllowed)
	selfDelete := resolveOverride(group.LogSelfDeleteOverride, cfg.LogSelfDeleteAllowed)
	selfUsage := resolveOverride(group.LogSelfUsageOverride, cfg.LogSelfUsageAllowed)

	shouldLog := false
	reason := "disabled"
	switch {
	case force:
		shouldLog = true
		reason = "forced"
	case !userChoice:
		shouldLog = false
		reason = "disabled"
	case user.DataSharingEnabled:
		shouldLog = true
		reason = "user_opt_in"
	default:
		shouldLog = false
		reason = "opt_out"
	}

	return domain.EffectiveLoggingPolicy{
		ForceLogging:       force,
		UserChoiceAllowed:  userChoice,
		DataSharingEnabled: user.DataSharingEnabled,
		ShouldLog:          shouldLog,
		Reason:             reason,
		SelfViewAllowed:    selfView,
		SelfDeleteAllowed:  selfDelete,
		SelfUsageAllowed:   selfUsage,
		RetentionDays:      cfg.LogRetentionDays,
		MaskingEnabled:     cfg.MaskingEnabled,
	}
}

// ConsentPolicySignature computes a deterministic fingerprint of material logging policy parameters
// (forced logging and retention period) for a policy group so web re-consent is triggered when they change.
func ConsentPolicySignature(cfg domain.SystemSettings, group domain.PolicyGroup) string {
	force := resolveOverride(group.LogForceOverride, cfg.LogForceEnabled)
	userChoice := resolveOverride(group.LogUserChoiceOverride, cfg.LogUserOptInAllowed)
	return fmt.Sprintf("force=%t|optin=%t|retention=%d", force, userChoice, cfg.LogRetentionDays)
}

// SystemLoggingSummary produces the live policy summary shown automatically in legal notices.
func SystemLoggingSummary(cfg domain.SystemSettings) domain.LoggingSummary {
	return domain.LoggingSummary{
		ForceLogging:      cfg.LogForceEnabled,
		UserChoiceAllowed: cfg.LogUserOptInAllowed,
		RetentionDays:     cfg.LogRetentionDays,
		MaskingEnabled:    cfg.MaskingEnabled,
		SoftDeleteNotice:  true,
	}
}
