package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
)

const DefaultExchangeRateURL = "https://open.er-api.com/v6/latest/USD"

type CurrencyInfo struct {
	Code   string `json:"code"`
	Symbol string `json:"symbol"`
}

var SupportedCurrencies = map[string]CurrencyInfo{
	"USD": {Code: "USD", Symbol: "$"},
	"KRW": {Code: "KRW", Symbol: "₩"},
	"JPY": {Code: "JPY", Symbol: "¥"},
	"EUR": {Code: "EUR", Symbol: "€"},
}

func IsSupportedCurrency(code string) bool {
	_, ok := SupportedCurrencies[strings.ToUpper(strings.TrimSpace(code))]
	return ok
}

type ExchangeRateRefresher struct {
	settings *repository.SettingsRepo
	client   *http.Client
	feedURL  string
}

func NewExchangeRateRefresher(settings *repository.SettingsRepo, feedURL string) *ExchangeRateRefresher {
	if feedURL == "" {
		feedURL = DefaultExchangeRateURL
	}
	return &ExchangeRateRefresher{
		settings: settings,
		client:   &http.Client{Timeout: 10 * time.Second},
		feedURL:  feedURL,
	}
}

// Start runs background exchange rate refreshes when exchange_rate_mode == "auto".
func (r *ExchangeRateRefresher) Start(ctx context.Context) {
	// Initial non-blocking attempt if auto mode is enabled.
	go func() {
		if cfg, err := r.settings.GetTyped(ctx); err == nil && cfg.ExchangeRateMode == "auto" {
			_, _ = r.RefreshNow(ctx)
		}
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if cfg, err := r.settings.GetTyped(ctx); err == nil && cfg.ExchangeRateMode == "auto" {
					_, _ = r.RefreshNow(ctx)
				}
			}
		}
	}()
}

// RefreshNow fetches the latest USD->display_currency rate from feedURL.
// On failure it preserves the previous auto_exchange_rate and records auto_exchange_rate_error.
func (r *ExchangeRateRefresher) RefreshNow(ctx context.Context) (string, error) {
	cfg, err := r.settings.GetTyped(ctx)
	if err != nil {
		return "", err
	}
	currency := strings.ToUpper(strings.TrimSpace(cfg.DisplayCurrency))
	if currency == "" || currency == "USD" {
		_ = r.settings.SetMany(ctx, map[string]any{
			"auto_exchange_rate":            "1.0",
			"auto_exchange_rate_currency":   "USD",
			"auto_exchange_rate_updated_at": time.Now().UTC().Format(time.RFC3339),
			"auto_exchange_rate_error":      "",
		})
		return "1.0", nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.feedURL, nil)
	if err != nil {
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("exchange rate HTTP %d", resp.StatusCode)
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}

	var payload struct {
		Result string             `json:"result"`
		Rates  map[string]float64 `json:"rates"`
	}
	const maxExchangeRateBodyBytes = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxExchangeRateBodyBytes+1))
	if err != nil {
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}
	if len(body) > maxExchangeRateBodyBytes {
		err := fmt.Errorf("exchange rate response exceeds %d bytes", maxExchangeRateBodyBytes)
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}
	rate, ok := payload.Rates[currency]
	if !ok || rate <= 0 {
		err := fmt.Errorf("missing or invalid exchange rate for %s", currency)
		r.recordError(ctx, err)
		return cfg.AutoExchangeRate, err
	}

	rateStr := strconv.FormatFloat(rate, 'f', 6, 64)
	rateStr = strings.TrimRight(strings.TrimRight(rateStr, "0"), ".")
	if rateStr == "" {
		rateStr = "1"
	}
	if err := r.settings.SetMany(ctx, map[string]any{
		"auto_exchange_rate":            rateStr,
		"auto_exchange_rate_currency":   currency,
		"auto_exchange_rate_updated_at": time.Now().UTC().Format(time.RFC3339),
		"auto_exchange_rate_error":      "",
	}); err != nil {
		return rateStr, err
	}
	return rateStr, nil
}

func (r *ExchangeRateRefresher) recordError(ctx context.Context, err error) {
	_ = r.settings.SetMany(ctx, map[string]any{
		"auto_exchange_rate_error": err.Error(),
	})
}
