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
	UserID   *uuid.UUID
	APIKeyID *uuid.UUID
	Model    string
	Status   string
	From     *time.Time
	To       *time.Time
	Limit    int
	Offset   int
}

// UserLogDTO strictly excludes provider_instance_id, provider_name, upstream_model_id, and admin fields.
type UserLogDTO struct {
	ID             uuid.UUID  `json:"id"`
	RequestID      string     `json:"request_id"`
	APIKeyID       *uuid.UUID `json:"api_key_id,omitempty"`
	APIKeyName     string     `json:"api_key_name,omitempty"`
	APIKeyPrefix   string     `json:"api_key_prefix,omitempty"`
	Ingress        string     `json:"ingress_protocol"`
	RequestedModel string     `json:"requested_model"`
	Context1M      bool       `json:"context_1m"`
	IsStreaming    bool       `json:"is_streaming"`
	Status         string     `json:"status"`
	HTTPStatus     int        `json:"http_status"`
	UsageStatus    string     `json:"usage_status"`
	InputTokens    int64      `json:"input_tokens"`
	OutputTokens   int64      `json:"output_tokens"`
	ReasoningTokens int64     `json:"reasoning_tokens"`
	TotalTokens    int64      `json:"total_tokens"`
	CostNanoUSD    int64      `json:"cost_nano_usd"`
	LatencyMS      int        `json:"latency_ms"`
	CreatedAt      time.Time  `json:"created_at"`
}

func (r *LogRepo) InsertRequestLog(ctx context.Context, l domain.RequestLog) error {
	if l.ID == uuid.Nil {
		l.ID = uuid.New()
	}
	if l.UsageStatus == "" {
		l.UsageStatus = "settled"
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO request_logs (
			id, request_id, user_id, api_key_id, ingress_protocol, egress_protocol,
			requested_model, virtual_model_name, provider_instance_id, provider_name, upstream_model_id,
			context_1m, is_streaming, status, http_status, error_code, usage_status,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			total_tokens, cost_nano_usd, pricing_version, latency_ms
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26
		)
	`, l.ID, l.RequestID, l.UserID, l.APIKeyID, l.IngressProtocol, l.EgressProtocol,
		l.RequestedModel, l.VirtualModelName, l.ProviderInstanceID, l.ProviderName, l.UpstreamModelID,
		l.Context1M, l.IsStreaming, l.Status, l.HTTPStatus, l.ErrorCode, l.UsageStatus,
		l.InputTokens, l.OutputTokens, l.CacheReadTokens, l.CacheWriteTokens, l.ReasoningTokens,
		l.TotalTokens, l.CostNanoUSD, l.PricingVersion, l.LatencyMS,
	)
	return mapPGError(err)
}

// ListUserLogs returns logs scoped strictly to sessionUserID.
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
	whereSQL, args := buildLogWhere(f)

	var total int64
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM request_logs l "+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := clampLimit(f.Limit)
	offset := max(0, f.Offset)
	argsWithPage := append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT l.id, l.request_id, l.api_key_id, COALESCE(k.name, ''), COALESCE(k.key_prefix, ''),
		       l.ingress_protocol, l.requested_model, l.context_1m, l.is_streaming,
		       l.status, l.http_status, l.usage_status,
		       l.input_tokens, l.output_tokens, l.reasoning_tokens, l.total_tokens, l.cost_nano_usd,
		       l.latency_ms, l.created_at
		FROM request_logs l
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at DESC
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
			&d.Ingress, &d.RequestedModel, &d.Context1M, &d.IsStreaming,
			&d.Status, &d.HTTPStatus, &d.UsageStatus,
			&d.InputTokens, &d.OutputTokens, &d.ReasoningTokens, &d.TotalTokens, &d.CostNanoUSD,
			&d.LatencyMS, &d.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

func (r *LogRepo) ListAdminLogs(ctx context.Context, f LogFilter) ([]domain.RequestLog, int64, error) {
	whereSQL, args := buildLogWhere(f)

	var total int64
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM request_logs l "+whereSQL, args...).Scan(&total); err != nil {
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
		       l.total_tokens, l.cost_nano_usd, l.pricing_version, l.latency_ms, l.created_at
		FROM request_logs l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN api_keys k ON k.id = l.api_key_id
		%s
		ORDER BY l.created_at DESC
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
			&d.TotalTokens, &d.CostNanoUSD, &d.PricingVersion, &d.LatencyMS, &d.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

type UsageSummary struct {
	TotalRequests int64 `json:"total_requests"`
	TotalTokens   int64 `json:"total_tokens"`
	TotalNanoUSD  int64 `json:"total_nano_usd"`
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
	var clauses []string
	var args []any
	add := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	if f.UserID != nil {
		add("l.user_id = $%d", *f.UserID)
	}
	if f.APIKeyID != nil {
		add("l.api_key_id = $%d", *f.APIKeyID)
	}
	if strings.TrimSpace(f.Model) != "" {
		add("l.requested_model ILIKE $%d", "%"+strings.TrimSpace(f.Model)+"%")
	}
	if strings.TrimSpace(f.Status) != "" {
		add("l.status = $%d", strings.TrimSpace(f.Status))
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
