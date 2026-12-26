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
	AuthTypeCodexOAuth   = "codex_oauth"
)

func ValidAuthType(v string) bool {
	switch v {
	case AuthTypeAPIKey, AuthTypeNone, AuthTypeCustomHeader, AuthTypeCodexOAuth:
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

	BYOKModeAuto       = "auto"
	BYOKModeSharedOnly = "shared_only"
	BYOKModeOnly       = "byok_only"

	AdminNetworkSamePort     = "same_port"
	AdminNetworkInternalOnly = "internal_only"
	AdminNetworkSeparatePort = "separate_port"
)

// Permission identifiers.
const (
	PermAll                     = "*"
	PermSelfKeys                = "self.keys"
	PermSelfUsage               = "self.usage"
	PermSelfBYOK                = "self.byok"
	PermSelfPlayground          = "self.playground"
	PermAdminSettings           = "admin.settings"
	PermAdminUpdate             = "admin.update"
	PermAdminProviders          = "admin.providers"
	PermAdminModels             = "admin.models"
	PermAdminUsers              = "admin.users"
	PermAdminGroups             = "admin.groups"
	PermAdminBilling            = "admin.billing"
	PermAdminLogsMetadata       = "admin.logs.metadata"
	PermAdminLogsBody           = "admin.logs.body"
	PermAdminLogsScopedMetadata = "admin.logs.scoped.metadata"
	PermAdminLogsScopedBody     = "admin.logs.scoped.body"
	PermAdminLogsDelete         = "admin.logs.delete"
	PermAdminLogsExport         = "admin.logs.export"
)

var AllAdminPermissions = []string{
	PermAdminSettings,
	PermAdminUpdate,
	PermAdminProviders,
	PermAdminModels,
	PermAdminUsers,
	PermAdminGroups,
	PermAdminBilling,
	PermAdminLogsMetadata,
	PermAdminLogsBody,
	PermAdminLogsScopedMetadata,
	PermAdminLogsScopedBody,
	PermAdminLogsDelete,
	PermAdminLogsExport,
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

type MaskingPresets struct {
	LLMAPIKeys         bool `json:"llm_api_keys"`
	CloudKeys          bool `json:"cloud_keys"`
	BearerJWT          bool `json:"bearer_jwt"`
	PasswordAssignment bool `json:"password_assignment"`
	Email              bool `json:"email"`
	Phone              bool `json:"phone"`
}

type MaskingRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Pattern     string `json:"pattern"`
	Replacement string `json:"replacement"`
	Enabled     bool   `json:"enabled"`
}

type SMTPConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLSMode     string `json:"tls_mode"` // starttls | implicit_tls | none
	Username    string `json:"username"`
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
}

type OIDCConfig struct {
	ProviderName          string `json:"provider_name"`
	IssuerURL             string `json:"issuer_url"`
	ClientID              string `json:"client_id"`
	Scopes                string `json:"scopes"`
	RedirectURL           string `json:"redirect_url"`
	AutoCreateUsers       bool   `json:"auto_create_users"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type SAMLConfig struct {
	ProviderName    string `json:"provider_name"`
	SPEntityID      string `json:"sp_entity_id"`
	ACSURL          string `json:"acs_url"`
	IdPMetadataXML  string `json:"idp_metadata_xml"`
	IdPEntityID     string `json:"idp_entity_id"`
	IdPSSOURL       string `json:"idp_sso_url"`
	IdPCertPEM      string `json:"idp_cert_pem"`
	AttrEmail       string `json:"attr_email"`
	AttrName        string `json:"attr_name"`
	AutoCreateUsers bool   `json:"auto_create_users"`
}

type SystemSettings struct {
	SelfSignupEnabled         bool           `json:"self_signup_enabled"`
	DisplayCurrency           string         `json:"display_currency"`
	ExchangeRateMode          string         `json:"exchange_rate_mode"`
	FixedExchangeRate         string         `json:"fixed_exchange_rate"`
	AutoExchangeRate          string         `json:"auto_exchange_rate"`
	AutoExchangeRateCurrency  string         `json:"auto_exchange_rate_currency"`
	AutoExchangeRateUpdatedAt string         `json:"auto_exchange_rate_updated_at"`
	AutoExchangeRateError     string         `json:"auto_exchange_rate_error"`
	Timezone                  string         `json:"timezone"`
	Anthropic1MBetaHeader     string         `json:"anthropic_1m_beta_header"`
	LogForceEnabled           bool           `json:"log_force_enabled"`
	LogUserOptInAllowed       bool           `json:"log_user_opt_in_allowed"`
	LogSelfViewAllowed        bool           `json:"log_self_view_allowed"`
	LogSelfDeleteAllowed      bool           `json:"log_self_delete_allowed"`
	LogSelfUsageAllowed       bool           `json:"log_self_usage_allowed"`
	LogRetentionDays          int            `json:"log_retention_days"`
	MaskingEnabled            bool           `json:"masking_enabled"`
	MaskingPresets            MaskingPresets `json:"masking_presets"`
	MaskingCustomRules        []MaskingRule  `json:"masking_custom_rules"`
	LegalEnabled              bool           `json:"legal_enabled"`
	ResponsesStateTTLHours    int            `json:"responses_state_ttl_hours"`
	// Phase 3 settings
	BYOKEnabled               bool       `json:"byok_enabled"`
	TOTPEnabled               bool       `json:"totp_enabled"`
	TOTPAdminPolicy           string     `json:"totp_admin_policy"`
	TOTPUserPolicy            string     `json:"totp_user_policy"`
	DomainRestrictionEnabled  bool       `json:"domain_restriction_enabled"`
	AllowedEmailDomains       []string   `json:"allowed_email_domains"`
	EmailVerificationRequired bool       `json:"email_verification_required"`
	SMTPEnabled               bool       `json:"smtp_enabled"`
	SMTPConfig                SMTPConfig `json:"smtp_config"`
	SMTPHasPassword           bool       `json:"smtp_has_password"`
	SMTPPasswordEnc           string     `json:"-"`
	OIDCEnabled               bool       `json:"oidc_enabled"`
	OIDCConfig                OIDCConfig `json:"oidc_config"`
	OIDCHasClientSecret       bool       `json:"oidc_has_client_secret"`
	OIDCClientSecretEnc       string     `json:"-"`
	SAMLEnabled               bool       `json:"saml_enabled"`
	SAMLConfig                SAMLConfig `json:"saml_config"`
	AdminNetworkMode          string     `json:"admin_network_mode"`
	AdminSeparateAddr         string     `json:"admin_separate_addr"`
	AdminAllowedCIDRs         []string   `json:"admin_allowed_cidrs"`
	UpdateCheckEnabled        bool       `json:"update_check_enabled"`
	UpdateCheckIntervalHours  int        `json:"update_check_interval_hours"`
	UpdateChannel             string     `json:"update_channel"`
	UpdateNotifyWebhookURL    string     `json:"update_notify_webhook_url"`
	UpdateNotifyEmailEnabled  bool       `json:"update_notify_email_enabled"`
	UpdateAutoApplyEnabled    bool       `json:"update_auto_apply_enabled"`
	UpdateAutoApplyTime       string     `json:"update_auto_apply_time"`
	UpdateLastNotifiedVersion string     `json:"-"`
	UpdateLastAutoApplyDate   string     `json:"-"`
}

type PolicyGroup struct {
	ID                    uuid.UUID   `json:"id"`
	Slug                  string      `json:"slug"`
	Name                  string      `json:"name"`
	Description           string      `json:"description"`
	IsSystem              bool        `json:"is_system"`
	IsAdminGroup          bool        `json:"is_admin_group"`
	IsDefaultGroup        bool        `json:"is_default_group"`
	AllowAllModels        bool        `json:"allow_all_models"`
	AllowedModelIDs       []uuid.UUID `json:"allowed_model_ids"`
	QuotaMode             string      `json:"quota_mode"`
	QuotaLimit            int64       `json:"quota_limit"`
	ResetCycle            string      `json:"reset_cycle"`
	ResetDay              int         `json:"reset_day"`
	ResetIntervalDays     int         `json:"reset_interval_days"`
	RPMLimit              int         `json:"rpm_limit"`
	TPMLimit              int         `json:"tpm_limit"`
	Permissions           []string    `json:"permissions"`
	LogViewGroupIDs       []uuid.UUID `json:"log_view_group_ids"`
	LogForceOverride      *bool       `json:"log_force_override"`
	LogUserChoiceOverride *bool       `json:"log_user_choice_override"`
	LogSelfViewOverride   *bool       `json:"log_self_view_override"`
	LogSelfDeleteOverride *bool       `json:"log_self_delete_override"`
	LogSelfUsageOverride  *bool       `json:"log_self_usage_override"`
	CreatedAt             time.Time   `json:"created_at"`
	UpdatedAt             time.Time   `json:"updated_at"`
}

type PolicyGroupTemplate struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	QuotaMode   string   `json:"quota_mode"`
	QuotaLimit  int64    `json:"quota_limit"`
	ResetCycle  string   `json:"reset_cycle"`
	Permissions []string `json:"permissions"`
}

type AdminLogScope struct {
	AllowAll        bool
	AllowedGroupIDs []uuid.UUID
}

type User struct {
	ID                        uuid.UUID    `json:"id"`
	Email                     string       `json:"email"`
	DisplayName               string       `json:"display_name"`
	PasswordHash              string       `json:"-"`
	PolicyGroupID             uuid.UUID    `json:"policy_group_id"`
	PolicyGroup               *PolicyGroup `json:"policy_group,omitempty"`
	IsActive                  bool         `json:"is_active"`
	DataSharingEnabled        bool         `json:"data_sharing_enabled"`
	OnboardingCompleted       bool         `json:"onboarding_completed"`
	ConsentedLoggingSignature string       `json:"-"`
	TOTPEnabled               bool         `json:"totp_enabled"`
	TOTPSecretEnc             string       `json:"-"`
	TOTPPendingSecretEnc      string       `json:"-"`
	TOTPRecoveryHashes        []string     `json:"-"`
	TOTPVerifiedAt            *time.Time   `json:"totp_verified_at,omitempty"`
	ExternalIdP               string       `json:"external_idp,omitempty"`
	ExternalSubject           string       `json:"-"`
	CreatedAt                 time.Time    `json:"created_at"`
	UpdatedAt                 time.Time    `json:"updated_at"`
}

type TOTPStatus struct {
	SystemEnabled      bool   `json:"system_enabled"`
	UserEnabled        bool   `json:"user_enabled"`
	Policy             string `json:"policy"` // optional | required
	EnrollmentRequired bool   `json:"enrollment_required"`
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
	ForcedModel   string     `json:"forced_model"`
	BYOKMode      string     `json:"byok_mode"`
	SubLimitMode  string     `json:"sub_limit_mode"`
	SubLimitValue int64      `json:"sub_limit_value"`
	UsedTokens    int64      `json:"used_tokens"`
	UsedNanoUSD   int64      `json:"used_nano_usd"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type UserProviderKey struct {
	ID                   uuid.UUID  `json:"id"`
	UserID               uuid.UUID  `json:"user_id"`
	Name                 string     `json:"name"`
	AdapterType          string     `json:"adapter_type"`
	BaseURL              string     `json:"base_url"`
	AuthType             string     `json:"auth_type"`
	KeyPrefix            string     `json:"key_prefix"`
	EncryptedCredentials string     `json:"-"`
	AllowedModels        []string   `json:"allowed_models"`
	PreferBYOK           bool       `json:"prefer_byok"`
	Enabled              bool       `json:"enabled"`
	LastUsedAt           *time.Time `json:"last_used_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

type InviteLink struct {
	ID                  uuid.UUID  `json:"id"`
	Code                string     `json:"code"`
	CreatedBy           *uuid.UUID `json:"created_by,omitempty"`
	CreatorEmail        string     `json:"creator_email,omitempty"`
	PolicyGroupID       uuid.UUID  `json:"policy_group_id"`
	PolicyGroupName     string     `json:"policy_group_name,omitempty"`
	InitialTopupTokens  int64      `json:"initial_topup_tokens"`
	InitialTopupNanoUSD int64      `json:"initial_topup_nano_usd"`
	InvitedEmail        string     `json:"invited_email"`
	Memo                string     `json:"memo"`
	MaxUses             int        `json:"max_uses"`
	UsedCount           int        `json:"used_count"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	RevokedAt           *time.Time `json:"revoked_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
}

type AuthChallenge struct {
	ID            string         `json:"id"`
	ChallengeType string         `json:"challenge_type"`
	UserID        *uuid.UUID     `json:"user_id,omitempty"`
	TargetEmail   string         `json:"target_email"`
	Payload       map[string]any `json:"payload"`
	ExpiresAt     time.Time      `json:"expires_at"`
	ConsumedAt    *time.Time     `json:"consumed_at,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
}

type ProviderInstance struct {
	ID                   uuid.UUID         `json:"id"`
	Name                 string            `json:"name"`
	AdapterType          string            `json:"adapter_type"`
	BaseURL              string            `json:"base_url"`
	AuthType             string            `json:"auth_type"`
	EncryptedCredentials string            `json:"-"`
	HasCredentials       bool              `json:"has_credentials"`
	KeyCount             int               `json:"key_count"`
	KeyPoolHints         []string          `json:"key_pool_hints,omitempty"`
	ExtraHeaders         map[string]string `json:"extra_headers"`
	Enabled              bool              `json:"enabled"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

// PricingTier overrides token rates once the request's input (prompt) token
// count reaches MinPromptTokens. Zero rate fields inherit the model's base rate.
type PricingTier struct {
	MinPromptTokens          int64 `json:"min_prompt_tokens"`
	InputNanoUSDPerMTok      int64 `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok     int64 `json:"output_nano_usd_per_mtok"`
	CacheReadNanoUSDPerMTok  int64 `json:"cache_read_nano_usd_per_mtok"`
	CacheWriteNanoUSDPerMTok int64 `json:"cache_write_nano_usd_per_mtok"`
	ReasoningNanoUSDPerMTok  int64 `json:"reasoning_nano_usd_per_mtok"`
	EmbeddingNanoUSDPerMTok  int64 `json:"embedding_nano_usd_per_mtok"`
}

type UpstreamModel struct {
	ID                              uuid.UUID     `json:"id"`
	ProviderInstanceID              uuid.UUID     `json:"provider_instance_id"`
	ProviderName                    string        `json:"provider_name,omitempty"`
	AdapterType                     string        `json:"adapter_type,omitempty"`
	UpstreamModelID                 string        `json:"upstream_model_id"`
	DisplayName                     string        `json:"display_name"`
	PricingVersion                  int           `json:"pricing_version"`
	InputNanoUSDPerMTok             int64         `json:"input_nano_usd_per_mtok"`
	OutputNanoUSDPerMTok            int64         `json:"output_nano_usd_per_mtok"`
	CacheReadNanoUSDPerMTok         int64         `json:"cache_read_nano_usd_per_mtok"`
	CacheWriteNanoUSDPerMTok        int64         `json:"cache_write_nano_usd_per_mtok"`
	ReasoningNanoUSDPerMTok         int64         `json:"reasoning_nano_usd_per_mtok"`
	EmbeddingNanoUSDPerMTok         int64         `json:"embedding_nano_usd_per_mtok"`
	PricingTiers                    []PricingTier `json:"pricing_tiers"`
	SupportedReasoningEfforts       []string      `json:"supported_reasoning_efforts"`
	DefaultReasoningEffort          string        `json:"default_reasoning_effort"`
	LongContextThresholdTokens      int64         `json:"long_context_threshold_tokens"`
	LongContextInputNanoUSDPerMTok  int64         `json:"long_context_input_nano_usd_per_mtok"`
	LongContextOutputNanoUSDPerMTok int64         `json:"long_context_output_nano_usd_per_mtok"`
	Enabled                         bool          `json:"enabled"`
	CreatedAt                       time.Time     `json:"created_at"`
	UpdatedAt                       time.Time     `json:"updated_at"`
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
	BodyLogged         bool       `json:"body_logged"`
	BodyLogReason      string     `json:"body_log_reason"`
	BodyObjectKey      string     `json:"-"`
	BodyMasked         bool       `json:"body_masked"`
	BodyExpiresAt      *time.Time `json:"body_expires_at,omitempty"`
	BodyExpiredAt      *time.Time `json:"body_expired_at,omitempty"`
	BodyHardDeletedAt  *time.Time `json:"body_hard_deleted_at,omitempty"`
	UserDeletedAt      *time.Time `json:"user_deleted_at,omitempty"`
	IsBYOK             bool       `json:"is_byok"`
	BYOKKeyID          *uuid.UUID `json:"byok_key_id,omitempty"`
	FallbackAttempts   int        `json:"fallback_attempts"`
	SessionID          string     `json:"session_id,omitempty"`
	SessionSource      string     `json:"session_source,omitempty"`
	ResponseID         string     `json:"response_id,omitempty"`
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

type EffectiveLoggingPolicy struct {
	ForceLogging       bool   `json:"force_logging"`
	UserChoiceAllowed  bool   `json:"user_choice_allowed"`
	DataSharingEnabled bool   `json:"data_sharing_enabled"`
	ShouldLog          bool   `json:"should_log"`
	Reason             string `json:"reason"`
	SelfViewAllowed    bool   `json:"self_view_allowed"`
	SelfDeleteAllowed  bool   `json:"self_delete_allowed"`
	SelfUsageAllowed   bool   `json:"self_usage_allowed"`
	RetentionDays      int    `json:"retention_days"`
	MaskingEnabled     bool   `json:"masking_enabled"`
}

type LegalTranslation struct {
	Title     string `json:"title"`
	ContentMD string `json:"content_md"`
}

type LegalDocument struct {
	ID           uuid.UUID                   `json:"id"`
	Slug         string                      `json:"slug"`
	DocType      string                      `json:"doc_type"`
	Version      int                         `json:"version"`
	IsRequired   bool                        `json:"is_required"`
	Enabled      bool                        `json:"enabled"`
	DisplayOrder int                         `json:"display_order"`
	Translations map[string]LegalTranslation `json:"translations"`
	PublishedAt  time.Time                   `json:"published_at"`
	CreatedAt    time.Time                   `json:"created_at"`
	UpdatedAt    time.Time                   `json:"updated_at"`
}

type UserLegalConsent struct {
	ID                    uuid.UUID `json:"id"`
	UserID                uuid.UUID `json:"user_id"`
	DocumentID            uuid.UUID `json:"document_id"`
	DocumentSlug          string    `json:"document_slug"`
	DocumentVersion       int       `json:"document_version"`
	Locale                string    `json:"locale"`
	LoggingPolicySnapshot string    `json:"logging_policy_snapshot"`
	ConsentedAt           time.Time `json:"consented_at"`
}

type LegalConsentStatus struct {
	LegalEnabled           bool            `json:"legal_enabled"`
	RequiresConsent        bool            `json:"requires_consent"`
	Reason                 string          `json:"reason"`
	PendingDocuments       []LegalDocument `json:"pending_documents"`
	LoggingPolicySignature string          `json:"logging_policy_signature,omitempty"`
}

type LoggingSummary struct {
	ForceLogging      bool `json:"force_logging"`
	UserChoiceAllowed bool `json:"user_choice_allowed"`
	RetentionDays     int  `json:"retention_days"`
	MaskingEnabled    bool `json:"masking_enabled"`
	SoftDeleteNotice  bool `json:"soft_delete_notice"`
}

type StoredConversationPayload struct {
	RequestID       string    `json:"request_id"`
	IngressProtocol string    `json:"ingress_protocol"`
	EgressProtocol  string    `json:"egress_protocol,omitempty"`
	RequestedModel  string    `json:"requested_model"`
	Stream          bool      `json:"stream"`
	Aborted         bool      `json:"aborted"`
	Masked          bool      `json:"masked"`
	RequestBody     string    `json:"request_body"`
	ResponseBody    string    `json:"response_body"`
	CanonicalJSON   string    `json:"canonical_json,omitempty"`
	RecordedAt      time.Time `json:"recorded_at"`
}
