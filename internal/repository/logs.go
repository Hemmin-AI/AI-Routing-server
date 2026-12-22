package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type LogRepo struct {
	pool *pgxpool.Pool
}

func NewLogRepo(pool *pgxpool.Pool) *LogRepo {
	return &LogRepo{pool: pool}
}

type LogFilter struct {
	UserID             *uuid.UUID
	APIKeyID           *uuid.UUID
	NoAPIKey           *bool // true: only playground/session calls with no API key; false: only API-key calls.
	KeyQuery           string
	PolicyGroupID      *uuid.UUID
	ProviderInstanceID *uuid.UUID
	IngressProtocol    string
	Model              string
	Status             string
	IsBYOK             *bool
	IncludeSoftDeleted *bool // Admin only; ListUserLogs always excludes soft-deleted.
	OnlySuccess        bool
	MinCostNanoUSD     *int64
	MaxCostNanoUSD     *int64
	From               *time.Time
	To                 *time.Time
	Scope              *domain.AdminLogScope
	SessionID          string
	Limit              int
	Offset             int
}

// UserLogDTO strictly excludes provider_instance_id, provider_name, upstream_model_id, and admin fields.
type UserLogDTO struct {
	ID               uuid.UUID  `json:"id"`
	RequestID        string     `json:"request_id"`
	APIKeyID         *uuid.UUID `json:"api_key_id,omitempty"`
	APIKeyName       string     `json:"api_key_name,omitempty"`
	APIKeyPrefix     string     `json:"api_key_prefix,omitempty"`
	Ingress          string     `json:"ingress_protocol"`
	RequestedModel   string     `json:"requested_model"`
	Context1M        bool       `json:"context_1m"`
	IsStreaming      bool       `json:"is_streaming"`
	IsBYOK           bool       `json:"is_byok"`
	Status           string     `json:"status"`
	HTTPStatus       int        `json:"http_status"`
	UsageStatus      string     `json:"usage_status"`
	InputTokens      int64      `json:"input_tokens"`
	OutputTokens     int64      `json:"output_tokens"`
	CacheReadTokens  int64      `json:"cache_read_tokens"`
	CacheWriteTokens int64      `json:"cache_write_tokens"`
	ReasoningTokens  int64      `json:"reasoning_tokens"`
	TotalTokens      int64      `json:"total_tokens"`
	CostNanoUSD      int64      `json:"cost_nano_usd"`
	LatencyMS        int        `json:"latency_ms"`
	BodyLogged       bool       `json:"body_logged"`
	BodyMasked       bool       `json:"body_masked"`
	BodyExpired      bool       `json:"body_expired"`
	SessionID        string     `json:"session_id,omitempty"`
	SessionSource    string     `json:"session_source,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

func (r *LogRepo) InsertRequestLog(ctx context.Context, l domain.RequestLog) error {
	if l.ID == uuid.Nil {
		l.ID = uuid.New()
	}
	if l.UsageStatus == "" {
		l.UsageStatus = "settled"
	}
	if l.BodyLogReason == "" {
		l.BodyLogReason = "disabled"
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO request_logs (
			id, request_id, user_id, api_key_id, ingress_protocol, egress_protocol,
			requested_model, virtual_model_name, provider_instance_id, provider_name, upstream_model_id,
			context_1m, is_streaming, status, http_status, error_code, usage_status,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			total_tokens, cost_nano_usd, pricing_version, latency_ms,
			body_logged, body_log_reason, body_object_key, body_masked, body_expires_at,
			is_byok, byok_key_id, fallback_attempts, session_id, session_source, response_id
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,
			$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,$37
		)
	`, l.ID, l.RequestID, l.UserID, l.APIKeyID, l.IngressProtocol, l.EgressProtocol,
		l.RequestedModel, l.VirtualModelName, l.ProviderInstanceID, l.ProviderName, l.UpstreamModelID,
		l.Context1M, l.IsStreaming, l.Status, l.HTTPStatus, l.ErrorCode, l.UsageStatus,
		l.InputTokens, l.OutputTokens, l.CacheReadTokens, l.CacheWriteTokens, l.ReasoningTokens,
		l.TotalTokens, l.CostNanoUSD, l.PricingVersion, l.LatencyMS,
		l.BodyLogged, l.BodyLogReason, l.BodyObjectKey, l.BodyMasked, l.BodyExpiresAt,
		l.IsBYOK, l.BYOKKeyID, l.FallbackAttempts, l.SessionID, l.SessionSource, l.ResponseID,
	)
	return mapPGError(err)
}

// ListUserLogs returns logs scoped strictly to sessionUserID (excluding user soft-deleted rows).
// If filter.APIKeyID is provided and does not belong to sessionUserID, it returns domain.ErrNotFound.
func (r *LogRepo) ListUserLogs(ctx context.Context, sessionUserID uuid.UUID, f LogFilter) ([]UserLogDTO, int64, error) {
	if f.APIKeyID != nil {
		var owner uuid.UUID
		err := r.pool.QueryRow(ctx, "SELECT user_id FROM api_keys WHERE id = $1", *f.APIKeyID).Scan(&owner)
		if err != nil {
			return nil, 0, mapPGError(err)
		}
		if owner != sessionUserID {
			return nil, 0, domain.ErrNotFound
		}
	}

	f.UserID = &sessionUserID
	f.PolicyGroupID = nil
	f.ProviderInstanceID = nil
	f.Scope = nil
	whereSQL, args := buildLogWhereWithSoftDelete(f, true)

	var total int64
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM request_logs l "+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := clampLimit(f.Limit)
	offset := max(0, f.Offset)
	argsWithPage := append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT l.id, l.request_id, l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.requested_model, l.context_1m, l.is_streaming, l.is_byok,
		       l.status, l.http_status, l.usage_status,
		       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens,
		       l.reasoning_tokens, l.total_tokens, l.cost_nano_usd,
		       l.latency_ms, l.body_logged, l.body_masked,
		       (l.body_expired_at IS NOT NULL OR l.body_hard_deleted_at IS NOT NULL), l.created_at,
		       l.session_id, l.session_source
		FROM request_logs l
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, len(args)+1, len(args)+2)

	rows, err := r.pool.Query(ctx, query, argsWithPage...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []UserLogDTO{}
	for rows.Next() {
		var d UserLogDTO
		if err := rows.Scan(
			&d.ID, &d.RequestID, &d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
			&d.Ingress, &d.RequestedModel, &d.Context1M, &d.IsStreaming, &d.IsBYOK,
			&d.Status, &d.HTTPStatus, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens,
			&d.ReasoningTokens, &d.TotalTokens, &d.CostNanoUSD,
			&d.LatencyMS, &d.BodyLogged, &d.BodyMasked, &d.BodyExpired, &d.CreatedAt,
			&d.SessionID, &d.SessionSource,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

// GetUserLogByID returns one user-visible log metadata row scoped strictly to
// sessionUserID, using the same field set as ListUserLogs (no upstream/provider
// routing metadata).
func (r *LogRepo) GetUserLogByID(ctx context.Context, logID, sessionUserID uuid.UUID) (UserLogDTO, error) {
	var d UserLogDTO
	err := r.pool.QueryRow(ctx, `
		SELECT l.id, l.request_id, l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.requested_model, l.context_1m, l.is_streaming, l.is_byok,
		       l.status, l.http_status, l.usage_status,
		       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens,
		       l.reasoning_tokens, l.total_tokens, l.cost_nano_usd,
		       l.latency_ms, l.body_logged, l.body_masked,
		       (l.body_expired_at IS NOT NULL OR l.body_hard_deleted_at IS NOT NULL), l.created_at,
		       l.session_id, l.session_source
		FROM request_logs l
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		WHERE l.id = $1 AND l.user_id = $2 AND l.user_deleted_at IS NULL
	`, logID, sessionUserID).Scan(
		&d.ID, &d.RequestID, &d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
		&d.Ingress, &d.RequestedModel, &d.Context1M, &d.IsStreaming, &d.IsBYOK,
		&d.Status, &d.HTTPStatus, &d.UsageStatus,
		&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens,
		&d.ReasoningTokens, &d.TotalTokens, &d.CostNanoUSD,
		&d.LatencyMS, &d.BodyLogged, &d.BodyMasked, &d.BodyExpired, &d.CreatedAt,
		&d.SessionID, &d.SessionSource,
	)
	return d, mapPGError(err)
}

func (r *LogRepo) GetUserLogForBody(ctx context.Context, logID, sessionUserID uuid.UUID) (domain.RequestLog, error) {
	var d domain.RequestLog
	err := r.pool.QueryRow(ctx, `
		SELECT id, request_id, user_id, ingress_protocol, requested_model,
		       body_logged, body_object_key, body_masked, body_expired_at, body_hard_deleted_at
		FROM request_logs
		WHERE id = $1 AND user_id = $2 AND user_deleted_at IS NULL
	`, logID, sessionUserID).Scan(
		&d.ID, &d.RequestID, &d.UserID, &d.IngressProtocol, &d.RequestedModel,
		&d.BodyLogged, &d.BodyObjectKey, &d.BodyMasked, &d.BodyExpiredAt, &d.BodyHardDeletedAt,
	)
	return d, mapPGError(err)
}

func (r *LogRepo) SoftDeleteUserLog(ctx context.Context, logID, sessionUserID uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE request_logs
		SET user_deleted_at = now()
		WHERE id = $1 AND user_id = $2 AND user_deleted_at IS NULL
	`, logID, sessionUserID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *LogRepo) GetAdminLogByID(ctx context.Context, logID uuid.UUID) (domain.RequestLog, error) {
	return r.GetAdminLogByIDScoped(ctx, logID, domain.AdminLogScope{AllowAll: true})
}

func (r *LogRepo) GetAdminLogByIDScoped(ctx context.Context, logID uuid.UUID, scope domain.AdminLogScope) (domain.RequestLog, error) {
	var d domain.RequestLog
	if !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		return d, domain.ErrNotFound
	}
	var err error
	baseSQL := `
		SELECT l.id, l.request_id, l.user_id, COALESCE(u.email, ''),
		       l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.egress_protocol, l.requested_model, l.virtual_model_name,
		       l.provider_instance_id, l.provider_name, l.upstream_model_id,
		       l.context_1m, l.is_streaming, l.status, l.http_status, l.error_code, l.usage_status,
		       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens, l.reasoning_tokens,
		       l.total_tokens, l.cost_nano_usd, l.pricing_version, l.latency_ms,
		       l.body_logged, l.body_log_reason, l.body_object_key, l.body_masked,
		       l.body_expires_at, l.body_expired_at, l.body_hard_deleted_at, l.user_deleted_at,
		       l.is_byok, l.byok_key_id, l.fallback_attempts, l.session_id, l.session_source,
		       l.created_at
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
	`
	if scope.AllowAll {
		err = r.pool.QueryRow(ctx, baseSQL+" WHERE l.id = $1", logID).Scan(
			&d.ID, &d.RequestID, &d.UserID, &d.UserEmail,
			&d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
			&d.IngressProtocol, &d.EgressProtocol, &d.RequestedModel, &d.VirtualModelName,
			&d.ProviderInstanceID, &d.ProviderName, &d.UpstreamModelID,
			&d.Context1M, &d.IsStreaming, &d.Status, &d.HTTPStatus, &d.ErrorCode, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens, &d.ReasoningTokens,
			&d.TotalTokens, &d.CostNanoUSD, &d.PricingVersion, &d.LatencyMS,
			&d.BodyLogged, &d.BodyLogReason, &d.BodyObjectKey, &d.BodyMasked,
			&d.BodyExpiresAt, &d.BodyExpiredAt, &d.BodyHardDeletedAt, &d.UserDeletedAt,
			&d.IsBYOK, &d.BYOKKeyID, &d.FallbackAttempts, &d.SessionID, &d.SessionSource,
			&d.CreatedAt,
		)
	} else {
		err = r.pool.QueryRow(ctx, baseSQL+" WHERE l.id = $1 AND u.policy_group_id = ANY($2)", logID, scope.AllowedGroupIDs).Scan(
			&d.ID, &d.RequestID, &d.UserID, &d.UserEmail,
			&d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
			&d.IngressProtocol, &d.EgressProtocol, &d.RequestedModel, &d.VirtualModelName,
			&d.ProviderInstanceID, &d.ProviderName, &d.UpstreamModelID,
			&d.Context1M, &d.IsStreaming, &d.Status, &d.HTTPStatus, &d.ErrorCode, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens, &d.ReasoningTokens,
			&d.TotalTokens, &d.CostNanoUSD, &d.PricingVersion, &d.LatencyMS,
			&d.BodyLogged, &d.BodyLogReason, &d.BodyObjectKey, &d.BodyMasked,
			&d.BodyExpiresAt, &d.BodyExpiredAt, &d.BodyHardDeletedAt, &d.UserDeletedAt,
			&d.IsBYOK, &d.BYOKKeyID, &d.FallbackAttempts, &d.SessionID, &d.SessionSource,
			&d.CreatedAt,
		)
	}
	return d, mapPGError(err)
}

func (r *LogRepo) ListAdminLogs(ctx context.Context, f LogFilter) ([]domain.RequestLog, int64, error) {
	if f.Scope != nil && !f.Scope.AllowAll && len(f.Scope.AllowedGroupIDs) == 0 {
		return []domain.RequestLog{}, 0, nil
	}
	excludeSoftDeleted := f.IncludeSoftDeleted != nil && !*f.IncludeSoftDeleted
	whereSQL, args := buildLogWhereWithSoftDelete(f, excludeSoftDeleted)

	var total int64
	countSQL := `
		SELECT COUNT(*)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
	` + whereSQL
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := clampLimit(f.Limit)
	offset := max(0, f.Offset)
	argsWithPage := append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT l.id, l.request_id, l.user_id, COALESCE(u.email, ''),
		       l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.egress_protocol, l.requested_model, l.virtual_model_name,
		       l.provider_instance_id, l.provider_name, l.upstream_model_id,
		       l.context_1m, l.is_streaming, l.status, l.http_status, l.error_code, l.usage_status,
		       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens, l.reasoning_tokens,
		       l.total_tokens, l.cost_nano_usd, l.pricing_version, l.latency_ms,
		       l.body_logged, l.body_log_reason, l.body_object_key, l.body_masked,
		       l.body_expires_at, l.body_expired_at, l.body_hard_deleted_at, l.user_deleted_at,
		       l.is_byok, l.byok_key_id, l.fallback_attempts, l.session_id, l.session_source,
		       l.created_at
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, len(args)+1, len(args)+2)

	rows, err := r.pool.Query(ctx, query, argsWithPage...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []domain.RequestLog{}
	for rows.Next() {
		var d domain.RequestLog
		if err := rows.Scan(
			&d.ID, &d.RequestID, &d.UserID, &d.UserEmail,
			&d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
			&d.IngressProtocol, &d.EgressProtocol, &d.RequestedModel, &d.VirtualModelName,
			&d.ProviderInstanceID, &d.ProviderName, &d.UpstreamModelID,
			&d.Context1M, &d.IsStreaming, &d.Status, &d.HTTPStatus, &d.ErrorCode, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens, &d.ReasoningTokens,
			&d.TotalTokens, &d.CostNanoUSD, &d.PricingVersion, &d.LatencyMS,
			&d.BodyLogged, &d.BodyLogReason, &d.BodyObjectKey, &d.BodyMasked,
			&d.BodyExpiresAt, &d.BodyExpiredAt, &d.BodyHardDeletedAt, &d.UserDeletedAt,
			&d.IsBYOK, &d.BYOKKeyID, &d.FallbackAttempts, &d.SessionID, &d.SessionSource,
			&d.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

// ListLogsForExport returns recorded conversation logs eligible for JSONL dataset export.
func (r *LogRepo) ListLogsForExport(ctx context.Context, f LogFilter, maxRows int) ([]domain.RequestLog, error) {
	if maxRows <= 0 || maxRows > 10000 {
		maxRows = 5000
	}
	if f.Scope != nil && !f.Scope.AllowAll && len(f.Scope.AllowedGroupIDs) == 0 {
		return []domain.RequestLog{}, nil
	}
	excludeSoftDeleted := f.IncludeSoftDeleted != nil && !*f.IncludeSoftDeleted
	whereSQL, args := buildLogWhereWithSoftDelete(f, excludeSoftDeleted)
	if whereSQL == "" {
		whereSQL = "WHERE l.body_logged = true AND l.body_object_key <> '' AND l.body_expired_at IS NULL AND l.body_hard_deleted_at IS NULL"
	} else {
		whereSQL += " AND l.body_logged = true AND l.body_object_key <> '' AND l.body_expired_at IS NULL AND l.body_hard_deleted_at IS NULL"
	}
	args = append(args, maxRows)
	query := fmt.Sprintf(`
		SELECT l.id, l.request_id, l.user_id, COALESCE(u.email, ''),
		       l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.egress_protocol, l.requested_model, l.virtual_model_name,
		       l.provider_instance_id, l.provider_name, l.upstream_model_id,
		       l.context_1m, l.is_streaming, l.status, l.http_status, l.error_code, l.usage_status,
		       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens, l.reasoning_tokens,
		       l.total_tokens, l.cost_nano_usd, l.pricing_version, l.latency_ms,
		       l.body_logged, l.body_log_reason, l.body_object_key, l.body_masked,
		       l.body_expires_at, l.body_expired_at, l.body_hard_deleted_at, l.user_deleted_at,
		       l.is_byok, l.byok_key_id, l.fallback_attempts, l.session_id, l.session_source,
		       l.created_at
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at ASC
		LIMIT $%d
	`, whereSQL, len(args))

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.RequestLog{}
	for rows.Next() {
		var d domain.RequestLog
		if err := rows.Scan(
			&d.ID, &d.RequestID, &d.UserID, &d.UserEmail,
			&d.APIKeyID, &d.APIKeyName, &d.APIKeyPrefix,
			&d.IngressProtocol, &d.EgressProtocol, &d.RequestedModel, &d.VirtualModelName,
			&d.ProviderInstanceID, &d.ProviderName, &d.UpstreamModelID,
			&d.Context1M, &d.IsStreaming, &d.Status, &d.HTTPStatus, &d.ErrorCode, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens, &d.ReasoningTokens,
			&d.TotalTokens, &d.CostNanoUSD, &d.PricingVersion, &d.LatencyMS,
			&d.BodyLogged, &d.BodyLogReason, &d.BodyObjectKey, &d.BodyMasked,
			&d.BodyExpiresAt, &d.BodyExpiredAt, &d.BodyHardDeletedAt, &d.UserDeletedAt,
			&d.IsBYOK, &d.BYOKKeyID, &d.FallbackAttempts, &d.SessionID, &d.SessionSource,
			&d.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}

type ExpiredBodyRef struct {
	LogID     uuid.UUID
	ObjectKey string
}

// HardDeleteCandidates returns conversation body references authorized for
// permanent deletion without clearing request_logs pointers yet. Callers must
// delete each object from BodyStore and then call MarkBodiesHardDeleted only
// for the objects that were actually deleted, so failures remain retryable.
func (r *LogRepo) HardDeleteCandidates(ctx context.Context, logIDs []uuid.UUID, scope domain.AdminLogScope) ([]ExpiredBodyRef, error) {
	if len(logIDs) == 0 {
		return nil, nil
	}
	if !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		return nil, nil
	}
	var (
		rows interface {
			Next() bool
			Scan(dest ...any) error
			Err() error
			Close()
		}
		err error
	)
	if scope.AllowAll {
		rows, err = r.pool.Query(ctx, `
			SELECT id, body_object_key
			FROM request_logs
			WHERE id = ANY($1) AND body_logged = true AND body_object_key <> ''
		`, logIDs)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT l.id, l.body_object_key
			FROM request_logs l
			JOIN users u ON u.id = l.user_id
			WHERE l.id = ANY($1) AND u.policy_group_id = ANY($2)
			  AND l.body_logged = true AND l.body_object_key <> ''
		`, logIDs, scope.AllowedGroupIDs)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []ExpiredBodyRef
	for rows.Next() {
		var ref ExpiredBodyRef
		if err := rows.Scan(&ref.LogID, &ref.ObjectKey); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// MarkBodiesHardDeleted clears body pointers only for logs whose BodyStore
// objects have been confirmed deleted.
func (r *LogRepo) MarkBodiesHardDeleted(ctx context.Context, logIDs []uuid.UUID) error {
	_, err := r.MarkBodiesHardDeletedWithCount(ctx, logIDs)
	return err
}

// MarkBodiesHardDeletedWithCount is MarkBodiesHardDeleted returning the number
// of purged response_states rows.
func (r *LogRepo) MarkBodiesHardDeletedWithCount(ctx context.Context, logIDs []uuid.UUID) (int64, error) {
	if len(logIDs) == 0 {
		return 0, nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Purge continuable Responses transcripts tied to the hard-deleted logs.
	stateTag, err := tx.Exec(ctx, `
		DELETE FROM response_states rs
		USING request_logs l
		WHERE l.id = ANY($1) AND l.response_id <> '' AND rs.response_id = l.response_id
	`, logIDs)
	if err != nil {
		return 0, mapPGError(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE request_logs
		SET body_logged = false, body_object_key = '', body_hard_deleted_at = now()
		WHERE id = ANY($1) AND body_logged = true
	`, logIDs); err != nil {
		return 0, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapPGError(err)
	}
	return stateTag.RowsAffected(), nil
}

// LogPurgeFilter selects request_logs for administrative purging.
type LogPurgeFilter struct {
	From      *time.Time
	To        *time.Time
	UserID    *uuid.UUID
	SessionID string
	Scope     domain.AdminLogScope
}

// LogPurgeStats reports how many records a purge would affect.
type LogPurgeStats struct {
	RequestLogs    int64 `json:"request_logs"`
	Bodies         int64 `json:"bodies"`
	ResponseStates int64 `json:"response_states"`
}

func logPurgeWhere(f LogPurgeFilter) (string, []any, bool) {
	if !f.Scope.AllowAll && len(f.Scope.AllowedGroupIDs) == 0 {
		return "", nil, false
	}
	lf := LogFilter{
		Scope:     &f.Scope,
		From:      f.From,
		To:        f.To,
		UserID:    f.UserID,
		SessionID: f.SessionID,
	}
	where, args := buildLogWhereWithSoftDelete(lf, false)
	return where, args, true
}

func andWhere(where, cond string) string {
	if where == "" {
		return "WHERE " + cond
	}
	return where + " AND " + cond
}

// CountPurgeTargets counts request logs, stored conversation bodies, and
// response states that match the purge filter.
func (r *LogRepo) CountPurgeTargets(ctx context.Context, f LogPurgeFilter) (LogPurgeStats, error) {
	where, args, ok := logPurgeWhere(f)
	if !ok {
		return LogPurgeStats{}, nil
	}
	base := `
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
	` + where

	var s LogPurgeStats
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) "+base, args...).Scan(&s.RequestLogs); err != nil {
		return s, err
	}
	if err := r.pool.QueryRow(ctx,
		"SELECT COUNT(*) "+base+func() string {
			if where == "" {
				return " WHERE l.body_logged = true AND l.body_object_key <> ''"
			}
			return " AND l.body_logged = true AND l.body_object_key <> ''"
		}(), args...,
	).Scan(&s.Bodies); err != nil {
		return s, err
	}
	stateWhere := andWhere(where, "l.response_id <> ''")
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM response_states rs
		WHERE rs.response_id IN (
			SELECT l.response_id
			FROM request_logs l
			LEFT JOIN users u ON u.id = l.user_id
			LEFT JOIN api_keys k ON k.id = l.api_key_id
			`+stateWhere+`
		)
	`, args...).Scan(&s.ResponseStates); err != nil {
		return s, err
	}
	return s, nil
}

// ListPurgeBatch returns up to limit log IDs matching the purge filter, in
// chronological order, along with their stored body object keys. In "bodies"
// mode only logs that still have a stored body object are returned.
func (r *LogRepo) ListPurgeBatch(ctx context.Context, f LogPurgeFilter, mode string, limit int) ([]ExpiredBodyRef, error) {
	where, args, ok := logPurgeWhere(f)
	if !ok {
		return nil, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	clauses := make([]string, 0, 3)
	if where != "" {
		clauses = append(clauses, strings.TrimPrefix(where, "WHERE "))
	}
	if mode == "bodies" {
		clauses = append(clauses, "l.body_logged = true", "l.body_object_key <> ''")
	}
	whereSQL := ""
	if len(clauses) > 0 {
		whereSQL = "WHERE " + strings.Join(clauses, " AND ")
	}
	args = append(args, limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT l.id,
		       CASE WHEN l.body_logged = true AND l.body_object_key <> '' THEN l.body_object_key ELSE '' END
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at ASC, l.id ASC
		LIMIT $%d
	`, whereSQL, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []ExpiredBodyRef
	for rows.Next() {
		var ref ExpiredBodyRef
		if err := rows.Scan(&ref.LogID, &ref.ObjectKey); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// DeleteRequestLogsByIDs permanently deletes request_logs rows and their linked
// response_states records. It returns the deleted log and response state counts.
func (r *LogRepo) DeleteRequestLogsByIDs(ctx context.Context, logIDs []uuid.UUID) (int64, int64, error) {
	if len(logIDs) == 0 {
		return 0, 0, nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	stateTag, err := tx.Exec(ctx, `
		DELETE FROM response_states rs
		USING request_logs l
		WHERE l.id = ANY($1) AND l.response_id <> '' AND rs.response_id = l.response_id
	`, logIDs)
	if err != nil {
		return 0, 0, mapPGError(err)
	}
	logTag, err := tx.Exec(ctx, `DELETE FROM request_logs WHERE id = ANY($1)`, logIDs)
	if err != nil {
		return 0, 0, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, mapPGError(err)
	}
	return logTag.RowsAffected(), stateTag.RowsAffected(), nil
}

// HardDeleteBodies is retained as a compatibility helper returning the
// authorized body references without mutating database pointers.
func (r *LogRepo) HardDeleteBodies(ctx context.Context, logIDs []uuid.UUID, scope domain.AdminLogScope) ([]ExpiredBodyRef, error) {
	return r.HardDeleteCandidates(ctx, logIDs, scope)
}

func (r *LogRepo) ListExpiredBodyLogs(ctx context.Context, retentionDays int, limit int) ([]ExpiredBodyRef, error) {
	if limit <= 0 {
		limit = 500
	}
	var (
		rows interface {
			Next() bool
			Scan(dest ...any) error
			Err() error
			Close()
		}
		err error
	)
	if retentionDays > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
		rows, err = r.pool.Query(ctx, `
			SELECT id, body_object_key
			FROM request_logs
			WHERE body_logged = true
			  AND body_expired_at IS NULL
			  AND body_hard_deleted_at IS NULL
			  AND (
			      (body_expires_at IS NOT NULL AND body_expires_at <= now())
			      OR created_at <= $1
			  )
			ORDER BY created_at ASC
			LIMIT $2
		`, cutoff, limit)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT id, body_object_key
			FROM request_logs
			WHERE body_logged = true
			  AND body_expired_at IS NULL
			  AND body_hard_deleted_at IS NULL
			  AND body_expires_at IS NOT NULL
			  AND body_expires_at <= now()
			ORDER BY created_at ASC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var refs []ExpiredBodyRef
	for rows.Next() {
		var ref ExpiredBodyRef
		if err := rows.Scan(&ref.LogID, &ref.ObjectKey); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (r *LogRepo) MarkBodyExpired(ctx context.Context, logID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE request_logs
		SET body_logged = false, body_object_key = '', body_expired_at = now()
		WHERE id = $1
	`, logID)
	return mapPGError(err)
}

func (r *LogRepo) CountActiveBodyLogs(ctx context.Context) (int64, error) {
	var n int64
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM request_logs
		WHERE body_logged = true AND body_expired_at IS NULL AND body_hard_deleted_at IS NULL
	`).Scan(&n)
	return n, err
}

func (r *LogRepo) CountExpiredBodyLogs(ctx context.Context, retentionDays int) (int64, error) {
	var n int64
	var err error
	if retentionDays > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
		err = r.pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM request_logs
			WHERE body_logged = true
			  AND body_expired_at IS NULL
			  AND body_hard_deleted_at IS NULL
			  AND (
			      (body_expires_at IS NOT NULL AND body_expires_at <= now())
			      OR created_at <= $1
			  )
		`, cutoff).Scan(&n)
	} else {
		err = r.pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM request_logs
			WHERE body_logged = true
			  AND body_expired_at IS NULL
			  AND body_hard_deleted_at IS NULL
			  AND body_expires_at IS NOT NULL
			  AND body_expires_at <= now()
		`).Scan(&n)
	}
	return n, err
}

type UsageSummary struct {
	TotalRequests int64 `json:"total_requests"`
	TotalTokens   int64 `json:"total_tokens"`
	TotalNanoUSD  int64 `json:"total_nano_usd"`
}

type UsageStatsTotals struct {
	Requests         int64 `json:"requests"`
	Success          int64 `json:"success"`
	Error            int64 `json:"error"`
	Aborted          int64 `json:"aborted"`
	TotalTokens      int64 `json:"total_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	CostNanoUSD      int64 `json:"cost_nano_usd"`
}

type SessionSummary struct {
	SessionID        string    `json:"session_id"`
	SessionSource    string    `json:"session_source,omitempty"`
	FirstAt          time.Time `json:"first_at"`
	LastAt           time.Time `json:"last_at"`
	Requests         int64     `json:"requests"`
	TotalTokens      int64     `json:"total_tokens"`
	CacheReadTokens  int64     `json:"cache_read_tokens"`
	CacheWriteTokens int64     `json:"cache_write_tokens"`
	CostNanoUSD      int64     `json:"cost_nano_usd"`
	Models           []string  `json:"models"`
}

type ModelUsageStat struct {
	Model       string `json:"model"`
	Requests    int64  `json:"requests"`
	TotalTokens int64  `json:"total_tokens"`
	CostNanoUSD int64  `json:"cost_nano_usd"`
}

type OriginUsageStat struct {
	Origin      string `json:"origin"`
	Requests    int64  `json:"requests"`
	TotalTokens int64  `json:"total_tokens"`
	CostNanoUSD int64  `json:"cost_nano_usd"`
}

type UserUsageStats struct {
	Totals   UsageStatsTotals  `json:"totals"`
	ByModel  []ModelUsageStat  `json:"by_model"`
	ByOrigin []OriginUsageStat `json:"by_origin"`
}

type AdminOverviewTotals struct {
	Requests     int64 `json:"requests"`
	Success      int64 `json:"success"`
	Error        int64 `json:"error"`
	Aborted      int64 `json:"aborted"`
	TotalTokens  int64 `json:"total_tokens"`
	CostNanoUSD  int64 `json:"cost_nano_usd"`
	AvgLatencyMS int64 `json:"avg_latency_ms"`
}

type AdminOverviewTrendPoint struct {
	Bucket      time.Time `json:"bucket"`
	Requests    int64     `json:"requests"`
	Error       int64     `json:"error"`
	TotalTokens int64     `json:"total_tokens"`
	CostNanoUSD int64     `json:"cost_nano_usd"`
}

type AdminOverviewError struct {
	ID             uuid.UUID `json:"id"`
	RequestID      string    `json:"request_id"`
	CreatedAt      time.Time `json:"created_at"`
	Status         string    `json:"status"`
	HTTPStatus     int       `json:"http_status"`
	ErrorCode      string    `json:"error_code"`
	RequestedModel string    `json:"requested_model"`
	UserID         uuid.UUID `json:"user_id"`
	UserEmail      string    `json:"user_email"`
	ProviderName   string    `json:"provider_name"`
	LatencyMS      int       `json:"latency_ms"`
	CostNanoUSD    int64     `json:"cost_nano_usd"`
}

type AdminProviderUsageStat struct {
	ProviderInstanceID uuid.UUID  `json:"provider_instance_id"`
	ProviderName       string     `json:"provider_name"`
	Requests           int64      `json:"requests"`
	Errors             int64      `json:"errors"`
	LastErrorAt        *time.Time `json:"last_error_at,omitempty"`
}

type AdminOverviewStats struct {
	Totals       AdminOverviewTotals       `json:"totals"`
	Trend        []AdminOverviewTrendPoint `json:"trend"`
	ByModel      []ModelUsageStat          `json:"by_model"`
	RecentErrors []AdminOverviewError      `json:"recent_errors"`
	Providers    []AdminProviderUsageStat  `json:"providers"`
}

// GetAdminOverviewStats aggregates request logs for the admin operations
// dashboard, optionally scoped to a set of policy groups.
func (r *LogRepo) GetAdminOverviewStats(ctx context.Context, scope *domain.AdminLogScope, from, to *time.Time, granularity string) (AdminOverviewStats, error) {
	out := AdminOverviewStats{
		Trend:        []AdminOverviewTrendPoint{},
		ByModel:      []ModelUsageStat{},
		RecentErrors: []AdminOverviewError{},
		Providers:    []AdminProviderUsageStat{},
	}
	if scope != nil && !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		return out, nil
	}
	whereSQL, args := buildLogWhere(LogFilter{Scope: scope, From: from, To: to})

	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE l.status = 'success'),
		       COUNT(*) FILTER (WHERE l.status = 'error'),
		       COUNT(*) FILTER (WHERE l.status = 'aborted'),
		       COALESCE(SUM(l.total_tokens), 0),
		       COALESCE(SUM(l.cost_nano_usd), 0),
		       COALESCE(ROUND(AVG(l.latency_ms))::bigint, 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
	`+whereSQL, args...).Scan(
		&out.Totals.Requests,
		&out.Totals.Success,
		&out.Totals.Error,
		&out.Totals.Aborted,
		&out.Totals.TotalTokens,
		&out.Totals.CostNanoUSD,
		&out.Totals.AvgLatencyMS,
	); err != nil {
		return AdminOverviewStats{}, err
	}

	gran := "day"
	if granularity == "hour" {
		gran = "hour"
	}
	trendQuery := fmt.Sprintf(`
		SELECT date_trunc('%s', l.created_at) AS bucket,
		       COUNT(*),
		       COUNT(*) FILTER (WHERE l.status <> 'success'),
		       COALESCE(SUM(l.total_tokens), 0),
		       COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		%s
		GROUP BY bucket
		ORDER BY bucket ASC
	`, gran, whereSQL)
	trendRows, err := r.pool.Query(ctx, trendQuery, args...)
	if err != nil {
		return AdminOverviewStats{}, err
	}
	for trendRows.Next() {
		var pt AdminOverviewTrendPoint
		if err := trendRows.Scan(&pt.Bucket, &pt.Requests, &pt.Error, &pt.TotalTokens, &pt.CostNanoUSD); err != nil {
			trendRows.Close()
			return AdminOverviewStats{}, err
		}
		out.Trend = append(out.Trend, pt)
	}
	if err := trendRows.Err(); err != nil {
		trendRows.Close()
		return AdminOverviewStats{}, err
	}
	trendRows.Close()

	modelRows, err := r.pool.Query(ctx, `
		SELECT l.requested_model, COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
	`+whereSQL+`
		GROUP BY l.requested_model
		ORDER BY COUNT(*) DESC, COALESCE(SUM(l.total_tokens), 0) DESC, l.requested_model ASC
		LIMIT 8
	`, args...)
	if err != nil {
		return AdminOverviewStats{}, err
	}
	for modelRows.Next() {
		var stat ModelUsageStat
		if err := modelRows.Scan(&stat.Model, &stat.Requests, &stat.TotalTokens, &stat.CostNanoUSD); err != nil {
			modelRows.Close()
			return AdminOverviewStats{}, err
		}
		out.ByModel = append(out.ByModel, stat)
	}
	if err := modelRows.Err(); err != nil {
		modelRows.Close()
		return AdminOverviewStats{}, err
	}
	modelRows.Close()

	errorWhere := whereSQL
	if errorWhere == "" {
		errorWhere = "WHERE l.status <> 'success'"
	} else {
		errorWhere += " AND l.status <> 'success'"
	}
	errorRows, err := r.pool.Query(ctx, `
		SELECT l.id, l.request_id, l.created_at, l.status, l.http_status, COALESCE(l.error_code, ''),
		       l.requested_model, l.user_id, COALESCE(u.email, ''), COALESCE(l.provider_name, ''),
		       l.latency_ms, l.cost_nano_usd
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		`+errorWhere+`
		ORDER BY l.created_at DESC
		LIMIT 5
	`, args...)
	if err != nil {
		return AdminOverviewStats{}, err
	}
	for errorRows.Next() {
		var e AdminOverviewError
		if err := errorRows.Scan(
			&e.ID, &e.RequestID, &e.CreatedAt, &e.Status, &e.HTTPStatus, &e.ErrorCode,
			&e.RequestedModel, &e.UserID, &e.UserEmail, &e.ProviderName,
			&e.LatencyMS, &e.CostNanoUSD,
		); err != nil {
			errorRows.Close()
			return AdminOverviewStats{}, err
		}
		out.RecentErrors = append(out.RecentErrors, e)
	}
	if err := errorRows.Err(); err != nil {
		errorRows.Close()
		return AdminOverviewStats{}, err
	}
	errorRows.Close()

	providerWhere := whereSQL
	if providerWhere == "" {
		providerWhere = "WHERE l.provider_instance_id IS NOT NULL"
	} else {
		providerWhere += " AND l.provider_instance_id IS NOT NULL"
	}
	providerRows, err := r.pool.Query(ctx, `
		SELECT l.provider_instance_id, COALESCE(MAX(l.provider_name), ''), COUNT(*),
		       COUNT(*) FILTER (WHERE l.status <> 'success'),
		       COALESCE(EXTRACT(EPOCH FROM MAX(l.created_at) FILTER (WHERE l.status <> 'success')), 0)::bigint
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		`+providerWhere+`
		GROUP BY l.provider_instance_id
	`, args...)
	if err != nil {
		return AdminOverviewStats{}, err
	}
	defer providerRows.Close()
	for providerRows.Next() {
		var stat AdminProviderUsageStat
		var lastErrEpoch int64
		if err := providerRows.Scan(&stat.ProviderInstanceID, &stat.ProviderName, &stat.Requests, &stat.Errors, &lastErrEpoch); err != nil {
			return AdminOverviewStats{}, err
		}
		if lastErrEpoch > 0 {
			t := time.Unix(lastErrEpoch, 0).UTC()
			stat.LastErrorAt = &t
		}
		out.Providers = append(out.Providers, stat)
	}
	return out, providerRows.Err()
}

// GetUserUsageStats aggregates a user's request logs for a time range, grouped
// by model and by call origin (API key vs session playground).
func (r *LogRepo) GetUserUsageStats(ctx context.Context, userID uuid.UUID, from, to *time.Time) (UserUsageStats, error) {
	out := UserUsageStats{ByModel: []ModelUsageStat{}, ByOrigin: []OriginUsageStat{}}
	whereSQL, args := buildLogWhereWithSoftDelete(LogFilter{UserID: &userID, From: from, To: to}, true)

	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE l.status = 'success'),
		       COUNT(*) FILTER (WHERE l.status = 'error'),
		       COUNT(*) FILTER (WHERE l.status = 'aborted'),
		       COALESCE(SUM(l.total_tokens), 0),
		       COALESCE(SUM(l.cache_read_tokens), 0),
		       COALESCE(SUM(l.cache_write_tokens), 0),
		       COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+whereSQL, args...).Scan(
		&out.Totals.Requests,
		&out.Totals.Success,
		&out.Totals.Error,
		&out.Totals.Aborted,
		&out.Totals.TotalTokens,
		&out.Totals.CacheReadTokens,
		&out.Totals.CacheWriteTokens,
		&out.Totals.CostNanoUSD,
	); err != nil {
		return UserUsageStats{}, err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT l.requested_model, COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+whereSQL+`
		GROUP BY l.requested_model
		ORDER BY COALESCE(SUM(l.total_tokens), 0) DESC, COUNT(*) DESC, l.requested_model ASC
		LIMIT 20
	`, args...)
	if err != nil {
		return UserUsageStats{}, err
	}
	for rows.Next() {
		var stat ModelUsageStat
		if err := rows.Scan(&stat.Model, &stat.Requests, &stat.TotalTokens, &stat.CostNanoUSD); err != nil {
			rows.Close()
			return UserUsageStats{}, err
		}
		out.ByModel = append(out.ByModel, stat)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return UserUsageStats{}, err
	}
	rows.Close()

	originRows, err := r.pool.Query(ctx, `
		SELECT CASE WHEN l.api_key_id IS NULL THEN 'playground' ELSE 'api_key' END AS origin,
		       COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+whereSQL+`
		GROUP BY 1
		ORDER BY 1
	`, args...)
	if err != nil {
		return UserUsageStats{}, err
	}
	defer originRows.Close()
	for originRows.Next() {
		var stat OriginUsageStat
		if err := originRows.Scan(&stat.Origin, &stat.Requests, &stat.TotalTokens, &stat.CostNanoUSD); err != nil {
			return UserUsageStats{}, err
		}
		out.ByOrigin = append(out.ByOrigin, stat)
	}
	return out, originRows.Err()
}

func (r *LogRepo) HasSuccessfulRequest(ctx context.Context, userID uuid.UUID) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM request_logs
			WHERE user_id = $1 AND status = 'success'
		)
	`, userID).Scan(&exists)
	return exists, err
}

func (r *LogRepo) GetUsageSummary(ctx context.Context, userID *uuid.UUID, from, to *time.Time) (UsageSummary, error) {
	whereSQL, args := buildLogWhere(LogFilter{UserID: userID, From: from, To: to})
	var s UsageSummary
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+whereSQL, args...).Scan(&s.TotalRequests, &s.TotalTokens, &s.TotalNanoUSD)
	return s, err
}

func (r *LogRepo) GetUsageSummarySplit(ctx context.Context, userID *uuid.UUID) (shared UsageSummary, byok UsageSummary, err error) {
	fFalse := false
	fTrue := true
	wShared, aShared := buildLogWhere(LogFilter{UserID: userID, IsBYOK: &fFalse})
	if err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+wShared, aShared...).Scan(&shared.TotalRequests, &shared.TotalTokens, &shared.TotalNanoUSD); err != nil {
		return
	}
	wBYOK, aBYOK := buildLogWhere(LogFilter{UserID: userID, IsBYOK: &fTrue})
	err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
	`+wBYOK, aBYOK...).Scan(&byok.TotalRequests, &byok.TotalTokens, &byok.TotalNanoUSD)
	return
}

func (r *LogRepo) GetUsageSummaryScoped(ctx context.Context, scope domain.AdminLogScope) (UsageSummary, error) {
	if !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		return UsageSummary{}, nil
	}
	whereSQL, args := buildLogWhere(LogFilter{Scope: &scope})
	var s UsageSummary
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
	`+whereSQL, args...).Scan(&s.TotalRequests, &s.TotalTokens, &s.TotalNanoUSD)
	return s, err
}

func (r *LogRepo) GetUsageSummarySplitScoped(ctx context.Context, scope domain.AdminLogScope) (shared UsageSummary, byok UsageSummary, err error) {
	if !scope.AllowAll && len(scope.AllowedGroupIDs) == 0 {
		return UsageSummary{}, UsageSummary{}, nil
	}
	fFalse := false
	fTrue := true
	wShared, aShared := buildLogWhere(LogFilter{Scope: &scope, IsBYOK: &fFalse})
	if err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
	`+wShared, aShared...).Scan(&shared.TotalRequests, &shared.TotalTokens, &shared.TotalNanoUSD); err != nil {
		return
	}
	wBYOK, aBYOK := buildLogWhere(LogFilter{Scope: &scope, IsBYOK: &fTrue})
	err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(l.total_tokens), 0), COALESCE(SUM(l.cost_nano_usd), 0)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
	`+wBYOK, aBYOK...).Scan(&byok.TotalRequests, &byok.TotalTokens, &byok.TotalNanoUSD)
	return
}

func (r *LogRepo) InsertAuditLog(ctx context.Context, actorID *uuid.UUID, action, targetType, targetID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO audit_logs (id, actor_user_id, action, target_type, target_id, details)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, uuid.New(), actorID, action, targetType, targetID, raw)
	return err
}

func (r *LogRepo) ListAuditLogs(ctx context.Context, limit, offset int) ([]domain.AuditLog, error) {
	limit = clampLimit(limit)
	offset = max(0, offset)
	rows, err := r.pool.Query(ctx, `
		SELECT a.id, a.actor_user_id, COALESCE(u.email, ''), a.action, a.target_type, a.target_id, a.details, a.created_at
		FROM audit_logs a
		LEFT JOIN users u ON u.id = a.actor_user_id
		ORDER BY a.created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []domain.AuditLog{}
	for rows.Next() {
		var l domain.AuditLog
		var raw []byte
		if err := rows.Scan(&l.ID, &l.ActorUserID, &l.ActorEmail, &l.Action, &l.TargetType, &l.TargetID, &raw, &l.CreatedAt); err != nil {
			return nil, err
		}
		l.Details = map[string]any{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &l.Details)
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

func buildLogWhere(f LogFilter) (string, []any) {
	return buildLogWhereWithSoftDelete(f, false)
}

func buildLogWhereWithSoftDelete(f LogFilter, excludeSoftDeleted bool) (string, []any) {
	var clauses []string
	var args []any
	add := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	if excludeSoftDeleted {
		clauses = append(clauses, "l.user_deleted_at IS NULL")
	}
	if f.Scope != nil && !f.Scope.AllowAll {
		add("u.policy_group_id = ANY($%d)", f.Scope.AllowedGroupIDs)
	}
	if f.UserID != nil {
		add("l.user_id = $%d", *f.UserID)
	}
	if f.APIKeyID != nil {
		add("l.api_key_id = $%d", *f.APIKeyID)
	}
	if f.NoAPIKey != nil {
		if *f.NoAPIKey {
			clauses = append(clauses, "l.api_key_id IS NULL")
		} else {
			clauses = append(clauses, "l.api_key_id IS NOT NULL")
		}
	}
	if strings.TrimSpace(f.KeyQuery) != "" {
		kq := "%" + strings.TrimSpace(f.KeyQuery) + "%"
		args = append(args, kq)
		idx := len(args)
		clauses = append(clauses, fmt.Sprintf("(k.name ILIKE $%d OR k.key_prefix ILIKE $%d)", idx, idx))
	}
	if f.PolicyGroupID != nil {
		add("u.policy_group_id = $%d", *f.PolicyGroupID)
	}
	if f.ProviderInstanceID != nil {
		add("l.provider_instance_id = $%d", *f.ProviderInstanceID)
	}
	if strings.TrimSpace(f.IngressProtocol) != "" {
		add("l.ingress_protocol = $%d", strings.TrimSpace(f.IngressProtocol))
	}
	if strings.TrimSpace(f.Model) != "" {
		m := "%" + strings.TrimSpace(f.Model) + "%"
		args = append(args, m)
		idx := len(args)
		if excludeSoftDeleted && f.Scope == nil && f.IncludeSoftDeleted == nil {
			// User portal search: never allow probing hidden upstream_model_id.
			clauses = append(clauses, fmt.Sprintf("l.requested_model ILIKE $%d", idx))
		} else {
			clauses = append(clauses, fmt.Sprintf("(l.requested_model ILIKE $%d OR l.upstream_model_id ILIKE $%d)", idx, idx))
		}
	}
	if strings.TrimSpace(f.SessionID) != "" {
		add("l.session_id = $%d", strings.TrimSpace(f.SessionID))
	}
	if f.OnlySuccess {
		clauses = append(clauses, "l.status = 'success'")
	} else if strings.TrimSpace(f.Status) != "" {
		add("l.status = $%d", strings.TrimSpace(f.Status))
	}
	if f.IsBYOK != nil {
		add("l.is_byok = $%d", *f.IsBYOK)
	}
	if f.MinCostNanoUSD != nil {
		add("l.cost_nano_usd >= $%d", *f.MinCostNanoUSD)
	}
	if f.MaxCostNanoUSD != nil {
		add("l.cost_nano_usd <= $%d", *f.MaxCostNanoUSD)
	}
	if f.From != nil {
		add("l.created_at >= $%d", *f.From)
	}
	if f.To != nil {
		add("l.created_at <= $%d", *f.To)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

// ListUserSessions groups the user's visible request logs by session_id and returns
// the most recently active sessions first. Logs without a session_id are excluded.
func (r *LogRepo) ListUserSessions(ctx context.Context, sessionUserID uuid.UUID, f LogFilter, limit, offset int) ([]SessionSummary, int64, error) {
	f.UserID = &sessionUserID
	f.PolicyGroupID = nil
	f.ProviderInstanceID = nil
	f.Scope = nil
	return r.listSessions(ctx, f, true, limit, offset)
}

// ListAdminSessions groups visible request logs by session_id within the admin scope.
func (r *LogRepo) ListAdminSessions(ctx context.Context, f LogFilter, limit, offset int) ([]SessionSummary, int64, error) {
	excludeSoftDeleted := f.IncludeSoftDeleted != nil && !*f.IncludeSoftDeleted
	return r.listSessions(ctx, f, excludeSoftDeleted, limit, offset)
}

func (r *LogRepo) listSessions(ctx context.Context, f LogFilter, excludeSoftDeleted bool, limit, offset int) ([]SessionSummary, int64, error) {
	if f.Scope != nil && !f.Scope.AllowAll && len(f.Scope.AllowedGroupIDs) == 0 {
		return []SessionSummary{}, 0, nil
	}
	f.SessionID = ""
	whereSQL, args := buildLogWhereWithSoftDelete(f, excludeSoftDeleted)
	sessionClause := "l.session_id <> ''"
	if whereSQL == "" {
		whereSQL = "WHERE " + sessionClause
	} else {
		whereSQL += " AND " + sessionClause
	}

	var total int64
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT l.session_id)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
	`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit = clampLimit(limit)
	offset = max(0, offset)
	argsWithPage := append(args, limit, offset)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT l.session_id,
		       COALESCE(MAX(l.session_source), ''),
		       MIN(l.created_at), MAX(l.created_at),
		       COUNT(*),
		       COALESCE(SUM(l.total_tokens), 0),
		       COALESCE(SUM(l.cache_read_tokens), 0),
		       COALESCE(SUM(l.cache_write_tokens), 0),
		       COALESCE(SUM(l.cost_nano_usd), 0),
		       ARRAY_AGG(DISTINCT l.requested_model ORDER BY l.requested_model)
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		GROUP BY l.session_id
		ORDER BY MAX(l.created_at) DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, len(args)+1, len(args)+2), argsWithPage...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []SessionSummary{}
	for rows.Next() {
		var s SessionSummary
		if err := rows.Scan(
			&s.SessionID, &s.SessionSource, &s.FirstAt, &s.LastAt,
			&s.Requests, &s.TotalTokens, &s.CacheReadTokens, &s.CacheWriteTokens,
			&s.CostNanoUSD, &s.Models,
		); err != nil {
			return nil, 0, err
		}
		if s.Models == nil {
			s.Models = []string{}
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}
