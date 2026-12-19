package billing

import (
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestComputeUsageAvailability(t *testing.T) {
	cases := []struct {
		name          string
		group         domain.PolicyGroup
		usage         domain.QuotaUsagePeriod
		balance       domain.UserBalance
		wantState     string
		wantAvailable bool
		wantHasTopup  bool
	}{
		{
			name:          "unlimited always available",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeUnlimited},
			wantState:     "unlimited",
			wantAvailable: true,
		},
		{
			name:          "tokens exhausted but USD topup covers",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeTokens, QuotaLimit: 100},
			usage:         domain.QuotaUsagePeriod{UsedTokens: 100},
			balance:       domain.UserBalance{TopupNanoUSD: 10_000_000_000},
			wantState:     "exhausted",
			wantAvailable: true,
			wantHasTopup:  true,
		},
		{
			name:          "tokens exhausted with no topup",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeTokens, QuotaLimit: 100},
			usage:         domain.QuotaUsagePeriod{UsedTokens: 100},
			wantState:     "exhausted",
			wantAvailable: false,
		},
		{
			name:          "usd exhausted but token topup covers",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeUSD, QuotaLimit: 1_000_000_000},
			usage:         domain.QuotaUsagePeriod{UsedNanoUSD: 1_000_000_000},
			balance:       domain.UserBalance{TopupTokens: 250},
			wantState:     "exhausted",
			wantAvailable: true,
			wantHasTopup:  true,
		},
		{
			name:          "tokens unlimited-none with USD topup available",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeTokens, QuotaLimit: 0},
			balance:       domain.UserBalance{TopupNanoUSD: 5_000_000_000},
			wantState:     "none",
			wantAvailable: true,
			wantHasTopup:  true,
		},
		{
			name:          "reserved usage marks quota exhausted",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeTokens, QuotaLimit: 100},
			usage:         domain.QuotaUsagePeriod{UsedTokens: 60, ReservedTokens: 40},
			wantState:     "exhausted",
			wantAvailable: false,
		},
		{
			name:          "reserved topup is not counted as available",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeTokens, QuotaLimit: 100},
			usage:         domain.QuotaUsagePeriod{UsedTokens: 100},
			balance:       domain.UserBalance{TopupTokens: 50, ReservedTopupTokens: 50},
			wantState:     "exhausted",
			wantAvailable: false,
			wantHasTopup:  false,
		},
		{
			name:          "active quota available",
			group:         domain.PolicyGroup{QuotaMode: domain.QuotaModeUSD, QuotaLimit: 5_000_000_000},
			usage:         domain.QuotaUsagePeriod{UsedNanoUSD: 1_000_000_000},
			wantState:     "active",
			wantAvailable: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeUsageAvailability(tc.group, tc.usage, tc.balance)
			if got.QuotaState != tc.wantState {
				t.Fatalf("QuotaState = %q, want %q", got.QuotaState, tc.wantState)
			}
			if got.HasAvailableQuotaOrBalance != tc.wantAvailable {
				t.Fatalf("HasAvailableQuotaOrBalance = %v, want %v", got.HasAvailableQuotaOrBalance, tc.wantAvailable)
			}
			if got.HasTopupBalance != tc.wantHasTopup {
				t.Fatalf("HasTopupBalance = %v, want %v", got.HasTopupBalance, tc.wantHasTopup)
			}
		})
	}
}
