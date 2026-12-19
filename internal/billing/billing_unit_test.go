package billing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
)

func TestComputePeriodWindow(t *testing.T) {
	seoul, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Fatalf("LoadLocation error: %v", err)
	}

	// Daily in Asia/Seoul: 2026-03-10 01:30 KST is 2026-03-09 16:30 UTC, still March 10 in Seoul.
	now := time.Date(2026, 3, 10, 1, 30, 0, 0, seoul)
	start, end, err := ComputePeriodWindow(now, now.AddDate(0, -1, 0), domain.PolicyGroup{ResetCycle: domain.ResetCycleDaily}, "Asia/Seoul")
	if err != nil {
		t.Fatalf("daily ComputePeriodWindow error: %v", err)
	}
	wantStart := time.Date(2026, 3, 10, 0, 0, 0, 0, seoul).UTC()
	wantEnd := time.Date(2026, 3, 11, 0, 0, 0, 0, seoul).UTC()
	if !start.Equal(wantStart) || end == nil || !end.Equal(wantEnd) {
		t.Fatalf("daily got (%v, %v), want (%v, %v)", start, end, wantStart, wantEnd)
	}

	// Monthly day 31 in February 2026 (non-leap year -> Feb 28)
	nowFeb := time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)
	start, end, err = ComputePeriodWindow(nowFeb, nowFeb.AddDate(-1, 0, 0), domain.PolicyGroup{
		ResetCycle: domain.ResetCycleMonthlyDay,
		ResetDay:   31,
	}, "UTC")
	if err != nil {
		t.Fatalf("monthly ComputePeriodWindow error: %v", err)
	}
	if !start.Equal(time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)) || end == nil || !end.Equal(time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("monthly clamp got (%v, %v)", start, end)
	}

	// Signup interval: 30 days from user creation 2026-01-10 -> on 2026-02-20 (41 days later), in period 1 (Feb 9 .. Mar 11)
	created := time.Date(2026, 1, 10, 18, 45, 0, 0, time.UTC)
	nowInterval := time.Date(2026, 2, 20, 3, 0, 0, 0, time.UTC)
	start, end, err = ComputePeriodWindow(nowInterval, created, domain.PolicyGroup{
		ResetCycle:        domain.ResetCycleSignupInterval,
		ResetIntervalDays: 30,
	}, "UTC")
	if err != nil {
		t.Fatalf("signup_interval error: %v", err)
	}
	if !start.Equal(time.Date(2026, 2, 9, 0, 0, 0, 0, time.UTC)) || end == nil || !end.Equal(time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("signup_interval got (%v, %v)", start, end)
	}

	// Never
	start, end, err = ComputePeriodWindow(now, created, domain.PolicyGroup{ResetCycle: domain.ResetCycleNever}, "UTC")
	if err != nil || !start.Equal(time.Unix(0, 0).UTC()) || end != nil {
		t.Fatalf("never got (%v, %v, %v)", start, end, err)
	}
}

func TestPricingAndSimpleSum(t *testing.T) {
	model := domain.UpstreamModel{
		InputNanoUSDPerMTok:             3 * domain.NanoUSDPerUSD,  // $3 / 1M
		OutputNanoUSDPerMTok:            15 * domain.NanoUSDPerUSD, // $15 / 1M
		CacheReadNanoUSDPerMTok:         300_000_000,               // $0.30 / 1M
		ReasoningNanoUSDPerMTok:         15 * domain.NanoUSDPerUSD,
		LongContextThresholdTokens:      200_000,
		LongContextInputNanoUSDPerMTok:  6 * domain.NanoUSDPerUSD, // $6 / 1M
		LongContextOutputNanoUSDPerMTok: 22_500_000_000,           // $22.50 / 1M
	}

	uStd := domain.UsageTokens{InputTokens: 100_000, OutputTokens: 10_000, ReasoningTokens: 2_000}
	if got := SimpleSumTokens(uStd); got != 112_000 {
		t.Fatalf("SimpleSumTokens = %d, want 112000", got)
	}
	// 0.1M * $3 + 0.01M * $15 + 0.002M * $15 = $0.30 + $0.15 + $0.03 = $0.48 = 480,000,000 nano-USD
	if cost := CalculateCostNanoUSD(uStd, model); cost != 480_000_000 {
		t.Fatalf("standard cost = %d, want 480000000", cost)
	}

	// Long context (> 200k input)
	uLong := domain.UsageTokens{InputTokens: 300_000, OutputTokens: 100_000, CacheReadTokens: 1_000_000}
	// 0.3M * $6 + 0.1M * $22.50 + 1M * $0.30 = $1.80 + $2.25 + $0.30 = $4.35
	if cost := CalculateCostNanoUSD(uLong, model); cost != 4_350_000_000 {
		t.Fatalf("long-context cost = %d, want 4350000000", cost)
	}
}

func TestPricingTiersMultiLevel(t *testing.T) {
	model := domain.UpstreamModel{
		InputNanoUSDPerMTok:     1 * domain.NanoUSDPerUSD,
		OutputNanoUSDPerMTok:    5 * domain.NanoUSDPerUSD,
		CacheReadNanoUSDPerMTok: 100_000_000,
		PricingTiers: []domain.PricingTier{
			{
				MinPromptTokens:         128_000,
				InputNanoUSDPerMTok:     2 * domain.NanoUSDPerUSD,
				OutputNanoUSDPerMTok:    10 * domain.NanoUSDPerUSD,
				CacheReadNanoUSDPerMTok: 200_000_000,
			},
			{
				MinPromptTokens:      252_000,
				InputNanoUSDPerMTok:  4 * domain.NanoUSDPerUSD,
				OutputNanoUSDPerMTok: 20 * domain.NanoUSDPerUSD,
				// CacheRead intentionally 0 -> inherits base $0.10/1M.
			},
		},
	}

	// Below the first tier: base rates.
	rates := ResolvePricingRates(127_999, model)
	if rates.InputNanoUSDPerMTok != 1_000_000_000 || rates.OutputNanoUSDPerMTok != 5_000_000_000 || rates.CacheReadNanoUSDPerMTok != 100_000_000 {
		t.Fatalf("below tier: unexpected rates %+v", rates)
	}

	// At the first tier (>= threshold): first tier rates apply, including cache override.
	rates = ResolvePricingRates(128_000, model)
	if rates.InputNanoUSDPerMTok != 2_000_000_000 || rates.OutputNanoUSDPerMTok != 10_000_000_000 || rates.CacheReadNanoUSDPerMTok != 200_000_000 {
		t.Fatalf("tier 1: unexpected rates %+v", rates)
	}

	// At the second tier: highest matching tier wins; zero cache rate inherits base.
	rates = ResolvePricingRates(300_000, model)
	if rates.InputNanoUSDPerMTok != 4_000_000_000 || rates.OutputNanoUSDPerMTok != 20_000_000_000 || rates.CacheReadNanoUSDPerMTok != 100_000_000 {
		t.Fatalf("tier 2: unexpected rates %+v", rates)
	}

	// 0.3M input * $4 + 0.1M output * $20 + 0.5M cache read * $0.10 = $1.20 + $2.00 + $0.05 = $3.25
	u := domain.UsageTokens{InputTokens: 300_000, OutputTokens: 100_000, CacheReadTokens: 500_000}
	if cost := CalculateCostNanoUSD(u, model); cost != 3_250_000_000 {
		t.Fatalf("tiered cost = %d, want 3250000000", cost)
	}
}

func TestExchangeRateRefresherFallback(t *testing.T) {
	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate error: %v", err)
	}

	settingsRepo := repository.NewSettingsRepo(pool)
	_ = settingsRepo.SetMany(ctx, map[string]any{
		"display_currency":         "KRW",
		"exchange_rate_mode":       "auto",
		"auto_exchange_rate":       "1350",
		"auto_exchange_rate_error": "",
	})

	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failServer.Close()

	refresher := NewExchangeRateRefresher(settingsRepo, failServer.URL)
	rate, err := refresher.RefreshNow(ctx)
	if err == nil {
		t.Fatal("expected error from failing feed")
	}
	if rate != "1350" {
		t.Fatalf("expected preserved rate 1350, got %q", rate)
	}
	cfg, _ := settingsRepo.GetTyped(ctx)
	if cfg.AutoExchangeRate != "1350" || cfg.AutoExchangeRateError == "" {
		t.Fatalf("expected preserved rate and recorded error, got %+v", cfg)
	}

	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"success","rates":{"KRW":1420.5}}`))
	}))
	defer okServer.Close()

	refresher2 := NewExchangeRateRefresher(settingsRepo, okServer.URL)
	rate, err = refresher2.RefreshNow(ctx)
	if err != nil || rate != "1420.5" {
		t.Fatalf("expected 1420.5 without error, got rate=%q err=%v", rate, err)
	}
	cfg, _ = settingsRepo.GetTyped(ctx)
	if cfg.AutoExchangeRate != "1420.5" || cfg.AutoExchangeRateError != "" {
		t.Fatalf("expected cleared error and updated rate, got %+v", cfg)
	}
}
