package openrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestPricePerTokenConversion(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"0.000003", 3_000_000_000},
		{"0.0000001", 100_000_000},
		{"0.000000084", 84_000_000},
		{"0.000015", 15_000_000_000},
		{"0", 0},
		{"", 0},
		{"0.0000000001", 100_000},
		{"0.0000025", 2_500_000_000},
	}
	for _, tc := range cases {
		got, err := pricePerTokenToNanoPerMTok(priceRaw(tc.in))
		if err != nil {
			t.Fatalf("%q: unexpected error %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("%q: got %d want %d", tc.in, got, tc.want)
		}
	}
	if _, err := pricePerTokenToNanoPerMTok(priceRaw("-1")); err == nil {
		t.Error("expected error for negative price")
	}
	if _, err := pricePerTokenToNanoPerMTok(priceRaw("abc")); err == nil {
		t.Error("expected error for invalid price")
	}
}

func TestParseCatalogWithTiersAndEdgeCases(t *testing.T) {
	body := []byte(`{
		"data": [
			{
				"id": "anthropic/claude-sonnet-4.5",
				"name": "Anthropic: Claude Sonnet 4.5",
				"context_length": 1000000,
				"pricing": {
					"prompt": "0.000003",
					"completion": "0.000015",
					"input_cache_read": "0.0000003",
					"input_cache_write": "0.00000375",
					"internal_reasoning": "0.000015",
					"overrides": [
						{"min_prompt_tokens": 200000, "prompt": "0.000006", "completion": "0.0000225", "input_cache_read": "0.0000006"},
						{"min_prompt_tokens": 128000, "prompt": "0.000004", "completion": "0.00002"}
					]
				}
			},
			{
				"id": "qwen/qwen3-coder-flash",
				"name": "Qwen",
				"context_length": 1000000,
				"pricing": {
					"prompt": 0.000000195,
					"completion": "0.000000975",
					"overrides": [
						{"min_prompt_tokens": 32000, "prompt": "0.000000325", "completion": "0.000001625"},
						{"min_prompt_tokens": 128000, "prompt": "0.00000052", "completion": "0.0000026"}
					]
				}
			},
			{
				"id": "openrouter/auto",
				"name": "Auto",
				"pricing": {"prompt": "-1", "completion": "-1"}
			},
			{
				"id": "deepseek/time-based",
				"name": "Time",
				"pricing": {
					"prompt": "0.00000066",
					"completion": "0.00000198",
					"overrides": [
						{"utc_days": ["saturday"], "prompt": "0.0000005", "completion": "0.000001"},
						{"min_prompt_tokens": 100000, "utc_start": 0, "utc_end": 100, "prompt": "0.000001"}
					]
				}
			}
		]
	}`)

	models, err := ParseCatalog(body)
	if err != nil {
		t.Fatalf("ParseCatalog error: %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 models (dynamic skipped), got %d: %+v", len(models), models)
	}

	var sonnet *CatalogModel
	for i := range models {
		if models[i].ID == "anthropic/claude-sonnet-4.5" {
			sonnet = &models[i]
		}
	}
	if sonnet == nil {
		t.Fatal("sonnet model missing")
	}
	if sonnet.InputNanoUSDPerMTok != 3_000_000_000 || sonnet.OutputNanoUSDPerMTok != 15_000_000_000 ||
		sonnet.CacheReadNanoUSDPerMTok != 300_000_000 || sonnet.CacheWriteNanoUSDPerMTok != 3_750_000_000 ||
		sonnet.ReasoningNanoUSDPerMTok != 15_000_000_000 {
		t.Fatalf("unexpected base pricing: %+v", sonnet)
	}
	if len(sonnet.PricingTiers) != 2 {
		t.Fatalf("expected 2 sorted tiers, got %+v", sonnet.PricingTiers)
	}
	if sonnet.PricingTiers[0].MinPromptTokens != 128000 || sonnet.PricingTiers[1].MinPromptTokens != 200000 {
		t.Fatalf("tiers not sorted ascending: %+v", sonnet.PricingTiers)
	}
	if sonnet.PricingTiers[1].InputNanoUSDPerMTok != 6_000_000_000 || sonnet.PricingTiers[1].OutputNanoUSDPerMTok != 22_500_000_000 ||
		sonnet.PricingTiers[1].CacheReadNanoUSDPerMTok != 600_000_000 {
		t.Fatalf("unexpected second tier: %+v", sonnet.PricingTiers[1])
	}
	if sonnet.PricingTiers[1].CacheWriteNanoUSDPerMTok != 0 {
		t.Fatalf("omitted override field should inherit (0), got %+v", sonnet.PricingTiers[1])
	}

	for _, m := range models {
		if m.ID == "deepseek/time-based" && len(m.PricingTiers) != 0 {
			t.Fatalf("time-based overrides should be ignored, got %+v", m.PricingTiers)
		}
		if m.ID == "qwen/qwen3-coder-flash" && (m.InputNanoUSDPerMTok != 195_000_000 || len(m.PricingTiers) != 2) {
			t.Fatalf("numeric price or tiers wrong: %+v", m)
		}
	}
}

func TestParseCatalogInvalid(t *testing.T) {
	if _, err := ParseCatalog([]byte(`not json`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if _, err := ParseCatalog([]byte(`{}`)); err == nil {
		t.Fatal("expected error for missing data")
	}
}

func TestFindBestMatching(t *testing.T) {
	catalog := []CatalogModel{
		{ID: "anthropic/claude-sonnet-4.5"},
		{ID: "openai/gpt-4o"},
		{ID: "openai/gpt-4o-mini"},
		{ID: "qwen/qwen3-coder-flash"},
		{ID: "qwen/qwen3-coder-flash:free"},
		{ID: "meta-llama/llama-4-maverick"},
		{ID: "together/llama-4-maverick"},
	}

	cases := []struct {
		target    string
		wantID    string
		wantCands int
	}{
		{"openai/gpt-4o", "openai/gpt-4o", 0},
		{"OPENAI/GPT-4O", "openai/gpt-4o", 0},
		{"gpt-4o", "openai/gpt-4o", 0},
		{"claude-sonnet-4-5", "anthropic/claude-sonnet-4.5", 0},
		{"claude-sonnet-4.5", "anthropic/claude-sonnet-4.5", 0},
		{"qwen3-coder-flash", "qwen/qwen3-coder-flash", 0},
		{"llama-4-maverick", "", 2},
		{"unknown-model", "", 0},
		{"", "", 0},
	}
	for _, tc := range cases {
		best, cands := FindBest(catalog, tc.target)
		gotID := ""
		if best != nil {
			gotID = best.ID
		}
		if gotID != tc.wantID || len(cands) != tc.wantCands {
			t.Errorf("FindBest(%q) = (%q, %d cands), want (%q, %d)", tc.target, gotID, len(cands), tc.wantID, tc.wantCands)
		}
	}
}

func TestClientCachesAndRefreshes(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"openai/gpt-4o","name":"GPT-4o","pricing":{"prompt":"0.0000025","completion":"0.00001"}}]}`)
	}))
	defer srv.Close()

	client := NewClientWithConfig(srv.URL, srv.Client(), time.Minute)
	models, err := client.ListModels(context.Background(), false)
	if err != nil || len(models) != 1 || models[0].InputNanoUSDPerMTok != 2_500_000_000 {
		t.Fatalf("unexpected first fetch: %v %+v", err, models)
	}
	if _, err := client.ListModels(context.Background(), false); err != nil {
		t.Fatalf("second fetch error: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cached second call, calls=%d", calls.Load())
	}
	if _, err := client.ListModels(context.Background(), true); err != nil {
		t.Fatalf("refresh fetch error: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected refresh to refetch, calls=%d", calls.Load())
	}
}

func TestClientHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `upstream down`)
	}))
	defer srv.Close()

	client := NewClientWithConfig(srv.URL, srv.Client(), time.Minute)
	if _, err := client.ListModels(context.Background(), false); err == nil {
		t.Fatal("expected error on non-2xx response")
	}
}

func TestApplyPricingMirrorsFirstTier(t *testing.T) {
	m := domain.UpstreamModel{
		InputNanoUSDPerMTok:        1,
		EmbeddingNanoUSDPerMTok:    123,
		LongContextThresholdTokens: 999,
	}
	c := CatalogModel{
		InputNanoUSDPerMTok:  3_000_000_000,
		OutputNanoUSDPerMTok: 15_000_000_000,
		PricingTiers: []domain.PricingTier{
			{MinPromptTokens: 200000, InputNanoUSDPerMTok: 6_000_000_000, OutputNanoUSDPerMTok: 22_500_000_000},
			{MinPromptTokens: 300000, InputNanoUSDPerMTok: 9_000_000_000, OutputNanoUSDPerMTok: 30_000_000_000},
		},
	}
	ApplyPricing(&m, c)
	if m.InputNanoUSDPerMTok != 3_000_000_000 || m.OutputNanoUSDPerMTok != 15_000_000_000 {
		t.Fatalf("base pricing not applied: %+v", m)
	}
	if m.EmbeddingNanoUSDPerMTok != 123 {
		t.Fatalf("embedding price should be preserved, got %d", m.EmbeddingNanoUSDPerMTok)
	}
	if len(m.PricingTiers) != 2 || m.LongContextThresholdTokens != 200000 ||
		m.LongContextInputNanoUSDPerMTok != 6_000_000_000 || m.LongContextOutputNanoUSDPerMTok != 22_500_000_000 {
		t.Fatalf("tiers or legacy mirror wrong: %+v", m)
	}

	// Applying a model without tiers clears legacy fields.
	ApplyPricing(&m, CatalogModel{InputNanoUSDPerMTok: 1_000_000_000, OutputNanoUSDPerMTok: 2_000_000_000})
	if len(m.PricingTiers) != 0 || m.LongContextThresholdTokens != 0 || m.LongContextInputNanoUSDPerMTok != 0 || m.LongContextOutputNanoUSDPerMTok != 0 {
		t.Fatalf("legacy fields not cleared: %+v", m)
	}
	raw, _ := json.Marshal(m.PricingTiers)
	if string(raw) != "[]" {
		t.Fatalf("pricing tiers should marshal as [], got %s", raw)
	}
}
