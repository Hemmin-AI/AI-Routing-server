package billing

import (
	"math/big"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// SimpleSumTokens computes the intuitive token total for token-limited quotas:
// input + output + reasoning (+ embedding when present).
func SimpleSumTokens(u domain.UsageTokens) int64 {
	sum := max(int64(0), u.InputTokens) +
		max(int64(0), u.OutputTokens) +
		max(int64(0), u.ReasoningTokens) +
		max(int64(0), u.EmbeddingTokens)
	if sum == 0 && u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return sum
}

// CalculateCostNanoUSD computes total request cost in nano-USD (1 USD = 1e9 nano-USD)
// using per-million-token rates and optional long-context tiered rates.
func CalculateCostNanoUSD(u domain.UsageTokens, model domain.UpstreamModel) int64 {
	inRate := model.InputNanoUSDPerMTok
	outRate := model.OutputNanoUSDPerMTok
	if model.LongContextThresholdTokens > 0 && u.InputTokens > model.LongContextThresholdTokens {
		if model.LongContextInputNanoUSDPerMTok > 0 {
			inRate = model.LongContextInputNanoUSDPerMTok
		}
		if model.LongContextOutputNanoUSDPerMTok > 0 {
			outRate = model.LongContextOutputNanoUSDPerMTok
		}
	}

	var total int64
	total += tokenCostNanoUSD(u.InputTokens, inRate)
	total += tokenCostNanoUSD(u.OutputTokens, outRate)
	total += tokenCostNanoUSD(u.CacheReadTokens, model.CacheReadNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.CacheWriteTokens, model.CacheWriteNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.ReasoningTokens, model.ReasoningNanoUSDPerMTok)
	total += tokenCostNanoUSD(u.EmbeddingTokens, model.EmbeddingNanoUSDPerMTok)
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
