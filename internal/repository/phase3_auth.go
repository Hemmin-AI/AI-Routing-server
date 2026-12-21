package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Phase3AuthRepo struct {
	pool *pgxpool.Pool
}

func NewPhase3AuthRepo(pool *pgxpool.Pool) *Phase3AuthRepo {
	return &Phase3AuthRepo{pool: pool}
}

// GetPolicyGroupLogging returns logging override flags for the given policy group.
func (r *Phase3AuthRepo) GetPolicyGroupLogging(ctx context.Context, groupID uuid.UUID) (domain.PolicyGroup, error) {
	return getPolicyGroupLogging(ctx, r.pool, "WHERE id = $1", groupID)
}

// Invite links

func (r *Phase3AuthRepo) CreateInvite(ctx context.Context, inv domain.InviteLink) (domain.InviteLink, error) {
	if inv.ID == uuid.Nil {
		inv.ID = uuid.New()
	}
	inv.InvitedEmail = strings.ToLower(strings.TrimSpace(inv.InvitedEmail))
	_, err := r.pool.Exec(ctx, `
		INSERT INTO invite_links (
			id, code, created_by, policy_group_id, initial_topup_tokens, initial_topup_nano_usd,
			invited_email, memo, max_uses, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, inv.ID, inv.Code, inv.CreatedBy, inv.PolicyGroupID, inv.InitialTopupTokens, inv.InitialTopupNanoUSD,
		inv.InvitedEmail, inv.Memo, inv.MaxUses, inv.ExpiresAt)
	if err != nil {
		return inv, mapPGError(err)
	}
	return r.GetInviteByID(ctx, inv.ID)
}

func (r *Phase3AuthRepo) GetInviteByID(ctx context.Context, id uuid.UUID) (domain.InviteLink, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT i.id, i.code, i.created_by, COALESCE(u.email, ''), i.policy_group_id, COALESCE(g.name, ''),
		       i.initial_topup_tokens, i.initial_topup_nano_usd, i.invited_email, i.memo,
		       i.max_uses, i.used_count, i.expires_at, i.revoked_at, i.created_at
		FROM invite_links i
		LEFT JOIN users u ON u.id = i.created_by
		LEFT JOIN policy_groups g ON g.id = i.policy_group_id
		WHERE i.id = $1
	`, id)
	return scanInvite(row)
}

func (r *Phase3AuthRepo) GetValidInviteByCode(ctx context.Context, code string) (domain.InviteLink, error) {
	code = strings.TrimSpace(code)
	row := r.pool.QueryRow(ctx, `
		SELECT i.id, i.code, i.created_by, COALESCE(u.email, ''), i.policy_group_id, COALESCE(g.name, ''),
		       i.initial_topup_tokens, i.initial_topup_nano_usd, i.invited_email, i.memo,
		       i.max_uses, i.used_count, i.expires_at, i.revoked_at, i.created_at
		FROM invite_links i
		LEFT JOIN users u ON u.id = i.created_by
		LEFT JOIN policy_groups g ON g.id = i.policy_group_id
		WHERE i.code = $1
	`, code)
	inv, err := scanInvite(row)
	if err != nil {
		return inv, domain.ErrInviteInvalid
	}
	now := time.Now().UTC()
	if inv.RevokedAt != nil || (inv.ExpiresAt != nil && !inv.ExpiresAt.After(now)) || (inv.MaxUses > 0 && inv.UsedCount >= inv.MaxUses) {
		return domain.InviteLink{}, domain.ErrInviteInvalid
	}
	return inv, nil
}

func (r *Phase3AuthRepo) ListInvites(ctx context.Context) ([]domain.InviteLink, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT i.id, i.code, i.created_by, COALESCE(u.email, ''), i.policy_group_id, COALESCE(g.name, ''),
		       i.initial_topup_tokens, i.initial_topup_nano_usd, i.invited_email, i.memo,
		       i.max_uses, i.used_count, i.expires_at, i.revoked_at, i.created_at
		FROM invite_links i
		LEFT JOIN users u ON u.id = i.created_by
		LEFT JOIN policy_groups g ON g.id = i.policy_group_id
		ORDER BY i.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []domain.InviteLink{}
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, inv)
	}
	return list, rows.Err()
}

func (r *Phase3AuthRepo) RevokeInvite(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE invite_links SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1
	`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func scanInvite(row interface{ Scan(dest ...any) error }) (domain.InviteLink, error) {
	var inv domain.InviteLink
	err := row.Scan(
		&inv.ID, &inv.Code, &inv.CreatedBy, &inv.CreatorEmail, &inv.PolicyGroupID, &inv.PolicyGroupName,
		&inv.InitialTopupTokens, &inv.InitialTopupNanoUSD, &inv.InvitedEmail, &inv.Memo,
		&inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.RevokedAt, &inv.CreatedAt,
	)
	return inv, mapPGError(err)
}

// Auth challenges (MFA login, OIDC state/PKCE, SAML AuthnRequest, Email verification)

func (r *Phase3AuthRepo) CreateChallenge(ctx context.Context, c domain.AuthChallenge) error {
	if c.Payload == nil {
		c.Payload = map[string]any{}
	}
	raw, err := json.Marshal(c.Payload)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO auth_challenges (id, challenge_type, user_id, target_email, payload_json, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, c.ID, c.ChallengeType, c.UserID, strings.ToLower(strings.TrimSpace(c.TargetEmail)), raw, c.ExpiresAt)
	return mapPGError(err)
}

func (r *Phase3AuthRepo) ConsumeChallenge(ctx context.Context, id, challengeType string) (domain.AuthChallenge, error) {
	var c domain.AuthChallenge
	var raw []byte
	err := r.pool.QueryRow(ctx, `
		UPDATE auth_challenges
		SET consumed_at = now()
		WHERE id = $1 AND challenge_type = $2 AND consumed_at IS NULL AND expires_at > now()
		RETURNING id, challenge_type, user_id, target_email, payload_json, expires_at, consumed_at, created_at
	`, id, challengeType).Scan(
		&c.ID, &c.ChallengeType, &c.UserID, &c.TargetEmail, &raw, &c.ExpiresAt, &c.ConsumedAt, &c.CreatedAt,
	)
	if err != nil {
		return c, mapPGError(err)
	}
	c.Payload = map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &c.Payload)
	}
	return c, nil
}

// PeekChallenge reads an unconsumed unexpired challenge without consuming it (useful for 2FA retries on wrong code).
func (r *Phase3AuthRepo) PeekChallenge(ctx context.Context, id, challengeType string) (domain.AuthChallenge, error) {
	var c domain.AuthChallenge
	var raw []byte
	err := r.pool.QueryRow(ctx, `
		SELECT id, challenge_type, user_id, target_email, payload_json, expires_at, consumed_at, created_at
		FROM auth_challenges
		WHERE id = $1 AND challenge_type = $2 AND consumed_at IS NULL AND expires_at > now()
	`, id, challengeType).Scan(
		&c.ID, &c.ChallengeType, &c.UserID, &c.TargetEmail, &raw, &c.ExpiresAt, &c.ConsumedAt, &c.CreatedAt,
	)
	if err != nil {
		return c, mapPGError(err)
	}
	c.Payload = map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &c.Payload)
	}
	return c, nil
}

// IncrementChallengeAttempts increments the failed-attempt counter for an
// unconsumed challenge and marks it consumed once maxAttempts is reached.
func (r *Phase3AuthRepo) IncrementChallengeAttempts(ctx context.Context, id, challengeType string, maxAttempts int) (int, error) {
	var attempts int
	err := r.pool.QueryRow(ctx, `
		UPDATE auth_challenges
		SET attempts = attempts + 1
		WHERE id = $1 AND challenge_type = $2 AND consumed_at IS NULL AND expires_at > now()
		RETURNING attempts
	`, id, challengeType).Scan(&attempts)
	if err != nil {
		return 0, mapPGError(err)
	}
	if maxAttempts > 0 && attempts >= maxAttempts {
		if _, cerr := r.pool.Exec(ctx, `
			UPDATE auth_challenges SET consumed_at = now()
			WHERE id = $1 AND challenge_type = $2 AND consumed_at IS NULL
		`, id, challengeType); cerr != nil {
			return attempts, cerr
		}
	}
	return attempts, nil
}

// RecordEmailVerifyFailure counts a failed email verification attempt for an
// address and invalidates outstanding email_verify challenges after maxAttempts.
func (r *Phase3AuthRepo) RecordEmailVerifyFailure(ctx context.Context, email string, maxAttempts int) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if _, err := r.pool.Exec(ctx, `
		UPDATE auth_challenges
		SET attempts = attempts + 1
		WHERE target_email = $1 AND challenge_type = 'email_verify'
		  AND consumed_at IS NULL AND expires_at > now()
	`, email); err != nil {
		return mapPGError(err)
	}
	if maxAttempts > 0 {
		if _, err := r.pool.Exec(ctx, `
			UPDATE auth_challenges
			SET consumed_at = now()
			WHERE target_email = $1 AND challenge_type = 'email_verify'
			  AND consumed_at IS NULL AND attempts >= $2
		`, email, maxAttempts); err != nil {
			return mapPGError(err)
		}
	}
	return nil
}

// InvalidateEmailVerifyChallenges consumes any outstanding verification codes
// for an address (called when a new code is issued).
func (r *Phase3AuthRepo) InvalidateEmailVerifyChallenges(ctx context.Context, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	_, err := r.pool.Exec(ctx, `
		UPDATE auth_challenges
		SET consumed_at = now()
		WHERE target_email = $1 AND challenge_type = 'email_verify' AND consumed_at IS NULL
	`, email)
	return mapPGError(err)
}

// CountRecentEmailVerifyChallenges returns how many codes were issued for an
// address since the given time (used for per-email send throttling).
func (r *Phase3AuthRepo) CountRecentEmailVerifyChallenges(ctx context.Context, email string, since time.Time) (int, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var count int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM auth_challenges
		WHERE target_email = $1 AND challenge_type = 'email_verify' AND created_at >= $2
	`, email, since).Scan(&count)
	return count, err
}

func (r *Phase3AuthRepo) ConsumeEmailVerificationCode(ctx context.Context, email, codeHash string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	tag, err := r.pool.Exec(ctx, `
		UPDATE auth_challenges
		SET consumed_at = now()
		WHERE id = $1 AND challenge_type = 'email_verify' AND target_email = $2
		  AND consumed_at IS NULL AND expires_at > now()
	`, codeHash, email)
	if err != nil {
		return false, mapPGError(err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *Phase3AuthRepo) DeleteExpiredChallenges(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx, "DELETE FROM auth_challenges WHERE expires_at <= now() OR consumed_at IS NOT NULL AND consumed_at < now() - interval '1 hour'")
	if err != nil {
		return 0, mapPGError(err)
	}
	return tag.RowsAffected(), nil
}
