package billing

import (
	"math/big"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// SimpleSumTokens computes the intuitive token total for token-limited quotas
// from disjoint canonical buckets: input + output + cache read/write + reasoning
// (+ embedding when present).
func SimpleSumTokens(u domain.UsageTokens) int64 {
	sum := max(int64(0), u.InputTokens) +
		max(int64(0), u.OutputTokens) +
		max(int64(0), u.CacheReadTokens) +
		max(int64(0), u.CacheWriteTokens) +
		max(int64(0), u.ReasoningTokens) +
		max(int64(0), u.EmbeddingTokens)
	if sum == 0 && u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return sum
}

// PricingRates are the effective per-million-token rates for a request after
// applying any context-length pricing tier.
type PricingRates struct {
	InputNanoUSDPerMTok      int64
	OutputNanoUSDPerMTok     int64
	CacheReadNanoUSDPerMTok  int64
	CacheWriteNanoUSDPerMTok int64
	ReasoningNanoUSDPerMTok  int64
	EmbeddingNanoUSDPerMTok  int64
}

// ResolvePricingRates selects the effective rates for a request with the given
// input token count. When PricingTiers is non-empty, the highest tier whose
// MinPromptTokens is <= the input token count overrides non-zero rate fields
// (zero fields inherit the base rate). Legacy LongContextThresholdTokens fields
// are honored when PricingTiers is empty.
func ResolvePricingRates(inputTokens int64, model domain.UpstreamModel) PricingRates {
	rates := PricingRates{
		InputNanoUSDPerMTok:      model.InputNanoUSDPerMTok,
		OutputNanoUSDPerMTok:     model.OutputNanoUSDPerMTok,
		CacheReadNanoUSDPerMTok:  model.CacheReadNanoUSDPerMTok,
		CacheWriteNanoUSDPerMTok: model.CacheWriteNanoUSDPerMTok,
		ReasoningNanoUSDPerMTok:  model.ReasoningNanoUSDPerMTok,
		EmbeddingNanoUSDPerMTok:  model.EmbeddingNanoUSDPerMTok,
	}
	if len(model.PricingTiers) > 0 {
		var best *domain.PricingTier
		for i := range model.PricingTiers {
			t := &model.PricingTiers[i]
			if t.MinPromptTokens > 0 && inputTokens >= t.MinPromptTokens {
				if best == nil || t.MinPromptTokens > best.MinPromptTokens {
					best = t
				}
			}
		}
		if best != nil {
			if best.InputNanoUSDPerMTok > 0 {
				rates.InputNanoUSDPerMTok = best.InputNanoUSDPerMTok
			}
			if best.OutputNanoUSDPerMTok > 0 {
				rates.OutputNanoUSDPerMTok = best.OutputNanoUSDPerMTok
			}
			if best.CacheReadNanoUSDPerMTok > 0 {
				rates.CacheReadNanoUSDPerMTok = best.CacheReadNanoUSDPerMTok
			}
			if best.CacheWriteNanoUSDPerMTok > 0 {
				rates.CacheWriteNanoUSDPerMTok = best.CacheWriteNanoUSDPerMTok
			}
			if best.ReasoningNanoUSDPerMTok > 0 {
				rates.ReasoningNanoUSDPerMTok = best.ReasoningNanoUSDPerMTok
			}
			if best.EmbeddingNanoUSDPerMTok > 0 {
				rates.EmbeddingNanoUSDPerMTok = best.EmbeddingNanoUSDPerMTok
			}
		}
		return rates
	}
	if model.LongContextThresholdTokens > 0 && inputTokens > model.LongContextThresholdTokens {
		if model.LongContextInputNanoUSDPerMTok > 0 {
			rates.InputNanoUSDPerMTok = model.LongContextInputNanoUSDPerMTok
		}
		if model.LongContextOutputNanoUSDPerMTok > 0 {
			rates.OutputNanoUSDPerMTok = model.LongContextOutputNanoUSDPerMTok
		}
	}
	return rates
}

// CalculateCostNanoUSD computes total request cost in nano-USD (1 USD = 1e9 nano-USD)
// using per-million-token rates and context-length pricing tiers.
func CalculateCostNanoUSD(u domain.UsageTokens, model domain.UpstreamModel) int64 {
	// Embedding requests price tiers by embedding token count; generation
	// requests keep selecting tiers by input token count.
	tierTokens := u.InputTokens
	if u.EmbeddingTokens > 0 && u.InputTokens == 0 {
		tierTokens = u.EmbeddingTokens
	}
	rates := ResolvePricingRates(tierTokens, model)

	var total int64
	total += tokenCostNanoUSD(u.InputTokens, rates.InputNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.OutputTokens, rates.OutputNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.CacheReadTokens, rates.CacheReadNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.CacheWriteTokens, rates.CacheWriteNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.ReasoningTokens, rates.ReasoningNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.EmbeddingTokens, rates.EmbeddingNanoUSDPerMTok)
	return total
}

func tokenCostNanoUSD(tokens, ratePerMTok int64) int64 {
	if tokens <= 0 || ratePerMTok <= 0 {
		return 0
	}
	num := new(big.Int).Mul(big.NewInt(tokens), big.NewInt(ratePerMTok))
	num.Add(num, big.NewInt(500_000))
	num.Div(num, big.NewInt(1_000_000))
	return num.Int64()
}
