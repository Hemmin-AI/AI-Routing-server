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
		SelfSignupEnabled:     true,
		DisplayCurrency:       "USD",
		ExchangeRateMode:      "fixed",
		FixedExchangeRate:     "1.0",
		AutoExchangeRate:      "1.0",
		Timezone:              "system",
		Anthropic1MBetaHeader: "context-1m-2025-08-07",
		LogForceEnabled:       false,
		LogUserOptInAllowed:   true,
		LogSelfViewAllowed:    true,
		LogSelfDeleteAllowed:  true,
		LogSelfUsageAllowed:   true,
		LogRetentionDays:      0,
		MaskingEnabled:        false,
		MaskingPresets: domain.MaskingPresets{
			LLMAPIKeys:         true,
			CloudKeys:          true,
			BearerJWT:          true,
			PasswordAssignment: true,
			Email:              false,
			Phone:              false,
		},
		MaskingCustomRules:        []domain.MaskingRule{},
		LegalEnabled:              false,
		ResponsesStateTTLHours:    24,
		BYOKEnabled:               false,
		TOTPEnabled:               false,
		TOTPAdminPolicy:           "optional",
		TOTPUserPolicy:            "optional",
		DomainRestrictionEnabled:  false,
		AllowedEmailDomains:       []string{},
		EmailVerificationRequired: false,
		SMTPEnabled:               false,
		SMTPConfig: domain.SMTPConfig{
			Port:     587,
			TLSMode:  "starttls",
			FromName: "AI-Routing-server",
		},
		OIDCEnabled: false,
		OIDCConfig: domain.OIDCConfig{
			ProviderName:    "SSO",
			Scopes:          "openid email profile",
			AutoCreateUsers: true,
		},
		SAMLEnabled: false,
		SAMLConfig: domain.SAMLConfig{
			ProviderName:    "SAML SSO",
			AttrEmail:       "email",
			AttrName:        "displayName",
			AutoCreateUsers: true,
		},
		AdminNetworkMode:         domain.AdminNetworkSamePort,
		AdminSeparateAddr:        "",
		AdminAllowedCIDRs:        []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"},
		UpdateCheckEnabled:       true,
		UpdateCheckIntervalHours: 24,
		UpdateChannel:            "stable",
		UpdateAutoApplyTime:      "03:00",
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
		case "auto_exchange_rate_currency":
			_ = json.Unmarshal(raw, &settings.AutoExchangeRateCurrency)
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
		case "byok_enabled":
			_ = json.Unmarshal(raw, &settings.BYOKEnabled)
		case "totp_enabled":
			_ = json.Unmarshal(raw, &settings.TOTPEnabled)
		case "totp_admin_policy":
			_ = json.Unmarshal(raw, &settings.TOTPAdminPolicy)
		case "totp_user_policy":
			_ = json.Unmarshal(raw, &settings.TOTPUserPolicy)
		case "domain_restriction_enabled":
			_ = json.Unmarshal(raw, &settings.DomainRestrictionEnabled)
		case "allowed_email_domains":
			_ = json.Unmarshal(raw, &settings.AllowedEmailDomains)
			if settings.AllowedEmailDomains == nil {
				settings.AllowedEmailDomains = []string{}
			}
		case "email_verification_required":
			_ = json.Unmarshal(raw, &settings.EmailVerificationRequired)
		case "smtp_enabled":
			_ = json.Unmarshal(raw, &settings.SMTPEnabled)
		case "smtp_config":
			_ = json.Unmarshal(raw, &settings.SMTPConfig)
		case "smtp_password_enc":
			_ = json.Unmarshal(raw, &settings.SMTPPasswordEnc)
			settings.SMTPHasPassword = settings.SMTPPasswordEnc != ""
		case "oidc_enabled":
			_ = json.Unmarshal(raw, &settings.OIDCEnabled)
		case "oidc_config":
			_ = json.Unmarshal(raw, &settings.OIDCConfig)
		case "oidc_client_secret_enc":
			_ = json.Unmarshal(raw, &settings.OIDCClientSecretEnc)
			settings.OIDCHasClientSecret = settings.OIDCClientSecretEnc != ""
		case "saml_enabled":
			_ = json.Unmarshal(raw, &settings.SAMLEnabled)
		case "saml_config":
			_ = json.Unmarshal(raw, &settings.SAMLConfig)
		case "admin_network_mode":
			_ = json.Unmarshal(raw, &settings.AdminNetworkMode)
		case "admin_separate_addr":
			_ = json.Unmarshal(raw, &settings.AdminSeparateAddr)
		case "admin_allowed_cidrs":
			_ = json.Unmarshal(raw, &settings.AdminAllowedCIDRs)
			if settings.AdminAllowedCIDRs == nil {
				settings.AdminAllowedCIDRs = []string{}
			}
		case "update_check_enabled":
			_ = json.Unmarshal(raw, &settings.UpdateCheckEnabled)
		case "update_check_interval_hours":
			_ = json.Unmarshal(raw, &settings.UpdateCheckIntervalHours)
		case "update_channel":
			_ = json.Unmarshal(raw, &settings.UpdateChannel)
		case "update_notify_webhook_url":
			_ = json.Unmarshal(raw, &settings.UpdateNotifyWebhookURL)
		case "update_notify_email_enabled":
			_ = json.Unmarshal(raw, &settings.UpdateNotifyEmailEnabled)
		case "update_auto_apply_enabled":
			_ = json.Unmarshal(raw, &settings.UpdateAutoApplyEnabled)
		case "update_auto_apply_time":
			_ = json.Unmarshal(raw, &settings.UpdateAutoApplyTime)
		case "update_last_notified_version":
			_ = json.Unmarshal(raw, &settings.UpdateLastNotifiedVersion)
		case "update_last_auto_apply_date":
			_ = json.Unmarshal(raw, &settings.UpdateLastAutoApplyDate)
		}
	}
	if settings.ResponsesStateTTLHours <= 0 {
		settings.ResponsesStateTTLHours = 24
	}
	if settings.TOTPAdminPolicy != "required" {
		settings.TOTPAdminPolicy = "optional"
	}
	if settings.TOTPUserPolicy != "required" {
		settings.TOTPUserPolicy = "optional"
	}
	if settings.SMTPConfig.Port <= 0 {
		settings.SMTPConfig.Port = 587
	}
	if settings.SMTPConfig.TLSMode == "" {
		settings.SMTPConfig.TLSMode = "starttls"
	}
	if settings.AdminNetworkMode == "" {
		settings.AdminNetworkMode = domain.AdminNetworkSamePort
	}
	if settings.UpdateCheckIntervalHours <= 0 {
		settings.UpdateCheckIntervalHours = 24
	}
	if settings.UpdateChannel != "beta" {
		settings.UpdateChannel = "stable"
	}
	if settings.UpdateAutoApplyTime == "" {
		settings.UpdateAutoApplyTime = "03:00"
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
