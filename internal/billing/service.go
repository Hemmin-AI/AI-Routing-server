package billing

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/big"
	"strings"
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
	ID                   uuid.UUID
	UserID               uuid.UUID
	APIKeyID             uuid.UUID
	Group                domain.PolicyGroup
	PeriodStart          time.Time
	PeriodEnd            *time.Time
	ReservedGroupTokens  int64
	ReservedGroupNanoUSD int64
	ReservedTopupTokens  int64
	ReservedTopupNanoUSD int64
	ReservedKeyTokens    int64
	ReservedKeyNanoUSD   int64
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

	var userActive bool
	if err := tx.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1 FOR SHARE`, in.User.ID).Scan(&userActive); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrUnauthorized
		}
		return nil, err
	}
	if !userActive {
		return nil, domain.ErrForbidden
	}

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

	res := &Reservation{
		ID:          uuid.New(),
		UserID:      in.User.ID,
		APIKeyID:    in.APIKey.ID,
		Group:       group,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
	}

	// Lock API key row if sub-limit applies or to verify still active.
	// A zero APIKey.ID represents a session-based call (e.g. model playground),
	// which has no per-key sub-limit and therefore skips the API key lookup.
	if in.APIKey.ID != uuid.Nil {
		var keyStatus, subMode string
		var subVal, keyUsedTokens, keyUsedUSD, keyReservedTokens, keyReservedUSD int64
		if err := tx.QueryRow(ctx, `
			SELECT status, sub_limit_mode, sub_limit_value, used_tokens, used_nano_usd,
			       reserved_tokens, reserved_nano_usd
			FROM api_keys
			WHERE id = $1
			FOR UPDATE
		`, in.APIKey.ID).Scan(&keyStatus, &subMode, &subVal, &keyUsedTokens, &keyUsedUSD, &keyReservedTokens, &keyReservedUSD); err != nil {
			return nil, err
		}
		if keyStatus != "active" {
			return nil, domain.ErrUnauthorized
		}
		switch subMode {
		case domain.SubLimitTokens:
			if keyUsedTokens >= subVal || keyUsedTokens+keyReservedTokens+estTokens > subVal {
				return nil, fmt.Errorf("%w: %w", ErrAPIKeyLimitExceeded, domain.ErrQuotaExceeded)
			}
		case domain.SubLimitUSD:
			if keyUsedUSD >= subVal || keyUsedUSD+keyReservedUSD+estUSD > subVal {
				return nil, fmt.Errorf("%w: %w", ErrAPIKeyLimitExceeded, domain.ErrQuotaExceeded)
			}
		}
		res.ReservedKeyTokens = estTokens
		res.ReservedKeyNanoUSD = estUSD
		_ = keyReservedTokens
		_ = keyReservedUSD
	}

	availTopupTokens := max(int64(0), topupTokens-resTopupTokens)
	availTopupUSD := max(int64(0), topupUSD-resTopupUSD)

	switch group.QuotaMode {
	case domain.QuotaModeUnlimited:
		// Unlimited group quota requires no reservation deduction.

	case domain.QuotaModeTokens:
		remaining := estTokens
		availGroup := max(int64(0), group.QuotaLimit-usedGroupTokens-resGroupTokens)
		fromGroup := min(remaining, availGroup)
		res.ReservedGroupTokens = fromGroup
		remaining -= fromGroup
		if remaining > 0 {
			fromTopupTokens := min(remaining, availTopupTokens)
			res.ReservedTopupTokens = fromTopupTokens
			remaining -= fromTopupTokens
			if remaining > 0 {
				// Convert the remaining token need into its proportional USD share.
				needUSD := proportionalAmount(estUSD, remaining, estTokens)
				if availTopupUSD < needUSD {
					return nil, domain.ErrQuotaExceeded
				}
				res.ReservedTopupNanoUSD = needUSD
			}
		}

	case domain.QuotaModeUSD:
		remaining := estUSD
		availGroup := max(int64(0), group.QuotaLimit-usedGroupUSD-resGroupUSD)
		fromGroup := min(remaining, availGroup)
		res.ReservedGroupNanoUSD = fromGroup
		remaining -= fromGroup
		if remaining > 0 {
			fromTopupUSD := min(remaining, availTopupUSD)
			res.ReservedTopupNanoUSD = fromTopupUSD
			remaining -= fromTopupUSD
			if remaining > 0 {
				// Convert the remaining USD need into its proportional token share.
				needTokens := proportionalAmount(estTokens, remaining, estUSD)
				if availTopupTokens < needTokens {
					return nil, domain.ErrQuotaExceeded
				}
				res.ReservedTopupTokens = needTokens
			}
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

	if res.APIKeyID != uuid.Nil && (res.ReservedKeyTokens > 0 || res.ReservedKeyNanoUSD > 0) {
		if _, err := tx.Exec(ctx, `
			UPDATE api_keys
			SET reserved_tokens = reserved_tokens + $2,
			    reserved_nano_usd = reserved_nano_usd + $3
			WHERE id = $1
		`, res.APIKeyID, res.ReservedKeyTokens, res.ReservedKeyNanoUSD); err != nil {
			return nil, err
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_reservations (
			id, user_id, api_key_id, period_start, quota_mode, quota_limit,
			reserved_group_tokens, reserved_group_nano_usd,
			reserved_topup_tokens, reserved_topup_nano_usd,
			reserved_key_tokens, reserved_key_nano_usd,
			status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'pending')
	`, res.ID, res.UserID, nullableUUID(res.APIKeyID), res.PeriodStart, group.QuotaMode, group.QuotaLimit,
		res.ReservedGroupTokens, res.ReservedGroupNanoUSD,
		res.ReservedTopupTokens, res.ReservedTopupNanoUSD,
		res.ReservedKeyTokens, res.ReservedKeyNanoUSD); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return res, nil
}

func nullableUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

// Settle releases the reservation and applies actual token/USD usage:
// primary group quota first, then overflow into personal top-up balances.
// It is idempotent: repeated or concurrent calls for the same reservation apply
// usage and release reserved capacity at most once.
func (s *Service) Settle(ctx context.Context, res *Reservation, actualTokens, actualNanoUSD int64, usageKnown bool) error {
	if res == nil {
		return nil
	}
	if res.ID == uuid.Nil {
		return fmt.Errorf("%w: reservation id is missing", domain.ErrValidation)
	}
	actualTokens = max(int64(0), actualTokens)
	actualNanoUSD = max(int64(0), actualNanoUSD)

	final, err := s.markSettling(ctx, res.ID, actualTokens, actualNanoUSD, usageKnown)
	if err != nil {
		return err
	}
	if final {
		return nil
	}
	if err := s.applySettlement(ctx, res.ID); err != nil {
		s.recordSettlementError(ctx, res.ID, err)
		return err
	}
	return nil
}

// markSettling persists the actual usage payload before financial mutations so
// a later recovery pass can retry settlement idempotently after a DB failure.
func (s *Service) markSettling(ctx context.Context, id uuid.UUID, actualTokens, actualNanoUSD int64, usageKnown bool) (bool, error) {
	tx, err := s.repo.Pool().Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM billing_reservations WHERE id = $1 FOR UPDATE`, id).Scan(&status); err != nil {
		return false, err
	}
	if status == "settled" {
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return true, nil
	}
	if status == "released" {
		// A reservation released by age-based recovery may still receive late
		// actual usage from the in-flight request; accept it instead of treating
		// 'released' as final.
		if !usageKnown || (actualTokens == 0 && actualNanoUSD == 0) {
			if err := tx.Commit(ctx); err != nil {
				return false, err
			}
			return true, nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE billing_reservations
			SET status = 'settling', actual_tokens = $2, actual_nano_usd = $3,
			    usage_known = true, attempts = attempts + 1, last_error = '', updated_at = now()
			WHERE id = $1
		`, id, actualTokens, actualNanoUSD); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return false, nil
	}
	if status == "pending" {
		if _, err := tx.Exec(ctx, `
			UPDATE billing_reservations
			SET status = 'settling', actual_tokens = $2, actual_nano_usd = $3,
			    usage_known = $4, attempts = attempts + 1, last_error = '', updated_at = now()
			WHERE id = $1
		`, id, actualTokens, actualNanoUSD, usageKnown); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Service) recordSettlementError(ctx context.Context, id uuid.UUID, cause error) {
	log.Printf("billing: settlement failed for reservation %s: %v", id, cause)
	// Best-effort persistence; the DB may be the cause of the failure.
	updateCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = s.repo.Pool().Exec(updateCtx, `
		UPDATE billing_reservations
		SET last_error = $2, updated_at = now()
		WHERE id = $1 AND status IN ('settling', 'pending')
	`, id, truncateError(cause.Error()))
	_ = ctx
}

func truncateError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}

func (s *Service) applySettlement(ctx context.Context, id uuid.UUID) error {
	tx, err := s.repo.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		userID         uuid.UUID
		apiKeyID       *uuid.UUID
		periodStart    time.Time
		quotaMode      string
		quotaLimit     int64
		resGroupTokens int64
		resGroupUSD    int64
		resTopupTokens int64
		resTopupUSD    int64
		resKeyTokens   int64
		resKeyUSD      int64
		status         string
		actualTokens   int64
		actualUSD      int64
		usageKnown     bool
	)
	if err := tx.QueryRow(ctx, `
		SELECT user_id, api_key_id, period_start, quota_mode, quota_limit,
		       reserved_group_tokens, reserved_group_nano_usd,
		       reserved_topup_tokens, reserved_topup_nano_usd,
		       reserved_key_tokens, reserved_key_nano_usd,
		       status, actual_tokens, actual_nano_usd, usage_known
		FROM billing_reservations
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&userID, &apiKeyID, &periodStart, &quotaMode, &quotaLimit,
		&resGroupTokens, &resGroupUSD, &resTopupTokens, &resTopupUSD,
		&resKeyTokens, &resKeyUSD, &status, &actualTokens, &actualUSD, &usageKnown); err != nil {
		return err
	}
	if status == "settled" || status == "released" {
		return tx.Commit(ctx)
	}
	if status != "settling" {
		return fmt.Errorf("reservation %s is not ready for settlement (status=%s)", id, status)
	}

	// Lock order: user_balances -> quota_usage_periods -> api_keys.
	var topupTokens, topupUSD, resTopupTokensDB, resTopupUSDDB int64
	if err := tx.QueryRow(ctx, `
		SELECT topup_tokens, topup_nano_usd, reserved_topup_tokens, reserved_topup_nano_usd
		FROM user_balances
		WHERE user_id = $1
		FOR UPDATE
	`, userID).Scan(&topupTokens, &topupUSD, &resTopupTokensDB, &resTopupUSDDB); err != nil {
		return err
	}

	var usedGroupTokens, usedGroupUSD, resGroupTokensDB, resGroupUSDDB int64
	if err := tx.QueryRow(ctx, `
		SELECT used_tokens, used_nano_usd, reserved_tokens, reserved_nano_usd
		FROM quota_usage_periods
		WHERE user_id = $1 AND period_start = $2
		FOR UPDATE
	`, userID, periodStart).Scan(&usedGroupTokens, &usedGroupUSD, &resGroupTokensDB, &resGroupUSDDB); err != nil && err != pgx.ErrNoRows {
		return err
	}

	var keyReservedTokensDB, keyReservedUSDDB int64
	var keyExists bool
	if apiKeyID != nil {
		err := tx.QueryRow(ctx, `
			SELECT reserved_tokens, reserved_nano_usd
			FROM api_keys
			WHERE id = $1
			FOR UPDATE
		`, *apiKeyID).Scan(&keyReservedTokensDB, &keyReservedUSDDB)
		if err == nil {
			keyExists = true
		} else if err != pgx.ErrNoRows {
			return err
		}
	}

	newResGroupTokens := max(int64(0), resGroupTokensDB-resGroupTokens)
	newResGroupUSD := max(int64(0), resGroupUSDDB-resGroupUSD)
	newResTopupTokens := max(int64(0), resTopupTokensDB-resTopupTokens)
	newResTopupUSD := max(int64(0), resTopupUSDDB-resTopupUSD)

	newUsedGroupTokens := usedGroupTokens
	newUsedGroupUSD := usedGroupUSD
	newTopupTokens := topupTokens
	newTopupUSD := topupUSD

	if usageKnown {
		switch quotaMode {
		case domain.QuotaModeUnlimited:
			newUsedGroupTokens += actualTokens
			newUsedGroupUSD += actualUSD

		case domain.QuotaModeTokens:
			groupRem := max(int64(0), quotaLimit-usedGroupTokens)
			fromGroup := min(actualTokens, groupRem)
			newUsedGroupTokens += fromGroup
			newUsedGroupUSD += actualUSD

			overflowTokens := actualTokens - fromGroup
			if overflowTokens > 0 {
				fromTopupTok := min(overflowTokens, newTopupTokens)
				newTopupTokens -= fromTopupTok
				remOverflowTok := overflowTokens - fromTopupTok
				if remOverflowTok > 0 && newTopupUSD > 0 && actualUSD > 0 && actualTokens > 0 {
					shareUSD := proportionalAmount(actualUSD, remOverflowTok, actualTokens)
					newTopupUSD = max(int64(0), newTopupUSD-min(shareUSD, newTopupUSD))
				}
			}

		case domain.QuotaModeUSD:
			groupRemUSD := max(int64(0), quotaLimit-usedGroupUSD)
			fromGroupUSD := min(actualUSD, groupRemUSD)
			newUsedGroupUSD += fromGroupUSD
			newUsedGroupTokens += actualTokens

			overflowUSD := actualUSD - fromGroupUSD
			if overflowUSD > 0 {
				fromTopupUSD := min(overflowUSD, newTopupUSD)
				newTopupUSD -= fromTopupUSD
				remOverflowUSD := overflowUSD - fromTopupUSD
				if remOverflowUSD > 0 && newTopupTokens > 0 && actualTokens > 0 && actualUSD > 0 {
					shareTok := proportionalAmount(actualTokens, remOverflowUSD, actualUSD)
					newTopupTokens = max(int64(0), newTopupTokens-min(shareTok, newTopupTokens))
				}
			}
		}
	}

	if keyExists && apiKeyID != nil {
		newKeyReservedTokens := max(int64(0), keyReservedTokensDB-resKeyTokens)
		newKeyReservedUSD := max(int64(0), keyReservedUSDDB-resKeyUSD)
		if usageKnown {
			if _, err := tx.Exec(ctx, `
				UPDATE api_keys
				SET used_tokens = used_tokens + $2,
				    used_nano_usd = used_nano_usd + $3,
				    reserved_tokens = $4,
				    reserved_nano_usd = $5,
				    last_used_at = now()
				WHERE id = $1
			`, *apiKeyID, actualTokens, actualUSD, newKeyReservedTokens, newKeyReservedUSD); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `
				UPDATE api_keys
				SET reserved_tokens = $2,
				    reserved_nano_usd = $3,
				    last_used_at = now()
				WHERE id = $1
			`, *apiKeyID, newKeyReservedTokens, newKeyReservedUSD); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE quota_usage_periods
		SET used_tokens = $3,
		    used_nano_usd = $4,
		    reserved_tokens = $5,
		    reserved_nano_usd = $6,
		    updated_at = now()
		WHERE user_id = $1 AND period_start = $2
	`, userID, periodStart, newUsedGroupTokens, newUsedGroupUSD, newResGroupTokens, newResGroupUSD); err != nil {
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
	`, userID, newTopupTokens, newTopupUSD, newResTopupTokens, newResTopupUSD); err != nil {
		return err
	}

	finalStatus := "released"
	if usageKnown {
		finalStatus = "settled"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE billing_reservations
		SET status = $2, last_error = '', settled_at = now(), updated_at = now()
		WHERE id = $1
	`, id, finalStatus); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// RecoverReservations completes interrupted settlements and releases abandoned
// pending reservations. pendingOlderThan <= 0 releases all pending reservations
// (appropriate during process startup when no request can still be in flight).
// It is safe to call repeatedly: already finalized reservations are skipped.
func (s *Service) RecoverReservations(ctx context.Context, pendingOlderThan time.Duration) error {
	var errs []error
	rows, err := s.repo.Pool().Query(ctx, `
		SELECT id FROM billing_reservations
		WHERE status = 'settling'
		ORDER BY created_at ASC
	`)
	if err != nil {
		return err
	}
	var settlingIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		settlingIDs = append(settlingIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range settlingIDs {
		if err := s.applySettlement(ctx, id); err != nil {
			s.recordSettlementError(ctx, id, err)
			errs = append(errs, fmt.Errorf("retry settlement %s: %w", id, err))
		}
	}

	var pendingIDs []uuid.UUID
	if pendingOlderThan <= 0 {
		rows, err = s.repo.Pool().Query(ctx, `
			SELECT id FROM billing_reservations
			WHERE status = 'pending'
			ORDER BY created_at ASC
		`)
	} else {
		cutoff := time.Now().UTC().Add(-pendingOlderThan)
		rows, err = s.repo.Pool().Query(ctx, `
			SELECT id FROM billing_reservations
			WHERE status = 'pending' AND created_at <= $1
			ORDER BY created_at ASC
		`, cutoff)
	}
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return errors.Join(append(errs, err)...)
		}
		pendingIDs = append(pendingIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		errs = append(errs, err)
	}
	for _, id := range pendingIDs {
		if _, err := s.markSettling(ctx, id, 0, 0, false); err != nil {
			errs = append(errs, fmt.Errorf("release pending reservation %s: %w", id, err))
			continue
		}
		if err := s.applySettlement(ctx, id); err != nil {
			s.recordSettlementError(ctx, id, err)
			errs = append(errs, fmt.Errorf("release pending reservation %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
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
	return s.TopUpUserIdempotent(ctx, actorID, targetUserID, deltaTokens, deltaNanoUSD, memo, "")
}

// TopUpUserIdempotent applies a balance adjustment at most once per
// (target user, idempotencyKey). Replaying the same key returns the current
// balance without writing another balance/ledger entry.
func (s *Service) TopUpUserIdempotent(ctx context.Context, actorID uuid.UUID, targetUserID uuid.UUID, deltaTokens, deltaNanoUSD int64, memo, idempotencyKey string) (domain.UserBalance, error) {
	if deltaTokens == 0 && deltaNanoUSD == 0 {
		return domain.UserBalance{}, fmt.Errorf("%w: delta_tokens or delta_nano_usd must be non-zero", domain.ErrValidation)
	}
	idempotencyKey = strings.TrimSpace(idempotencyKey)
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

	if idempotencyKey != "" {
		var existingID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT id FROM balance_ledger
			WHERE user_id = $1 AND idempotency_key = $2
			LIMIT 1
		`, targetUserID, idempotencyKey).Scan(&existingID)
		if err == nil {
			if err := tx.Commit(ctx); err != nil {
				return domain.UserBalance{}, err
			}
			return bal, nil
		}
		if err != pgx.ErrNoRows {
			return domain.UserBalance{}, err
		}
	}

	nextTok := bal.TopupTokens + deltaTokens
	nextUSD := bal.TopupNanoUSD + deltaNanoUSD
	if nextTok < 0 || nextUSD < 0 {
		return domain.UserBalance{}, fmt.Errorf("%w: resulting top-up balance cannot be negative", domain.ErrValidation)
	}
	if nextTok < bal.ReservedTopupTokens || nextUSD < bal.ReservedTopupUSD {
		return domain.UserBalance{}, fmt.Errorf("%w: resulting top-up balance cannot be lower than reserved funds", domain.ErrValidation)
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

	if idempotencyKey != "" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO balance_ledger (id, user_id, actor_user_id, delta_tokens, delta_nano_usd, memo, idempotency_key)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, uuid.New(), targetUserID, actorID, deltaTokens, deltaNanoUSD, memo, idempotencyKey); err != nil {
			return domain.UserBalance{}, err
		}
	} else {
		if _, err := tx.Exec(ctx, `
			INSERT INTO balance_ledger (id, user_id, actor_user_id, delta_tokens, delta_nano_usd, memo)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, uuid.New(), targetUserID, actorID, deltaTokens, deltaNanoUSD, memo); err != nil {
			return domain.UserBalance{}, err
		}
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
