package repository

import (
	"context"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type APIKeyRepo struct {
	pool *pgxpool.Pool
}

func NewAPIKeyRepo(pool *pgxpool.Pool) *APIKeyRepo {
	return &APIKeyRepo{pool: pool}
}

func (r *APIKeyRepo) Create(ctx context.Context, k domain.APIKey) (domain.APIKey, error) {
	if k.ID == uuid.Nil {
		k.ID = uuid.New()
	}
	if k.SubLimitMode == "" {
		k.SubLimitMode = domain.SubLimitNone
	}
	if k.BYOKMode == "" {
		k.BYOKMode = domain.BYOKModeAuto
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO api_keys (id, user_id, name, key_prefix, key_hash, status, forced_model, byok_mode, sub_limit_mode, sub_limit_value)
		VALUES ($1, $2, $3, $4, $5, 'active', $6, $7, $8, $9)
		RETURNING status, used_tokens, used_nano_usd, created_at
	`, k.ID, k.UserID, k.Name, k.KeyPrefix, k.KeyHash, k.ForcedModel, k.BYOKMode, k.SubLimitMode, k.SubLimitValue).Scan(
		&k.Status, &k.UsedTokens, &k.UsedNanoUSD, &k.CreatedAt,
	)
	return k, mapPGError(err)
}

func (r *APIKeyRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]domain.APIKey, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, name, key_prefix, status, forced_model, byok_mode, sub_limit_mode, sub_limit_value,
		       used_tokens, used_nano_usd, last_used_at, revoked_at, created_at
		FROM api_keys
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keys := []domain.APIKey{}
	for rows.Next() {
		var k domain.APIKey
		if err := rows.Scan(
			&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.Status, &k.ForcedModel, &k.BYOKMode, &k.SubLimitMode, &k.SubLimitValue,
			&k.UsedTokens, &k.UsedNanoUSD, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt,
		); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (r *APIKeyRepo) GetByIDForUser(ctx context.Context, keyID, userID uuid.UUID) (domain.APIKey, error) {
	var k domain.APIKey
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, key_prefix, status, forced_model, byok_mode, sub_limit_mode, sub_limit_value,
		       used_tokens, used_nano_usd, last_used_at, revoked_at, created_at
		FROM api_keys
		WHERE id = $1 AND user_id = $2
	`, keyID, userID).Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.Status, &k.ForcedModel, &k.BYOKMode, &k.SubLimitMode, &k.SubLimitValue,
		&k.UsedTokens, &k.UsedNanoUSD, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt,
	)
	return k, mapPGError(err)
}

func (r *APIKeyRepo) GetByID(ctx context.Context, keyID uuid.UUID) (domain.APIKey, error) {
	var k domain.APIKey
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, key_prefix, status, forced_model, byok_mode, sub_limit_mode, sub_limit_value,
		       used_tokens, used_nano_usd, last_used_at, revoked_at, created_at
		FROM api_keys
		WHERE id = $1
	`, keyID).Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.Status, &k.ForcedModel, &k.BYOKMode, &k.SubLimitMode, &k.SubLimitValue,
		&k.UsedTokens, &k.UsedNanoUSD, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt,
	)
	return k, mapPGError(err)
}

func (r *APIKeyRepo) GetActiveByHash(ctx context.Context, keyHash string) (domain.APIKey, error) {
	var k domain.APIKey
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, key_prefix, status, forced_model, byok_mode, sub_limit_mode, sub_limit_value,
		       used_tokens, used_nano_usd, last_used_at, revoked_at, created_at
		FROM api_keys
		WHERE key_hash = $1 AND status = 'active'
	`, keyHash).Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.Status, &k.ForcedModel, &k.BYOKMode, &k.SubLimitMode, &k.SubLimitValue,
		&k.UsedTokens, &k.UsedNanoUSD, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt,
	)
	return k, mapPGError(err)
}

func (r *APIKeyRepo) UpdateOptionsForUser(ctx context.Context, keyID, userID uuid.UUID, forcedModel, subLimitMode string, subLimitValue int64) (domain.APIKey, error) {
	return r.UpdateOptionsWithBYOKForUser(ctx, keyID, userID, forcedModel, "", subLimitMode, subLimitValue)
}

func (r *APIKeyRepo) UpdateOptionsWithBYOKForUser(ctx context.Context, keyID, userID uuid.UUID, forcedModel, byokMode, subLimitMode string, subLimitValue int64) (domain.APIKey, error) {
	var (
		tag interface{ RowsAffected() int64 }
		err error
	)
	if byokMode != "" {
		tag, err = r.pool.Exec(ctx, `
			UPDATE api_keys
			SET forced_model = $3, byok_mode = $4, sub_limit_mode = $5, sub_limit_value = $6
			WHERE id = $1 AND user_id = $2 AND status = 'active'
		`, keyID, userID, forcedModel, byokMode, subLimitMode, subLimitValue)
	} else {
		tag, err = r.pool.Exec(ctx, `
			UPDATE api_keys
			SET forced_model = $3, sub_limit_mode = $4, sub_limit_value = $5
			WHERE id = $1 AND user_id = $2 AND status = 'active'
		`, keyID, userID, forcedModel, subLimitMode, subLimitValue)
	}
	if err != nil {
		return domain.APIKey{}, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.APIKey{}, domain.ErrNotFound
	}
	return r.GetByIDForUser(ctx, keyID, userID)
}

// ReserveSubLimit atomically checks and reserves estimated usage against an
// API key's token sub-limit. It returns domain.ErrQuotaExceeded when the limit
// would be exceeded and domain.ErrUnauthorized when the key is not active.
func (r *APIKeyRepo) ReserveSubLimit(ctx context.Context, keyID uuid.UUID, estTokens int64) error {
	estTokens = max(int64(1), estTokens)
	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `
		UPDATE api_keys
		SET reserved_tokens = reserved_tokens + $2
		WHERE id = $1
		  AND status = 'active'
		  AND (
		    sub_limit_mode IS DISTINCT FROM 'tokens'
		    OR (used_tokens < sub_limit_value AND used_tokens + reserved_tokens + $2 <= sub_limit_value)
		  )
		RETURNING id
	`, keyID, estTokens).Scan(&id)
	if err == nil {
		return nil
	}
	if err != pgx.ErrNoRows {
		return mapPGError(err)
	}
	var status string
	if qerr := r.pool.QueryRow(ctx, `SELECT status FROM api_keys WHERE id = $1`, keyID).Scan(&status); qerr != nil {
		return mapPGError(qerr)
	}
	if status != "active" {
		return domain.ErrUnauthorized
	}
	return domain.ErrQuotaExceeded
}

// ReleaseSubLimit releases a previously reserved token sub-limit amount.
func (r *APIKeyRepo) ReleaseSubLimit(ctx context.Context, keyID uuid.UUID, estTokens int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE api_keys
		SET reserved_tokens = GREATEST(0, reserved_tokens - $2)
		WHERE id = $1
	`, keyID, max(int64(0), estTokens))
	return mapPGError(err)
}

// SettleSubLimit releases the reservation and records actual BYOK token usage
// atomically on the API key row.
func (r *APIKeyRepo) SettleSubLimit(ctx context.Context, keyID uuid.UUID, resTokens, addTokens int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE api_keys
		SET reserved_tokens = GREATEST(0, reserved_tokens - $2),
		    used_tokens = used_tokens + $3,
		    last_used_at = now()
		WHERE id = $1
	`, keyID, max(int64(0), resTokens), max(int64(0), addTokens))
	return mapPGError(err)
}

func (r *APIKeyRepo) TouchUsageOnly(ctx context.Context, keyID uuid.UUID, addTokens, addNanoUSD int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE api_keys
		SET used_tokens = used_tokens + $2,
		    used_nano_usd = used_nano_usd + $3,
		    last_used_at = now()
		WHERE id = $1
	`, keyID, addTokens, addNanoUSD)
	return mapPGError(err)
}

func (r *APIKeyRepo) RevokeForUser(ctx context.Context, keyID, userID uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE api_keys
		SET status = 'revoked', revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1 AND user_id = $2
	`, keyID, userID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *APIKeyRepo) RevokeByAdmin(ctx context.Context, keyID uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE api_keys
		SET status = 'revoked', revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1
	`, keyID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
