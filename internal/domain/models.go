package domain

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

const NanoUSDPerUSD int64 = 1_000_000_000

// Adapter / Protocol identifiers.
const (
	ProtocolOpenAIChat        = "openai_chat"
	ProtocolOpenAIResponses   = "openai_responses"
	ProtocolAnthropicMessages = "anthropic_messages"
	ProtocolGeminiNative      = "gemini_native"
	ProtocolOpenAIEmbeddings  = "openai_embeddings"
	ProtocolGeminiEmbeddings  = "gemini_embeddings"
)

func ValidAdapterType(v string) bool {
	switch v {
	case ProtocolOpenAIChat,
		ProtocolOpenAIResponses,
		ProtocolAnthropicMessages,
		ProtocolGeminiNative,
		ProtocolOpenAIEmbeddings,
		ProtocolGeminiEmbeddings:
		return true
	default:
		return false
	}
}

// Auth types for provider instances.
const (
	AuthTypeAPIKey       = "api_key"
	AuthTypeNone         = "none"
	AuthTypeCustomHeader = "custom_header"
)

func ValidAuthType(v string) bool {
	switch v {
	case AuthTypeAPIKey, AuthTypeNone, AuthTypeCustomHeader:
		return true
	default:
		return false
	}
}

// Quota modes and reset cycles.
const (
	QuotaModeUnlimited = "unlimited"
	QuotaModeTokens    = "tokens"
	QuotaModeUSD       = "usd"

	ResetCycleDaily          = "daily"
	ResetCycleMonthlyDay     = "monthly_day"
	ResetCycleSignupInterval = "signup_interval"
	ResetCycleNever          = "never"

	SubLimitNone   = "none"
	SubLimitTokens = "tokens"
	SubLimitUSD    = "usd"

	UnsupportedPolicyError = "error"
	UnsupportedPolicyStrip = "strip"
)

// Permission identifiers.
const (
	PermAll               = "*"
	PermSelfKeys          = "self.keys"
	PermSelfUsage         = "self.usage"
	PermAdminSettings     = "admin.settings"
	PermAdminProviders    = "admin.providers"
	PermAdminModels       = "admin.models"
	PermAdminUsers        = "admin.users"
	PermAdminGroups       = "admin.groups"
	PermAdminBilling      = "admin.billing"
	PermAdminLogsMetadata = "admin.logs.metadata"
)

var AllAdminPermissions = []string{
	PermAdminSettings,
	PermAdminProviders,
	PermAdminModels,
	PermAdminUsers,
	PermAdminGroups,
	PermAdminBilling,
	PermAdminLogsMetadata,
}

// HasPermission returns true when perms includes "*" or the required permission.
func HasPermission(perms []string, required string) bool {
	if slices.Contains(perms, PermAll) {
		return true
	}
	return slices.Contains(perms, required)
}

// HasAnyAdminPermission returns true if the user holds any admin capability or "*".
func HasAnyAdminPermission(perms []string) bool {
	if slices.Contains(perms, PermAll) {
		return true
	}
	for _, p := range AllAdminPermissions {
		if slices.Contains(perms, p) {
			return true
		}
	}
	return false
}

type SystemSettings struct {
	SelfSignupEnabled          bool   `json:"self_signup_enabled"`
	DisplayCurrency            string `json:"display_currency"`
	ExchangeRateMode           string `json:"exchange_rate_mode"`
	FixedExchangeRate          string `json:"fixed_exchange_rate"`
	AutoExchangeRate           string `json:"auto_exchange_rate"`
	AutoExchangeRateUpdatedAt  string `json:"auto_exchange_rate_updated_at"`
	AutoExchangeRateError      string `json:"auto_exchange_rate_error"`
	Timezone                   string `json:"timezone"`
	Anthropic1MBetaHeader      string `json:"anthropic_1m_beta_header"`
}

type PolicyGroup struct {
	ID                uuid.UUID   `json:"id"`
	Slug              string      `json:"slug"`
	Name              string      `json:"name"`
	Description       string      `json:"description"`
	IsSystem          bool        `json:"is_system"`
	IsAdminGroup      bool        `json:"is_admin_group"`
	IsDefaultGroup    bool        `json:"is_default_group"`
	AllowAllModels    bool        `json:"allow_all_models"`
	AllowedModelIDs   []uuid.UUID `json:"allowed_model_ids"`
	QuotaMode         string      `json:"quota_mode"`
	QuotaLimit        int64       `json:"quota_limit"`
	ResetCycle        string      `json:"reset_cycle"`
	ResetDay          int         `json:"reset_day"`
	ResetIntervalDays int         `json:"reset_interval_days"`
	RPMLimit          int         `json:"rpm_limit"`
	TPMLimit          int         `json:"tpm_limit"`
	Permissions       []string    `json:"permissions"`
	CreatedAt         time.Time   `json:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
}

type User struct {
	ID            uuid.UUID    `json:"id"`
	Email         string       `json:"email"`
	DisplayName   string       `json:"display_name"`
	PasswordHash  string       `json:"-"`
	PolicyGroupID uuid.UUID    `json:"policy_group_id"`
	PolicyGroup   *PolicyGroup `json:"policy_group,omitempty"`
	IsActive      bool         `json:"is_active"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

type Session struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TokenHash string
	CSRFToken string
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

type APIKey struct {
	ID            uuid.UUID  `json:"id"`
	UserID        uuid.UUID  `json:"user_id"`
	Name          string     `json:"name"`
	KeyPrefix     string     `json:"key_prefix"`
	KeyHash       string     `json:"-"`
	Status        string     `json:"status"`
	SubLimitMode  string     `json:"sub_limit_mode"`
	SubLimitValue int64      `json:"sub_limit_value"`
	UsedTokens    int64      `json:"used_tokens"`
	UsedNanoUSD   int64      `json:"used_nano_usd"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ProviderInstance struct {
	ID                   uuid.UUID         `json:"id"`
	Name                 string            `json:"name"`
	AdapterType          string            `json:"adapter_type"`
	BaseURL              string            `json:"base_url"`
	AuthType             string            `json:"auth_type"`
	EncryptedCredentials string            `json:"-"`
	HasCredentials       bool              `json:"has_credentials"`
	ExtraHeaders         map[string]string `json:"extra_headers"`
	Enabled              bool              `json:"enabled"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

type UpstreamModel struct {
	ID                              uuid.UUID `json:"id"`
	ProviderInstanceID              uuid.UUID `json:"provider_instance_id"`
	ProviderName                    string    `json:"provider_name,omitempty"`
	AdapterType                     string    `json:"adapter_type,omitempty"`
	UpstreamModelID                 string    `json:"upstream_model_id"`
	DisplayName                     string    `json:"display_name"`
	PricingVersion                  int       `json:"pricing_version"`
	InputNanoUSDPerMTok             int64     `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok            int64     `json:"output_nano_usd_per_mtok"`
	CacheReadNanoUSDPerMTok         int64     `json:"cache_read_nano_usd_per_mtok"`
	CacheWriteNanoUSDPerMTok        int64     `json:"cache_write_nano_usd_per_mtok"`
	ReasoningNanoUSDPerMTok         int64     `json:"reasoning_nano_usd_per_mtok"`
	EmbeddingNanoUSDPerMTok         int64     `json:"embedding_nano_usd_per_mtok"`
	LongContextThresholdTokens      int64     `json:"long_context_threshold_tokens"`
	LongContextInputNanoUSDPerMTok  int64     `json:"long_context_input_nano_usd_per_mtok"`
	LongContextOutputNanoUSDPerMTok int64     `json:"long_context_output_nano_usd_per_mtok"`
	Enabled                         bool      `json:"enabled"`
	CreatedAt                       time.Time `json:"created_at"`
	UpdatedAt                       time.Time `json:"updated_at"`
}

type VirtualModelTarget struct {
	ID                 uuid.UUID `json:"id"`
	VirtualModelID     uuid.UUID `json:"virtual_model_id"`
	UpstreamModelID    uuid.UUID `json:"upstream_model_id"`
	Priority           int       `json:"priority"`
	Weight             int       `json:"weight"`
	Enabled            bool      `json:"enabled"`
	UpstreamModelCode  string    `json:"upstream_model_code,omitempty"`
	ProviderInstanceID uuid.UUID `json:"provider_instance_id,omitempty"`
	ProviderName       string    `json:"provider_name,omitempty"`
	AdapterType        string    `json:"adapter_type,omitempty"`
}

type VirtualModel struct {
	ID                       uuid.UUID            `json:"id"`
	Name                     string               `json:"name"`
	Description              string               `json:"description"`
	Aliases                  []string             `json:"aliases"`
	UnsupportedFeaturePolicy string               `json:"unsupported_feature_policy"`
	Enabled                  bool                 `json:"enabled"`
	Targets                  []VirtualModelTarget `json:"targets"`
	CreatedAt                time.Time            `json:"created_at"`
	UpdatedAt                time.Time            `json:"updated_at"`
}

type UserBalance struct {
	UserID              uuid.UUID `json:"user_id"`
	TopupTokens         int64     `json:"topup_tokens"`
	TopupNanoUSD        int64     `json:"topup_nano_usd"`
	ReservedTopupTokens int64     `json:"reserved_topup_tokens"`
	ReservedTopupUSD    int64     `json:"reserved_topup_nano_usd"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type QuotaUsagePeriod struct {
	UserID          uuid.UUID  `json:"user_id"`
	PeriodStart     time.Time  `json:"period_start"`
	PeriodEnd       *time.Time `json:"period_end,omitempty"`
	UsedTokens      int64      `json:"used_tokens"`
	UsedNanoUSD     int64      `json:"used_nano_usd"`
	ReservedTokens  int64      `json:"reserved_tokens"`
	ReservedNanoUSD int64      `json:"reserved_nano_usd"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type BalanceLedgerEntry struct {
	ID           uuid.UUID  `json:"id"`
	UserID       uuid.UUID  `json:"user_id"`
	ActorUserID  *uuid.UUID `json:"actor_user_id,omitempty"`
	ActorEmail   string     `json:"actor_email,omitempty"`
	DeltaTokens  int64      `json:"delta_tokens"`
	DeltaNanoUSD int64      `json:"delta_nano_usd"`
	Memo         string     `json:"memo"`
	CreatedAt    time.Time  `json:"created_at"`
}

type UsageTokens struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	EmbeddingTokens  int64
	// TotalTokens overrides the computed simple sum if explicitly needed, otherwise SimpleSum is used.
	TotalTokens int64
}

type RequestLog struct {
	ID                 uuid.UUID  `json:"id"`
	RequestID          string     `json:"request_id"`
	UserID             uuid.UUID  `json:"user_id"`
	UserEmail          string     `json:"user_email,omitempty"`
	APIKeyID           *uuid.UUID `json:"api_key_id,omitempty"`
	APIKeyName         string     `json:"api_key_name,omitempty"`
	APIKeyPrefix       string     `json:"api_key_prefix,omitempty"`
	IngressProtocol    string     `json:"ingress_protocol"`
	EgressProtocol     string     `json:"egress_protocol"`
	RequestedModel     string     `json:"requested_model"`
	VirtualModelName   string     `json:"virtual_model_name"`
	ProviderInstanceID *uuid.UUID `json:"provider_instance_id,omitempty"`
	ProviderName       string     `json:"provider_name"`
	UpstreamModelID    string     `json:"upstream_model_id"`
	Context1M          bool       `json:"context_1m"`
	IsStreaming        bool       `json:"is_streaming"`
	Status             string     `json:"status"`
	HTTPStatus         int        `json:"http_status"`
	ErrorCode          string     `json:"error_code"`
	UsageStatus        string     `json:"usage_status"`
	InputTokens        int64      `json:"input_tokens"`
	OutputTokens       int64      `json:"output_tokens"`
	CacheReadTokens    int64      `json:"cache_read_tokens"`
	CacheWriteTokens   int64      `json:"cache_write_tokens"`
	ReasoningTokens    int64      `json:"reasoning_tokens"`
	TotalTokens        int64      `json:"total_tokens"`
	CostNanoUSD        int64      `json:"cost_nano_usd"`
	PricingVersion     int        `json:"pricing_version"`
	LatencyMS          int        `json:"latency_ms"`
	CreatedAt          time.Time  `json:"created_at"`
}

type AuditLog struct {
	ID          uuid.UUID      `json:"id"`
	ActorUserID *uuid.UUID     `json:"actor_user_id,omitempty"`
	ActorEmail  string         `json:"actor_email,omitempty"`
	Action      string         `json:"action"`
	TargetType  string         `json:"target_type"`
	TargetID    string         `json:"target_id"`
	Details     map[string]any `json:"details"`
	CreatedAt   time.Time      `json:"created_at"`
}
