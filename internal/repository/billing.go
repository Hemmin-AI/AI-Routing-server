package repository

import (
	"context"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BillingRepo struct {
	pool *pgxpool.Pool
}

func NewBillingRepo(pool *pgxpool.Pool) *BillingRepo {
	return &BillingRepo{pool: pool}
}

func (r *BillingRepo) Pool() *pgxpool.Pool {
	return r.pool
}

func (r *BillingRepo) GetBalance(ctx context.Context, userID uuid.UUID) (domain.UserBalance, error) {
	var b domain.UserBalance
	err := r.pool.QueryRow(ctx, `
		SELECT user_id, topup_tokens, topup_nano_usd, reserved_topup_tokens, reserved_topup_nano_usd, updated_at
		FROM user_balances
		WHERE user_id = $1
	`, userID).Scan(&b.UserID, &b.TopupTokens, &b.TopupNanoUSD, &b.ReservedTopupTokens, &b.ReservedTopupUSD, &b.UpdatedAt)
	return b, mapPGError(err)
}

func (r *BillingRepo) GetPeriodUsage(ctx context.Context, userID uuid.UUID, periodStart time.Time) (domain.QuotaUsagePeriod, error) {
	var q domain.QuotaUsagePeriod
	err := r.pool.QueryRow(ctx, `
		SELECT user_id, period_start, period_end, used_tokens, used_nano_usd, reserved_tokens, reserved_nano_usd, updated_at
		FROM quota_usage_periods
		WHERE user_id = $1 AND period_start = $2
	`, userID, periodStart).Scan(
		&q.UserID, &q.PeriodStart, &q.PeriodEnd,
		&q.UsedTokens, &q.UsedNanoUSD, &q.ReservedTokens, &q.ReservedNanoUSD, &q.UpdatedAt,
	)
	if err != nil {
		mapped := mapPGError(err)
		if mapped == domain.ErrNotFound {
			return domain.QuotaUsagePeriod{UserID: userID, PeriodStart: periodStart}, nil
		}
		return q, mapped
	}
	return q, nil
}

func (r *BillingRepo) ListLedgerByUser(ctx context.Context, userID uuid.UUID, limit int) ([]domain.BalanceLedgerEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := r.pool.Query(ctx, `
		SELECT l.id, l.user_id, l.actor_user_id, COALESCE(a.email, ''), l.delta_tokens, l.delta_nano_usd, l.memo, l.created_at
		FROM balance_ledger l
		LEFT JOIN users a ON a.id = l.actor_user_id
		WHERE l.user_id = $1
		ORDER BY l.created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []domain.BalanceLedgerEntry{}
	for rows.Next() {
		var e domain.BalanceLedgerEntry
		if err := rows.Scan(&e.ID, &e.UserID, &e.ActorUserID, &e.ActorEmail, &e.DeltaTokens, &e.DeltaNanoUSD, &e.Memo, &e.CreatedAt); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// SumLedgerTokens returns the lifetime net token adjustments recorded in the
// balance ledger for a user. Usage consumption is not written to the ledger,
// so the difference between this total and the current topup_tokens balance
// represents consumed (or administratively deducted) tokens.
func (r *BillingRepo) SumLedgerTokens(ctx context.Context, userID uuid.UUID) (int64, error) {
	var total int64
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(delta_tokens), 0)
		FROM balance_ledger
		WHERE user_id = $1
	`, userID).Scan(&total)
	return total, err
}
