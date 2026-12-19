package repository

import (
	"context"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SessionRepo struct {
	pool *pgxpool.Pool
}

func NewSessionRepo(pool *pgxpool.Pool) *SessionRepo {
	return &SessionRepo{pool: pool}
}

func (r *SessionRepo) Create(ctx context.Context, userID uuid.UUID, tokenHash, csrfToken string, expiresAt time.Time) (domain.Session, error) {
	s := domain.Session{
		ID:        uuid.New(),
		UserID:    userID,
		TokenHash: tokenHash,
		CSRFToken: csrfToken,
		ExpiresAt: expiresAt,
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, csrf_token, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at
	`, s.ID, s.UserID, s.TokenHash, s.CSRFToken, s.ExpiresAt).Scan(&s.CreatedAt)
	return s, mapPGError(err)
}

func (r *SessionRepo) GetActiveByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	var s domain.Session
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, token_hash, csrf_token, expires_at, revoked_at, created_at
		FROM sessions
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
	`, tokenHash).Scan(&s.ID, &s.UserID, &s.TokenHash, &s.CSRFToken, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt)
	return s, mapPGError(err)
}

func (r *SessionRepo) RevokeByTokenHash(ctx context.Context, tokenHash string) error {
	_, err := r.pool.Exec(ctx, "UPDATE sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL", tokenHash)
	return err
}

func (r *SessionRepo) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, "UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL", userID)
	return err
}
