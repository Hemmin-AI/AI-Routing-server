package billing

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrAPIKeyLimitExceeded distinguishes per-API-key sub-limit failures from
// shared group quota or personal balance exhaustion.
var ErrAPIKeyLimitExceeded = errors.New("API key usage limit exceeded")

type Service struct {
	repo     *repository.BillingRepo
	settings *repository.SettingsRepo
	logs     *repository.LogRepo
}

func NewService(repo *repository.BillingRepo, settings *repository.SettingsRepo, logs *repository.LogRepo) *Service {
	return &Service{
		repo:     repo,
		settings: settings,
		logs:     logs,
	}
}

type ReserveInput struct {
	User             domain.User
	APIKey           domain.APIKey
	EstimatedTokens  int64
	EstimatedNanoUSD int64
	Now              time.Time
}

type Reservation struct {
	UserID               uuid.UUID
	APIKeyID             uuid.UUID
	Group                domain.PolicyGroup
	PeriodStart          time.Time
	PeriodEnd            *time.Time
	ReservedGroupTokens  int64
	ReservedGroupNanoUSD int64
	ReservedTopupTokens  int64
	ReservedTopupNanoUSD int64
}

// Reserve atomically checks group quota + personal top-up balance + optional API key sub-limit
// and reserves estimated capacity to prevent concurrent overspend.
func (s *Service) Reserve(ctx context.Context, in ReserveInput) (*Reservation, error) {
	if in.User.PolicyGroup == nil {
		return nil, fmt.Errorf("%w: user missing policy group", domain.ErrValidation)
	}
	group := *in.User.PolicyGroup
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	estTokens := max(int64(1), in.EstimatedTokens)
	estUSD := max(int64(1), in.EstimatedNanoUSD)

	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return nil, err
	}
	periodStart, periodEnd, err := ComputePeriodWindow(now, in.User.CreatedAt, group, cfg.Timezone)
	if err != nil {
		return nil, err
	}

	tx, err := s.repo.Pool().Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock order: user_balances -> quota_usage_periods -> api_keys
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_balances (user_id, topup_tokens, topup_nano_usd)
		VALUES ($1, 0, 0)
		ON CONFLICT (user_id) DO NOTHING
	`, in.User.ID); err != nil {
		return nil, err
	}

	var topupTokens, topupUSD, resTopupTokens, resTopupUSD int64
	if err := tx.QueryRow(ctx, `
		SELECT topup_tokens, topup_nano_usd, reserved_topup_tokens, reserved_topup_nano_usd
		FROM user_balances
		WHERE user_id = $1
		FOR UPDATE
	`, in.User.ID).Scan(&topupTokens, &topupUSD, &resTopupTokens, &resTopupUSD); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO quota_usage_periods (user_id, period_start, period_end)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, period_start) DO NOTHING
	`, in.User.ID, periodStart, periodEnd); err != nil {
		return nil, err
	}

	var usedGroupTokens, usedGroupUSD, resGroupTokens, resGroupUSD int64
	if err := tx.QueryRow(ctx, `
		SELECT used_tokens, used_nano_usd, reserved_tokens, reserved_nano_usd
		FROM quota_usage_periods
		WHERE user_id = $1 AND period_start = $2
		FOR UPDATE
	`, in.User.ID, periodStart).Scan(&usedGroupTokens, &usedGroupUSD, &resGroupTokens, &resGroupUSD); err != nil {
		return nil, err
	}

	// Lock API key row if sub-limit applies or to verify still active.
	// A zero APIKey.ID represents a session-based call (e.g. model playground),
	// which has no per-key sub-limit and therefore skips the API key lookup.
	if in.APIKey.ID != uuid.Nil {
		var keyStatus, subMode string
		var subVal, keyUsedTokens, keyUsedUSD int64
		if err := tx.QueryRow(ctx, `
			SELECT status, sub_limit_mode, sub_limit_value, used_tokens, used_nano_usd
			FROM api_keys
			WHERE id = $1
			FOR UPDATE
		`, in.APIKey.ID).Scan(&keyStatus, &subMode, &subVal, &keyUsedTokens, &keyUsedUSD); err != nil {
			return nil, err
		}
		if keyStatus != "active" {
			return nil, domain.ErrUnauthorized
		}
		switch subMode {
		case domain.SubLimitTokens:
			if keyUsedTokens >= subVal || keyUsedTokens+estTokens > subVal {
				return nil, fmt.Errorf("%w: %w", ErrAPIKeyLimitExceeded, domain.ErrQuotaExceeded)
			}
		case domain.SubLimitUSD:
			if keyUsedUSD >= subVal || keyUsedUSD+estUSD > subVal {
				return nil, fmt.Errorf("%w: %w", ErrAPIKeyLimitExceeded, domain.ErrQuotaExceeded)
			}
		}
	}

	res := &Reservation{
		UserID:      in.User.ID,
		APIKeyID:    in.APIKey.ID,
		Group:       group,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
	}

	availTopupTokens := max(int64(0), topupTokens-resTopupTokens)
	availTopupUSD := max(int64(0), topupUSD-resTopupUSD)

	switch group.QuotaMode {
	case domain.QuotaModeUnlimited:
		// Unlimited group quota requires no reservation deduction.

	case domain.QuotaModeTokens:
		availGroup := max(int64(0), group.QuotaLimit-usedGroupTokens-resGroupTokens)
		if availGroup+availTopupTokens >= estTokens {
			fromGroup := min(estTokens, availGroup)
			res.ReservedGroupTokens = fromGroup
			res.ReservedTopupTokens = estTokens - fromGroup
		} else if availGroup > 0 && availTopupUSD > 0 {
			// Group remainder plus cross-unit USD top-up covers the call.
			res.ReservedGroupTokens = availGroup
			res.ReservedTopupNanoUSD = min(estUSD, availTopupUSD)
		} else if availGroup == 0 && availTopupUSD >= estUSD {
			res.ReservedTopupNanoUSD = estUSD
		} else {
			return nil, domain.ErrQuotaExceeded
		}

	case domain.QuotaModeUSD:
		availGroup := max(int64(0), group.QuotaLimit-usedGroupUSD-resGroupUSD)
		if availGroup+availTopupUSD >= estUSD {
			fromGroup := min(estUSD, availGroup)
			res.ReservedGroupNanoUSD = fromGroup
			res.ReservedTopupNanoUSD = estUSD - fromGroup
		} else if availGroup > 0 && availTopupTokens > 0 {
			res.ReservedGroupNanoUSD = availGroup
			res.ReservedTopupTokens = min(estTokens, availTopupTokens)
		} else if availGroup == 0 && availTopupTokens >= estTokens {
			res.ReservedTopupTokens = estTokens
		} else {
			return nil, domain.ErrQuotaExceeded
		}

	default:
		return nil, fmt.Errorf("unsupported quota mode %q", group.QuotaMode)
	}

	if res.ReservedGroupTokens > 0 || res.ReservedGroupNanoUSD > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE quota_usage_periods
			SET reserved_tokens = reserved_tokens + $3,
			    reserved_nano_usd = reserved_nano_usd + $4,
			    updated_at = now()
			WHERE user_id = $1 AND period_start = $2
		`, in.User.ID, periodStart, res.ReservedGroupTokens, res.ReservedGroupNanoUSD); err != nil {
			return nil, err
		}
	}

	if res.ReservedTopupTokens > 0 || res.ReservedTopupNanoUSD > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE user_balances
			SET reserved_topup_tokens = reserved_topup_tokens + $2,
			    reserved_topup_nano_usd = reserved_topup_nano_usd + $3,
			    updated_at = now()
			WHERE user_id = $1
		`, in.User.ID, res.ReservedTopupTokens, res.ReservedTopupNanoUSD); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return res, nil
}

// Settle releases the reservation and applies actual token/USD usage:
// primary group quota first, then overflow into personal top-up balances.
func (s *Service) Settle(ctx context.Context, res *Reservation, actualTokens, actualNanoUSD int64, usageKnown bool) error {
	if res == nil {
		return nil
	}
	actualTokens = max(int64(0), actualTokens)
	actualNanoUSD = max(int64(0), actualNanoUSD)

	tx, err := s.repo.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock in canonical order: user_balances -> quota_usage_periods -> api_keys
	var topupTokens, topupUSD, resTopupTokens, resTopupUSD int64
	if err := tx.QueryRow(ctx, `
		SELECT topup_tokens, topup_nano_usd, reserved_topup_tokens, reserved_topup_nano_usd
		FROM user_balances
		WHERE user_id = $1
		FOR UPDATE
	`, res.UserID).Scan(&topupTokens, &topupUSD, &resTopupTokens, &resTopupUSD); err != nil {
		return err
	}

	var usedGroupTokens, usedGroupUSD, resGroupTokens, resGroupUSD int64
	if err := tx.QueryRow(ctx, `
		SELECT used_tokens, used_nano_usd, reserved_tokens, reserved_nano_usd
		FROM quota_usage_periods
		WHERE user_id = $1 AND period_start = $2
		FOR UPDATE
	`, res.UserID, res.PeriodStart).Scan(&usedGroupTokens, &usedGroupUSD, &resGroupTokens, &resGroupUSD); err != nil && err != pgx.ErrNoRows {
		return err
	}

	newResGroupTokens := max(int64(0), resGroupTokens-res.ReservedGroupTokens)
	newResGroupUSD := max(int64(0), resGroupUSD-res.ReservedGroupNanoUSD)
	newResTopupTokens := max(int64(0), resTopupTokens-res.ReservedTopupTokens)
	newResTopupUSD := max(int64(0), resTopupUSD-res.ReservedTopupNanoUSD)

	newUsedGroupTokens := usedGroupTokens
	newUsedGroupUSD := usedGroupUSD
	newTopupTokens := topupTokens
	newTopupUSD := topupUSD

	if usageKnown {
		switch res.Group.QuotaMode {
		case domain.QuotaModeUnlimited:
			newUsedGroupTokens += actualTokens
			newUsedGroupUSD += actualNanoUSD

		case domain.QuotaModeTokens:
			groupRem := max(int64(0), res.Group.QuotaLimit-usedGroupTokens)
			fromGroup := min(actualTokens, groupRem)
			newUsedGroupTokens += fromGroup
			newUsedGroupUSD += actualNanoUSD

			overflowTokens := actualTokens - fromGroup
			if overflowTokens > 0 {
				fromTopupTok := min(overflowTokens, newTopupTokens)
				newTopupTokens -= fromTopupTok
				remOverflowTok := overflowTokens - fromTopupTok
				if remOverflowTok > 0 && newTopupUSD > 0 && actualNanoUSD > 0 && actualTokens > 0 {
					shareUSD := proportionalAmount(actualNanoUSD, remOverflowTok, actualTokens)
					newTopupUSD = max(int64(0), newTopupUSD-min(shareUSD, newTopupUSD))
				}
			}

		case domain.QuotaModeUSD:
			groupRemUSD := max(int64(0), res.Group.QuotaLimit-usedGroupUSD)
			fromGroupUSD := min(actualNanoUSD, groupRemUSD)
			newUsedGroupUSD += fromGroupUSD
			newUsedGroupTokens += actualTokens

			overflowUSD := actualNanoUSD - fromGroupUSD
			if overflowUSD > 0 {
				fromTopupUSD := min(overflowUSD, newTopupUSD)
				newTopupUSD -= fromTopupUSD
				remOverflowUSD := overflowUSD - fromTopupUSD
				if remOverflowUSD > 0 && newTopupTokens > 0 && actualTokens > 0 && actualNanoUSD > 0 {
					shareTok := proportionalAmount(actualTokens, remOverflowUSD, actualNanoUSD)
					newTopupTokens = max(int64(0), newTopupTokens-min(shareTok, newTopupTokens))
				}
			}
		}

		if res.APIKeyID != uuid.Nil {
			if _, err := tx.Exec(ctx, `
				UPDATE api_keys
				SET used_tokens = used_tokens + $2,
				    used_nano_usd = used_nano_usd + $3,
				    last_used_at = now()
				WHERE id = $1
			`, res.APIKeyID, actualTokens, actualNanoUSD); err != nil {
				return err
			}
		}
	} else if res.APIKeyID != uuid.Nil {
		_, _ = tx.Exec(ctx, "UPDATE api_keys SET last_used_at = now() WHERE id = $1", res.APIKeyID)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE quota_usage_periods
		SET used_tokens = $3,
		    used_nano_usd = $4,
		    reserved_tokens = $5,
		    reserved_nano_usd = $6,
		    updated_at = now()
		WHERE user_id = $1 AND period_start = $2
	`, res.UserID, res.PeriodStart, newUsedGroupTokens, newUsedGroupUSD, newResGroupTokens, newResGroupUSD); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE user_balances
		SET topup_tokens = $2,
		    topup_nano_usd = $3,
		    reserved_topup_tokens = $4,
		    reserved_topup_nano_usd = $5,
		    updated_at = now()
		WHERE user_id = $1
	`, res.UserID, newTopupTokens, newTopupUSD, newResTopupTokens, newResTopupUSD); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func proportionalAmount(total, part, whole int64) int64 {
	if total <= 0 || part <= 0 || whole <= 0 {
		return 0
	}
	num := new(big.Int).Mul(big.NewInt(total), big.NewInt(part))
	num.Add(num, big.NewInt(whole/2))
	num.Div(num, big.NewInt(whole))
	v := num.Int64()
	if v == 0 {
		return 1
	}
	return v
}

// TopUpUser adjusts a user's topup_tokens and/or topup_nano_usd atomically and records ledger + audit rows.
func (s *Service) TopUpUser(ctx context.Context, actorID uuid.UUID, targetUserID uuid.UUID, deltaTokens, deltaNanoUSD int64, memo string) (domain.UserBalance, error) {
	if deltaTokens == 0 && deltaNanoUSD == 0 {
		return domain.UserBalance{}, fmt.Errorf("%w: delta_tokens or delta_nano_usd must be non-zero", domain.ErrValidation)
	}
	tx, err := s.repo.Pool().Begin(ctx)
	if err != nil {
		return domain.UserBalance{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var bal domain.UserBalance
	err = tx.QueryRow(ctx, `
		SELECT user_id, topup_tokens, topup_nano_usd, reserved_topup_tokens, reserved_topup_nano_usd, updated_at
		FROM user_balances
		WHERE user_id = $1
		FOR UPDATE
	`, targetUserID).Scan(&bal.UserID, &bal.TopupTokens, &bal.TopupNanoUSD, &bal.ReservedTopupTokens, &bal.ReservedTopupUSD, &bal.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return domain.UserBalance{}, domain.ErrNotFound
		}
		return domain.UserBalance{}, err
	}

	nextTok := bal.TopupTokens + deltaTokens
	nextUSD := bal.TopupNanoUSD + deltaNanoUSD
	if nextTok < 0 || nextUSD < 0 {
		return domain.UserBalance{}, fmt.Errorf("%w: resulting top-up balance cannot be negative", domain.ErrValidation)
	}

	err = tx.QueryRow(ctx, `
		UPDATE user_balances
		SET topup_tokens = $2, topup_nano_usd = $3, updated_at = now()
		WHERE user_id = $1
		RETURNING updated_at
	`, targetUserID, nextTok, nextUSD).Scan(&bal.UpdatedAt)
	if err != nil {
		return domain.UserBalance{}, err
	}
	bal.TopupTokens = nextTok
	bal.TopupNanoUSD = nextUSD

	if _, err := tx.Exec(ctx, `
		INSERT INTO balance_ledger (id, user_id, actor_user_id, delta_tokens, delta_nano_usd, memo)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, uuid.New(), targetUserID, actorID, deltaTokens, deltaNanoUSD, memo); err != nil {
		return domain.UserBalance{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.UserBalance{}, err
	}

	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &actorID, "user.balance.adjust", "user", targetUserID.String(), map[string]any{
			"delta_tokens":   deltaTokens,
			"delta_nano_usd": deltaNanoUSD,
			"memo":           memo,
		})
	}
	return bal, nil
}
