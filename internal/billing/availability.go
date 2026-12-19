package billing

import "github.com/Hemmin-AI/AI-Routing-server/internal/domain"

// UsageAvailability summarizes whether a user can currently invoke models based
// on their policy group default quota and personal top-up balances. Top-up
// balances are intentionally treated as usable regardless of unit because the
// reservation path supports cross-unit coverage (tokens <-> USD).
type UsageAvailability struct {
	QuotaState                 string `json:"quota_state"`
	HasAvailableQuotaOrBalance bool   `json:"has_available_quota_or_balance"`
	HasTopupBalance            bool   `json:"has_topup_balance"`
}

func ComputeUsageAvailability(group domain.PolicyGroup, usage domain.QuotaUsagePeriod, bal domain.UserBalance) UsageAvailability {
	availTopupTokens := bal.TopupTokens - bal.ReservedTopupTokens
	if availTopupTokens < 0 {
		availTopupTokens = 0
	}
	availTopupUSD := bal.TopupNanoUSD - bal.ReservedTopupUSD
	if availTopupUSD < 0 {
		availTopupUSD = 0
	}
	hasTopup := availTopupTokens > 0 || availTopupUSD > 0

	switch group.QuotaMode {
	case domain.QuotaModeUnlimited:
		return UsageAvailability{
			QuotaState:                 "unlimited",
			HasAvailableQuotaOrBalance: true,
			HasTopupBalance:            hasTopup,
		}
	case domain.QuotaModeTokens:
		if group.QuotaLimit <= 0 {
			return UsageAvailability{
				QuotaState:                 "none",
				HasAvailableQuotaOrBalance: hasTopup,
				HasTopupBalance:            hasTopup,
			}
		}
		used := usage.UsedTokens + usage.ReservedTokens
		remaining := group.QuotaLimit - used
		if remaining < 0 {
			remaining = 0
		}
		state := "active"
		if remaining == 0 {
			state = "exhausted"
		}
		return UsageAvailability{
			QuotaState:                 state,
			HasAvailableQuotaOrBalance: remaining > 0 || hasTopup,
			HasTopupBalance:            hasTopup,
		}
	case domain.QuotaModeUSD:
		if group.QuotaLimit <= 0 {
			return UsageAvailability{
				QuotaState:                 "none",
				HasAvailableQuotaOrBalance: hasTopup,
				HasTopupBalance:            hasTopup,
			}
		}
		used := usage.UsedNanoUSD + usage.ReservedNanoUSD
		remaining := group.QuotaLimit - used
		if remaining < 0 {
			remaining = 0
		}
		state := "active"
		if remaining == 0 {
			state = "exhausted"
		}
		return UsageAvailability{
			QuotaState:                 state,
			HasAvailableQuotaOrBalance: remaining > 0 || hasTopup,
			HasTopupBalance:            hasTopup,
		}
	default:
		return UsageAvailability{
			QuotaState:                 "none",
			HasAvailableQuotaOrBalance: hasTopup,
			HasTopupBalance:            hasTopup,
		}
	}
}
