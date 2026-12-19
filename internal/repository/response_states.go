package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ResponseStateRepo struct {
	pool *pgxpool.Pool
}

func NewResponseStateRepo(pool *pgxpool.Pool) *ResponseStateRepo {
	return &ResponseStateRepo{pool: pool}
}

func (r *ResponseStateRepo) Save(ctx context.Context, responseID string, userID uuid.UUID, encryptedState string, expiresAt time.Time) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO response_states (response_id, user_id, encrypted_state, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (response_id) DO UPDATE
		SET encrypted_state = EXCLUDED.encrypted_state,
		    expires_at = EXCLUDED.expires_at
		WHERE response_states.user_id = EXCLUDED.user_id
	`, responseID, userID, encryptedState, expiresAt)
	return mapPGError(err)
}

// GetForUser strictly enforces user_id ownership and expiration so another user cannot access foreign response states.
func (r *ResponseStateRepo) GetForUser(ctx context.Context, responseID string, userID uuid.UUID) (string, error) {
	var encrypted string
	err := r.pool.QueryRow(ctx, `
		SELECT encrypted_state
		FROM response_states
		WHERE response_id = $1 AND user_id = $2 AND expires_at > now()
	`, responseID, userID).Scan(&encrypted)
	if err != nil {
		return "", mapPGError(err)
	}
	return encrypted, nil
}

func (r *ResponseStateRepo) DeleteExpired(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM response_states WHERE expires_at <= now()`)
	if err != nil {
		return 0, mapPGError(err)
	}
	return tag.RowsAffected(), nil
}

func (r *ResponseStateRepo) CountExpired(ctx context.Context) (int64, error) {
	var n int64
	err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM response_states WHERE expires_at <= now()`).Scan(&n)
	return n, err
}
