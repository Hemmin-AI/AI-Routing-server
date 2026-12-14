package repository

import (
	"context"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BYOKRepo struct {
	pool *pgxpool.Pool
}

func NewBYOKRepo(pool *pgxpool.Pool) *BYOKRepo {
	return &BYOKRepo{pool: pool}
}

func (r *BYOKRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]domain.UserProviderKey, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, name, adapter_type, base_url, auth_type, key_prefix,
		       encrypted_credentials, allowed_models, prefer_byok, enabled, last_used_at, created_at, updated_at
		FROM user_provider_keys
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.UserProviderKey{}
	for rows.Next() {
		k, err := scanBYOK(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, k)
	}
	return items, rows.Err()
}

func (r *BYOKRepo) GetByIDForUser(ctx context.Context, id, userID uuid.UUID) (domain.UserProviderKey, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, adapter_type, base_url, auth_type, key_prefix,
		       encrypted_credentials, allowed_models, prefer_byok, enabled, last_used_at, created_at, updated_at
		FROM user_provider_keys
		WHERE id = $1 AND user_id = $2
	`, id, userID)
	return scanBYOK(row)
}

func (r *BYOKRepo) Create(ctx context.Context, k domain.UserProviderKey) (domain.UserProviderKey, error) {
	if k.ID == uuid.Nil {
		k.ID = uuid.New()
	}
	if k.AllowedModels == nil {
		k.AllowedModels = []string{}
	}
	if k.AuthType == "" {
		k.AuthType = domain.AuthTypeAPIKey
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO user_provider_keys (
			id, user_id, name, adapter_type, base_url, auth_type, key_prefix,
			encrypted_credentials, allowed_models, prefer_byok, enabled
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`, k.ID, k.UserID, k.Name, k.AdapterType, k.BaseURL, k.AuthType, k.KeyPrefix,
		k.EncryptedCredentials, k.AllowedModels, k.PreferBYOK, k.Enabled)
	if err != nil {
		return k, mapPGError(err)
	}
	return r.GetByIDForUser(ctx, k.ID, k.UserID)
}

func (r *BYOKRepo) UpdateForUser(ctx context.Context, k domain.UserProviderKey, replaceCredentials bool) (domain.UserProviderKey, error) {
	if k.AllowedModels == nil {
		k.AllowedModels = []string{}
	}
	var (
		tag interface{ RowsAffected() int64 }
		err error
	)
	if replaceCredentials {
		tag, err = r.pool.Exec(ctx, `
			UPDATE user_provider_keys
			SET name = $3, adapter_type = $4, base_url = $5, auth_type = $6,
			    key_prefix = $7, encrypted_credentials = $8, allowed_models = $9,
			    prefer_byok = $10, enabled = $11, updated_at = now()
			WHERE id = $1 AND user_id = $2
		`, k.ID, k.UserID, k.Name, k.AdapterType, k.BaseURL, k.AuthType,
			k.KeyPrefix, k.EncryptedCredentials, k.AllowedModels, k.PreferBYOK, k.Enabled)
	} else {
		tag, err = r.pool.Exec(ctx, `
			UPDATE user_provider_keys
			SET name = $3, adapter_type = $4, base_url = $5, auth_type = $6,
			    allowed_models = $7, prefer_byok = $8, enabled = $9, updated_at = now()
			WHERE id = $1 AND user_id = $2
		`, k.ID, k.UserID, k.Name, k.AdapterType, k.BaseURL, k.AuthType,
			k.AllowedModels, k.PreferBYOK, k.Enabled)
	}
	if err != nil {
		return k, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return k, domain.ErrNotFound
	}
	return r.GetByIDForUser(ctx, k.ID, k.UserID)
}

func (r *BYOKRepo) DeleteForUser(ctx context.Context, id, userID uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM user_provider_keys WHERE id = $1 AND user_id = $2", id, userID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *BYOKRepo) TouchLastUsed(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, "UPDATE user_provider_keys SET last_used_at = now() WHERE id = $1", id)
	return mapPGError(err)
}

func scanBYOK(row interface{ Scan(dest ...any) error }) (domain.UserProviderKey, error) {
	var k domain.UserProviderKey
	err := row.Scan(
		&k.ID, &k.UserID, &k.Name, &k.AdapterType, &k.BaseURL, &k.AuthType, &k.KeyPrefix,
		&k.EncryptedCredentials, &k.AllowedModels, &k.PreferBYOK, &k.Enabled, &k.LastUsedAt, &k.CreatedAt, &k.UpdatedAt,
	)
	if err != nil {
		return k, mapPGError(err)
	}
	if k.AllowedModels == nil {
		k.AllowedModels = []string{}
	}
	return k, nil
}
