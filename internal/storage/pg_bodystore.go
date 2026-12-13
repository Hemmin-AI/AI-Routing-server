package storage

import (
	"context"
	"errors"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresBodyStore persists AES-GCM encrypted conversation bodies in PostgreSQL.
// Drop-in replaceable by S3-compatible storage in Phase 4 via the BodyStore interface.
type PostgresBodyStore struct {
	pool *pgxpool.Pool
}

func NewPostgresBodyStore(pool *pgxpool.Pool) *PostgresBodyStore {
	return &PostgresBodyStore{pool: pool}
}

func (s *PostgresBodyStore) Put(ctx context.Context, objectKey string, encryptedPayload []byte) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO conversation_bodies (object_key, encrypted_payload)
		VALUES ($1, $2)
		ON CONFLICT (object_key) DO UPDATE SET encrypted_payload = EXCLUDED.encrypted_payload
	`, objectKey, encryptedPayload)
	return err
}

func (s *PostgresBodyStore) Get(ctx context.Context, objectKey string) ([]byte, error) {
	var payload []byte
	err := s.pool.QueryRow(ctx, `
		SELECT encrypted_payload FROM conversation_bodies WHERE object_key = $1
	`, objectKey).Scan(&payload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return payload, nil
}

func (s *PostgresBodyStore) Delete(ctx context.Context, objectKey string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM conversation_bodies WHERE object_key = $1`, objectKey)
	return err
}
