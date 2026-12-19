package api

import (
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func TestValidateUpstreamPricingLegacyThresholdBoundary(t *testing.T) {
	m := domain.UpstreamModel{
		InputNanoUSDPerMTok:             1_000_000_000,
		OutputNanoUSDPerMTok:            2_000_000_000,
		LongContextThresholdTokens:      128_000,
		LongContextInputNanoUSDPerMTok:  3_000_000_000,
		LongContextOutputNanoUSDPerMTok: 4_000_000_000,
	}
	if err := validateUpstreamPricing(&m); err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	if len(m.PricingTiers) != 1 || m.PricingTiers[0].MinPromptTokens != 128_001 {
		t.Fatalf("legacy threshold should shift to T+1: %+v", m.PricingTiers)
	}
	// T-1 and T use base pricing; T+1 uses the long-context tier.
	if got := billing.ResolvePricingRates(127_999, m).InputNanoUSDPerMTok; got != 1_000_000_000 {
		t.Fatalf("below threshold rate wrong: %d", got)
	}
	if got := billing.ResolvePricingRates(128_000, m).InputNanoUSDPerMTok; got != 1_000_000_000 {
		t.Fatalf("old threshold boundary should remain base: %d", got)
	}
	if got := billing.ResolvePricingRates(128_001, m).InputNanoUSDPerMTok; got != 3_000_000_000 {
		t.Fatalf("T+1 should use long-context rate: %d", got)
	}
}

func TestValidateGroupAssignmentLogScope(t *testing.T) {
	gA, gB := uuid.New(), uuid.New()
	caller := domain.PolicyGroup{
		Permissions:     []string{domain.PermAdminUsers, domain.PermAdminLogsScopedMetadata},
		LogViewGroupIDs: []uuid.UUID{gA},
	}
	targetWide := domain.PolicyGroup{
		Permissions:     []string{domain.PermAdminUsers, domain.PermAdminLogsScopedMetadata},
		LogViewGroupIDs: []uuid.UUID{gA, gB},
	}
	if err := validateGroupAssignment(caller, targetWide); err == nil {
		t.Fatalf("expected escalation error for wider log scope")
	}
	targetNarrow := domain.PolicyGroup{
		Permissions:     []string{domain.PermAdminUsers, domain.PermAdminLogsScopedMetadata},
		LogViewGroupIDs: []uuid.UUID{gA},
	}
	if err := validateGroupAssignment(caller, targetNarrow); err != nil {
		t.Fatalf("narrow scope should be allowed: %v", err)
	}
}
