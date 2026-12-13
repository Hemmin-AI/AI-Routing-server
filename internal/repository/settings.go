package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SettingsRepo struct {
	pool *pgxpool.Pool
}

func NewSettingsRepo(pool *pgxpool.Pool) *SettingsRepo {
	return &SettingsRepo{pool: pool}
}

func (r *SettingsRepo) GetTyped(ctx context.Context) (domain.SystemSettings, error) {
	settings := domain.SystemSettings{
		SelfSignupEnabled:      true,
		DisplayCurrency:        "USD",
		ExchangeRateMode:       "fixed",
		FixedExchangeRate:      "1.0",
		AutoExchangeRate:       "1.0",
		Timezone:               "system",
		Anthropic1MBetaHeader:  "context-1m-2025-08-07",
		LogForceEnabled:        false,
		LogUserOptInAllowed:    true,
		LogSelfViewAllowed:     true,
		LogSelfDeleteAllowed:   true,
		LogSelfUsageAllowed:    true,
		LogRetentionDays:       0,
		MaskingEnabled:         false,
		MaskingPresets: domain.MaskingPresets{
			LLMAPIKeys:         true,
			CloudKeys:          true,
			BearerJWT:          true,
			PasswordAssignment: true,
			Email:              false,
			Phone:              false,
		},
		MaskingCustomRules:     []domain.MaskingRule{},
		LegalEnabled:           false,
		ResponsesStateTTLHours: 24,
	}

	rows, err := r.pool.Query(ctx, "SELECT key, value_json FROM system_settings")
	if err != nil {
		return settings, err
	}
	defer rows.Close()

	for rows.Next() {
		var k string
		var raw []byte
		if err := rows.Scan(&k, &raw); err != nil {
			return settings, err
		}
		switch k {
		case "self_signup_enabled":
			_ = json.Unmarshal(raw, &settings.SelfSignupEnabled)
		case "display_currency":
			_ = json.Unmarshal(raw, &settings.DisplayCurrency)
		case "exchange_rate_mode":
			_ = json.Unmarshal(raw, &settings.ExchangeRateMode)
		case "fixed_exchange_rate":
			_ = json.Unmarshal(raw, &settings.FixedExchangeRate)
		case "auto_exchange_rate":
			_ = json.Unmarshal(raw, &settings.AutoExchangeRate)
		case "auto_exchange_rate_updated_at":
			_ = json.Unmarshal(raw, &settings.AutoExchangeRateUpdatedAt)
		case "auto_exchange_rate_error":
			_ = json.Unmarshal(raw, &settings.AutoExchangeRateError)
		case "timezone":
			_ = json.Unmarshal(raw, &settings.Timezone)
		case "anthropic_1m_beta_header":
			_ = json.Unmarshal(raw, &settings.Anthropic1MBetaHeader)
		case "log_force_enabled":
			_ = json.Unmarshal(raw, &settings.LogForceEnabled)
		case "log_user_opt_in_allowed":
			_ = json.Unmarshal(raw, &settings.LogUserOptInAllowed)
		case "log_self_view_allowed":
			_ = json.Unmarshal(raw, &settings.LogSelfViewAllowed)
		case "log_self_delete_allowed":
			_ = json.Unmarshal(raw, &settings.LogSelfDeleteAllowed)
		case "log_self_usage_allowed":
			_ = json.Unmarshal(raw, &settings.LogSelfUsageAllowed)
		case "log_retention_days":
			_ = json.Unmarshal(raw, &settings.LogRetentionDays)
		case "masking_enabled":
			_ = json.Unmarshal(raw, &settings.MaskingEnabled)
		case "masking_presets":
			_ = json.Unmarshal(raw, &settings.MaskingPresets)
		case "masking_custom_rules":
			_ = json.Unmarshal(raw, &settings.MaskingCustomRules)
			if settings.MaskingCustomRules == nil {
				settings.MaskingCustomRules = []domain.MaskingRule{}
			}
		case "legal_enabled":
			_ = json.Unmarshal(raw, &settings.LegalEnabled)
		case "responses_state_ttl_hours":
			_ = json.Unmarshal(raw, &settings.ResponsesStateTTLHours)
		}
	}
	if settings.ResponsesStateTTLHours <= 0 {
		settings.ResponsesStateTTLHours = 24
	}
	return settings, rows.Err()
}

func (r *SettingsRepo) SetMany(ctx context.Context, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for k, v := range updates {
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("marshal setting %s: %w", k, err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO system_settings (key, value_json, updated_at)
			VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value_json = EXCLUDED.value_json, updated_at = now()
		`, k, raw)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
