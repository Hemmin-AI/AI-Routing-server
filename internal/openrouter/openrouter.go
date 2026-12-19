// Package openrouter fetches model pricing from the public OpenRouter model
// catalogue, converting per-token USD strings into nano-USD per million tokens
// and preserving context-length pricing overrides as pricing tiers.
package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

const (
	defaultModelsURL = "https://openrouter.ai/api/v1/models"
	maxResponseBytes = 8 << 20
	defaultTTL       = 10 * time.Minute
)

// CatalogModel is a simplified OpenRouter model entry with converted pricing.
type CatalogModel struct {
	ID                       string               `json:"id"`
	Name                     string               `json:"name"`
	ContextLength            int64                `json:"context_length"`
	InputNanoUSDPerMTok      int64                `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok     int64                `json:"output_nano_usd_per_mtok"`
	CacheReadNanoUSDPerMTok  int64                `json:"cache_read_nano_usd_per_mtok"`
	CacheWriteNanoUSDPerMTok int64                `json:"cache_write_nano_usd_per_mtok"`
	ReasoningNanoUSDPerMTok  int64                `json:"reasoning_nano_usd_per_mtok"`
	PricingTiers             []domain.PricingTier `json:"pricing_tiers"`
}

// Client fetches and caches the OpenRouter model catalogue.
type Client struct {
	url        string
	httpClient *http.Client
	ttl        time.Duration
	now        func() time.Time

	mu       sync.Mutex
	cached   []CatalogModel
	cachedAt time.Time
}

func NewClient() *Client {
	u := strings.TrimSpace(os.Getenv("OPENROUTER_MODELS_URL"))
	if u == "" {
		u = defaultModelsURL
	}
	return NewClientWithConfig(u, &http.Client{Timeout: 20 * time.Second}, defaultTTL)
}

func NewClientWithConfig(endpoint string, httpClient *http.Client, ttl time.Duration) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	if ttl <= 0 {
		ttl = defaultTTL
	}
	return &Client{
		url:        endpoint,
		httpClient: httpClient,
		ttl:        ttl,
		now:        time.Now,
	}
}

// ListModels returns the OpenRouter model catalogue, using a short-lived cache
// unless refresh is true.
func (c *Client) ListModels(ctx context.Context, refresh bool) ([]CatalogModel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !refresh && len(c.cached) > 0 && c.now().Sub(c.cachedAt) < c.ttl {
		return append([]CatalogModel(nil), c.cached...), nil
	}

	catalog, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	c.cached = catalog
	c.cachedAt = c.now()
	return append([]CatalogModel(nil), catalog...), nil
}

func (c *Client) fetch(ctx context.Context) ([]CatalogModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "AI-Routing-server")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("OpenRouter request timed out")
		}
		return nil, fmt.Errorf("OpenRouter request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read OpenRouter response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("OpenRouter response is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenRouter returned HTTP %d: %s", resp.StatusCode, snippet(body))
	}
	return ParseCatalog(body)
}

func snippet(body []byte) string {
	text := strings.Join(strings.Fields(string(body)), " ")
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	if text == "" {
		return "empty response"
	}
	return text
}

type priceRaw string

func (p *priceRaw) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*p = ""
		return nil
	}
	if strings.HasPrefix(s, "\"") {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*p = priceRaw(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*p = priceRaw(n.String())
	return nil
}

type apiOverride struct {
	MinPromptTokens int64           `json:"min_prompt_tokens"`
	Prompt          priceRaw        `json:"prompt"`
	Completion      priceRaw        `json:"completion"`
	CacheRead       priceRaw        `json:"input_cache_read"`
	CacheWrite      priceRaw        `json:"input_cache_write"`
	Reasoning       priceRaw        `json:"internal_reasoning"`
	UTCDays         json.RawMessage `json:"utc_days"`
	UTCStart        json.RawMessage `json:"utc_start"`
	UTCEnd          json.RawMessage `json:"utc_end"`
}

func hasValue(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false"
}

type apiPricing struct {
	Prompt     priceRaw      `json:"prompt"`
	Completion priceRaw      `json:"completion"`
	CacheRead  priceRaw      `json:"input_cache_read"`
	CacheWrite priceRaw      `json:"input_cache_write"`
	Reasoning  priceRaw      `json:"internal_reasoning"`
	Overrides  []apiOverride `json:"overrides"`
}

type apiModel struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	ContextLength int64       `json:"context_length"`
	Pricing       *apiPricing `json:"pricing"`
}

var errNegativePrice = errors.New("negative price")

// pricePerTokenToNanoPerMTok converts an OpenRouter per-token USD decimal
// string into nano-USD per 1M tokens (price * 1e6 tokens * 1e9 nano/USD).
func pricePerTokenToNanoPerMTok(raw priceRaw) (int64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, nil
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, fmt.Errorf("invalid price %q", s)
	}
	if r.Sign() < 0 {
		return 0, errNegativePrice
	}
	factor := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(15), nil))
	r.Mul(r, factor)
	num := new(big.Int).Set(r.Num())
	den := new(big.Int).Set(r.Denom())
	num.Add(num, new(big.Int).Quo(den, big.NewInt(2)))
	num.Quo(num, den)
	if !num.IsInt64() {
		return 0, errors.New("price out of range")
	}
	return num.Int64(), nil
}

// ParseCatalog parses an OpenRouter /api/v1/models JSON payload into catalog
// entries. Models with dynamic (negative) or malformed base pricing are skipped.
// Overrides with time-based conditions are ignored; token-threshold overrides are
// converted to pricing tiers.
func ParseCatalog(body []byte) ([]CatalogModel, error) {
	var payload struct {
		Data []apiModel `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("unexpected OpenRouter response format: %w", err)
	}
	if payload.Data == nil {
		return nil, errors.New("unexpected OpenRouter response format: missing data")
	}

	out := make([]CatalogModel, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" || m.Pricing == nil {
			continue
		}
		inRate, err := pricePerTokenToNanoPerMTok(m.Pricing.Prompt)
		if err != nil {
			continue
		}
		outRate, err := pricePerTokenToNanoPerMTok(m.Pricing.Completion)
		if err != nil {
			continue
		}
		cacheRead, err := pricePerTokenToNanoPerMTok(m.Pricing.CacheRead)
		if err != nil {
			continue
		}
		cacheWrite, err := pricePerTokenToNanoPerMTok(m.Pricing.CacheWrite)
		if err != nil {
			continue
		}
		reasoning, err := pricePerTokenToNanoPerMTok(m.Pricing.Reasoning)
		if err != nil {
			continue
		}

		tierByMin := map[int64]domain.PricingTier{}
		for _, ov := range m.Pricing.Overrides {
			if ov.MinPromptTokens <= 0 {
				continue
			}
			if hasValue(ov.UTCDays) || hasValue(ov.UTCStart) || hasValue(ov.UTCEnd) {
				continue
			}
			tIn, err := pricePerTokenToNanoPerMTok(ov.Prompt)
			if err != nil {
				continue
			}
			tOut, err := pricePerTokenToNanoPerMTok(ov.Completion)
			if err != nil {
				continue
			}
			tCR, err := pricePerTokenToNanoPerMTok(ov.CacheRead)
			if err != nil {
				continue
			}
			tCW, err := pricePerTokenToNanoPerMTok(ov.CacheWrite)
			if err != nil {
				continue
			}
			tRe, err := pricePerTokenToNanoPerMTok(ov.Reasoning)
			if err != nil {
				continue
			}
			if tIn == 0 && tOut == 0 && tCR == 0 && tCW == 0 && tRe == 0 {
				continue
			}
			tierByMin[ov.MinPromptTokens] = domain.PricingTier{
				MinPromptTokens:          ov.MinPromptTokens,
				InputNanoUSDPerMTok:      tIn,
				OutputNanoUSDPerMTok:     tOut,
				CacheReadNanoUSDPerMTok:  tCR,
				CacheWriteNanoUSDPerMTok: tCW,
				ReasoningNanoUSDPerMTok:  tRe,
			}
		}
		tiers := make([]domain.PricingTier, 0, len(tierByMin))
		for _, t := range tierByMin {
			tiers = append(tiers, t)
		}
		sort.Slice(tiers, func(i, j int) bool { return tiers[i].MinPromptTokens < tiers[j].MinPromptTokens })

		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		out = append(out, CatalogModel{
			ID:                       id,
			Name:                     name,
			ContextLength:            m.ContextLength,
			InputNanoUSDPerMTok:      inRate,
			OutputNanoUSDPerMTok:     outRate,
			CacheReadNanoUSDPerMTok:  cacheRead,
			CacheWriteNanoUSDPerMTok: cacheWrite,
			ReasoningNanoUSDPerMTok:  reasoning,
			PricingTiers:             tiers,
		})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID) })
	return out, nil
}

// NormalizeID lowercases a model identifier and collapses punctuation
// differences (".", "_", spaces -> "-") so official and OpenRouter IDs match.
func NormalizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevHyphen := false
	for _, r := range s {
		if r == '.' || r == '_' || r == ' ' {
			r = '-'
		}
		if r == '-' {
			if prevHyphen {
				continue
			}
			prevHyphen = true
		} else {
			prevHyphen = false
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "-")
}

// FindBest locates the best catalogue match for an upstream model ID.
// It first tries exact (case-insensitive) ID match, then normalized full-ID
// match, then normalized suffix match against non-variant IDs. When several
// suffix matches remain, they are returned as ambiguous candidates.
func FindBest(catalog []CatalogModel, target string) (*CatalogModel, []CatalogModel) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, nil
	}
	tl := strings.ToLower(target)
	for i := range catalog {
		if strings.ToLower(catalog[i].ID) == tl {
			m := catalog[i]
			return &m, nil
		}
	}
	nt := NormalizeID(target)
	for i := range catalog {
		if strings.Contains(catalog[i].ID, ":") {
			continue
		}
		if NormalizeID(catalog[i].ID) == nt {
			m := catalog[i]
			return &m, nil
		}
	}
	suffix := nt
	if idx := strings.LastIndex(nt, "/"); idx >= 0 {
		suffix = nt[idx+1:]
	}
	var matches []CatalogModel
	seen := map[string]bool{}
	for _, m := range catalog {
		if strings.Contains(m.ID, ":") {
			continue
		}
		idNorm := NormalizeID(m.ID)
		part := idNorm
		if idx := strings.LastIndex(idNorm, "/"); idx >= 0 {
			part = idNorm[idx+1:]
		}
		if part == suffix && !seen[m.ID] {
			seen[m.ID] = true
			matches = append(matches, m)
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	return nil, matches
}

// ApplyPricing copies catalogue pricing onto an upstream model. The embedding
// rate is left untouched because OpenRouter does not publish a separate
// embedding price. Legacy long-context fields mirror the first pricing tier for
// backward compatibility.
func ApplyPricing(model *domain.UpstreamModel, c CatalogModel) {
	model.InputNanoUSDPerMTok = c.InputNanoUSDPerMTok
	model.OutputNanoUSDPerMTok = c.OutputNanoUSDPerMTok
	model.CacheReadNanoUSDPerMTok = c.CacheReadNanoUSDPerMTok
	model.CacheWriteNanoUSDPerMTok = c.CacheWriteNanoUSDPerMTok
	model.ReasoningNanoUSDPerMTok = c.ReasoningNanoUSDPerMTok
	model.PricingTiers = append([]domain.PricingTier(nil), c.PricingTiers...)
	if model.PricingTiers == nil {
		model.PricingTiers = []domain.PricingTier{}
	}
	if len(model.PricingTiers) > 0 {
		first := model.PricingTiers[0]
		model.LongContextThresholdTokens = first.MinPromptTokens
		model.LongContextInputNanoUSDPerMTok = first.InputNanoUSDPerMTok
		model.LongContextOutputNanoUSDPerMTok = first.OutputNanoUSDPerMTok
	} else {
		model.LongContextThresholdTokens = 0
		model.LongContextInputNanoUSDPerMTok = 0
		model.LongContextOutputNanoUSDPerMTok = 0
	}
}
