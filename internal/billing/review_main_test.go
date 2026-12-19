package billing_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
)

func TestReviewReserveKeyPendingSublimitConcurrency(t *testing.T) {
	pool := setupTestDB(t)
	ctx := context.Background()
	users := repository.NewUserRepo(pool)
	sessions := repository.NewSessionRepo(pool)
	keys := repository.NewAPIKeyRepo(pool)
	settings := repository.NewSettingsRepo(pool)
	logs := repository.NewLogRepo(pool)
	groups := repository.NewPolicyGroupRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	authSvc := auth.NewService(users, sessions, keys, settings, logs)
	billSvc := billing.NewService(billingRepo, settings, logs)

	if _, err := authSvc.Signup(ctx, "admin@example.com", "Admin", "password123"); err != nil {
		t.Fatal(err)
	}
	ub, err := authSvc.Signup(ctx, "dev@example.com", "Dev", "password123")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := authSvc.CreateAPIKey(ctx, ub.User.ID, "cli", domain.SubLimitTokens, 100)
	if err != nil {
		t.Fatal(err)
	}
	g := *ub.User.PolicyGroup
	g.QuotaMode = domain.QuotaModeTokens
	g.QuotaLimit = 1000
	updated, err := groups.Update(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ub.User.PolicyGroup = &updated

	var okCount, failCount atomic.Int32
	var mu sync.Mutex
	var held *billing.Reservation
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := billSvc.Reserve(ctx, billing.ReserveInput{
				User: ub.User, APIKey: key, EstimatedTokens: 60, EstimatedNanoUSD: 60,
			})
			if err == nil {
				okCount.Add(1)
				mu.Lock()
				held = res
				mu.Unlock()
			} else {
				failCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if okCount.Load() != 1 || failCount.Load() != 1 {
		t.Fatalf("expected exactly one reservation to succeed, ok=%d fail=%d", okCount.Load(), failCount.Load())
	}
	if held == nil {
		t.Fatal("missing reservation")
	}
	var reservedTokens int64
	if err := pool.QueryRow(ctx, `SELECT reserved_tokens FROM api_keys WHERE id=$1`, key.ID).Scan(&reservedTokens); err != nil {
		t.Fatal(err)
	}
	if reservedTokens != 60 {
		t.Fatalf("key reserved tokens = %d, want 60", reservedTokens)
	}
	if err := billSvc.Settle(ctx, held, 40, 400, true); err != nil {
		t.Fatal(err)
	}
	var used, reserved int64
	if err := pool.QueryRow(ctx, `SELECT used_tokens, reserved_tokens FROM api_keys WHERE id=$1`, key.ID).Scan(&used, &reserved); err != nil {
		t.Fatal(err)
	}
	if used != 40 || reserved != 0 {
		t.Fatalf("after settle key used=%d reserved=%d, want 40/0", used, reserved)
	}
	// Replaying Settle must not double-charge.
	if err := billSvc.Settle(ctx, held, 40, 400, true); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT used_tokens, reserved_tokens FROM api_keys WHERE id=$1`, key.ID).Scan(&used, &reserved); err != nil {
		t.Fatal(err)
	}
	if used != 40 || reserved != 0 {
		t.Fatalf("after duplicate settle key used=%d reserved=%d, want 40/0", used, reserved)
	}
	// 40 used + 60 new = exactly 100 allowed.
	res2, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: ub.User, APIKey: key, EstimatedTokens: 60, EstimatedNanoUSD: 60,
	})
	if err != nil {
		t.Fatalf("expected second reservation at exact limit: %v", err)
	}
	if err := billSvc.Settle(ctx, res2, 0, 0, false); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT used_tokens, reserved_tokens FROM api_keys WHERE id=$1`, key.ID).Scan(&used, &reserved); err != nil {
		t.Fatal(err)
	}
	if used != 40 || reserved != 0 {
		t.Fatalf("after cancel key used=%d reserved=%d, want 40/0", used, reserved)
	}
}

func TestReviewCrossUnitReservationAndTopUpReservedGuard(t *testing.T) {
	pool := setupTestDB(t)
	ctx := context.Background()
	users := repository.NewUserRepo(pool)
	sessions := repository.NewSessionRepo(pool)
	keys := repository.NewAPIKeyRepo(pool)
	settings := repository.NewSettingsRepo(pool)
	logs := repository.NewLogRepo(pool)
	groups := repository.NewPolicyGroupRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	authSvc := auth.NewService(users, sessions, keys, settings, logs)
	billSvc := billing.NewService(billingRepo, settings, logs)

	adminBundle, err := authSvc.Signup(ctx, "admin@example.com", "Admin", "password123")
	if err != nil {
		t.Fatal(err)
	}
	ub, err := authSvc.Signup(ctx, "dev@example.com", "Dev", "password123")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := authSvc.CreateAPIKey(ctx, ub.User.ID, "cli", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Group has 1 token quota; personal has 1 nano-USD. A 1000-token/1000-nano request must be rejected.
	g := *ub.User.PolicyGroup
	g.QuotaMode = domain.QuotaModeTokens
	g.QuotaLimit = 1
	updated, err := groups.Update(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ub.User.PolicyGroup = &updated
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, 0, 1, "seed"); err != nil {
		t.Fatal(err)
	}
	if _, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: ub.User, APIKey: key, EstimatedTokens: 1000, EstimatedNanoUSD: 1000,
	}); err != domain.ErrQuotaExceeded {
		t.Fatalf("expected ErrQuotaExceeded for insufficient cross-unit balance, got %v", err)
	}

	// Top up enough USD: group 1 token + 999 nano-USD must be reserved and deducted proportionally.
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, 0, 999, "seed2"); err != nil {
		t.Fatal(err)
	}
	balBefore, _ := billingRepo.GetBalance(ctx, ub.User.ID)
	if balBefore.TopupNanoUSD != 1000 {
		t.Fatalf("seed balance = %d", balBefore.TopupNanoUSD)
	}
	res, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: ub.User, APIKey: key, EstimatedTokens: 1000, EstimatedNanoUSD: 1000,
	})
	if err != nil {
		t.Fatalf("expected cross-unit reserve success: %v", err)
	}
	if res.ReservedGroupTokens != 1 || res.ReservedTopupNanoUSD != 999 {
		t.Fatalf("unexpected reservation split %+v", res)
	}
	if err := billSvc.Settle(ctx, res, 1000, 1000, true); err != nil {
		t.Fatal(err)
	}
	balAfter, _ := billingRepo.GetBalance(ctx, ub.User.ID)
	if balAfter.TopupNanoUSD != 1 || balAfter.ReservedTopupUSD != 0 {
		t.Fatalf("topup after settle = %+v, want USD balance 1 reserved 0", balAfter)
	}

	// Reverse direction: USD group 1 + personal 1000 tokens covers 1000 tokens/1000 nano.
	// Reset period usage so this direction starts from a clean quota window.
	if _, err := pool.Exec(ctx, `UPDATE quota_usage_periods SET used_tokens=0, used_nano_usd=0, reserved_tokens=0, reserved_nano_usd=0 WHERE user_id=$1`, ub.User.ID); err != nil {
		t.Fatal(err)
	}
	g2 := *ub.User.PolicyGroup
	g2.QuotaMode = domain.QuotaModeUSD
	g2.QuotaLimit = 1
	updated2, err := groups.Update(ctx, g2)
	if err != nil {
		t.Fatal(err)
	}
	ub.User.PolicyGroup = &updated2
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, 999, 0, "tokens"); err != nil {
		t.Fatal(err)
	}
	resUSD, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: ub.User, APIKey: key, EstimatedTokens: 1000, EstimatedNanoUSD: 1000,
	})
	if err != nil {
		t.Fatalf("reverse cross-unit reserve failed: %v", err)
	}
	// 1 USD group + 1 USD top-up remainder + 998 tokens from the 999-token top-up.
	if resUSD.ReservedGroupNanoUSD != 1 || resUSD.ReservedTopupNanoUSD != 1 || resUSD.ReservedTopupTokens != 998 {
		t.Fatalf("reverse reservation split unexpected: %+v", resUSD)
	}
	if err := billSvc.Settle(ctx, resUSD, 1000, 1000, true); err != nil {
		t.Fatal(err)
	}
	balAfter2, _ := billingRepo.GetBalance(ctx, ub.User.ID)
	if balAfter2.TopupTokens != 1 || balAfter2.ReservedTopupTokens != 0 {
		t.Fatalf("topup tokens after reverse settle = %+v, want 1/0", balAfter2)
	}

	// P1-07: admin cannot reduce balance below currently reserved funds.
	if _, err := pool.Exec(ctx, `UPDATE user_balances SET topup_tokens=100, reserved_topup_tokens=60 WHERE user_id=$1`, ub.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, -41, 0, "too much"); err == nil {
		t.Fatal("expected error reducing below reserved amount")
	}
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, -40, 0, "ok"); err != nil {
		t.Fatalf("reducing to exact reserved amount should succeed: %v", err)
	}
}

func TestReviewReservationRecoveryAndIdempotentTopUp(t *testing.T) {
	pool := setupTestDB(t)
	ctx := context.Background()
	users := repository.NewUserRepo(pool)
	sessions := repository.NewSessionRepo(pool)
	keys := repository.NewAPIKeyRepo(pool)
	settings := repository.NewSettingsRepo(pool)
	logs := repository.NewLogRepo(pool)
	groups := repository.NewPolicyGroupRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	authSvc := auth.NewService(users, sessions, keys, settings, logs)
	billSvc := billing.NewService(billingRepo, settings, logs)

	adminBundle, err := authSvc.Signup(ctx, "admin@example.com", "Admin", "password123")
	if err != nil {
		t.Fatal(err)
	}
	ub, err := authSvc.Signup(ctx, "dev@example.com", "Dev", "password123")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := authSvc.CreateAPIKey(ctx, ub.User.ID, "cli", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatal(err)
	}
	g := *ub.User.PolicyGroup
	g.QuotaMode = domain.QuotaModeTokens
	g.QuotaLimit = 1000
	updated, err := groups.Update(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ub.User.PolicyGroup = &updated
	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, ub.User.ID, 100, 0, "seed"); err != nil {
		t.Fatal(err)
	}

	// Pending reservation abandoned by a crash is released on recovery, idempotently.
	res, err := billSvc.Reserve(ctx, billing.ReserveInput{User: ub.User, APIKey: key, EstimatedTokens: 60, EstimatedNanoUSD: 60})
	if err != nil {
		t.Fatal(err)
	}
	if err := billSvc.RecoverReservations(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := billSvc.RecoverReservations(ctx, 0); err != nil {
		t.Fatal(err)
	}
	bal, _ := billingRepo.GetBalance(ctx, ub.User.ID)
	if bal.ReservedTopupTokens != 0 || bal.TopupTokens != 100 {
		t.Fatalf("pending reservation not released cleanly: %+v", bal)
	}
	// Settling the recovered reservation afterwards is a no-op.
	if err := billSvc.Settle(ctx, res, 60, 60, true); err != nil {
		t.Fatal(err)
	}
	bal, _ = billingRepo.GetBalance(ctx, ub.User.ID)
	if bal.TopupTokens != 100 {
		t.Fatalf("released reservation settled twice: %+v", bal)
	}

	// Persisted settling state with actual usage is retried by recovery exactly once.
	// Use zero group quota so the usage comes from the personal top-up balance.
	g.QuotaLimit = 0
	updatedZero, err := groups.Update(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ub.User.PolicyGroup = &updatedZero
	res2, err := billSvc.Reserve(ctx, billing.ReserveInput{User: ub.User, APIKey: key, EstimatedTokens: 60, EstimatedNanoUSD: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE billing_reservations SET status='settling', actual_tokens=20, actual_nano_usd=20, usage_known=true, attempts=1 WHERE id=$1`, res2.ID); err != nil {
		t.Fatal(err)
	}
	if err := billSvc.RecoverReservations(ctx, 0); err != nil {
		t.Fatalf("recover settling: %v", err)
	}
	if err := billSvc.RecoverReservations(ctx, 0); err != nil {
		t.Fatalf("recover settling again: %v", err)
	}
	bal, _ = billingRepo.GetBalance(ctx, ub.User.ID)
	if bal.TopupTokens != 80 || bal.ReservedTopupTokens != 0 {
		t.Fatalf("settled recovery balance = %+v, want topup 80 reserved 0", bal)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM billing_reservations WHERE id=$1`, res2.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "settled" {
		t.Fatalf("reservation status = %q, want settled", status)
	}

	// P1-11 idempotent top-up: same key twice applies once; new key applies again.
	if _, err := billSvc.TopUpUserIdempotent(ctx, adminBundle.User.ID, ub.User.ID, 10, 0, "idem", "key-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := billSvc.TopUpUserIdempotent(ctx, adminBundle.User.ID, ub.User.ID, 10, 0, "idem", "key-1"); err != nil {
		t.Fatal(err)
	}
	bal, _ = billingRepo.GetBalance(ctx, ub.User.ID)
	if bal.TopupTokens != 90 {
		t.Fatalf("idempotent topup balance = %d, want 90", bal.TopupTokens)
	}
	if _, err := billSvc.TopUpUserIdempotent(ctx, adminBundle.User.ID, ub.User.ID, 10, 0, "idem2", "key-2"); err != nil {
		t.Fatal(err)
	}
	bal, _ = billingRepo.GetBalance(ctx, ub.User.ID)
	if bal.TopupTokens != 100 {
		t.Fatalf("second key topup balance = %d, want 100", bal.TopupTokens)
	}
	var ledgerCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM balance_ledger WHERE user_id=$1 AND memo='idem'`, ub.User.ID).Scan(&ledgerCount); err != nil {
		t.Fatal(err)
	}
	if ledgerCount != 1 {
		t.Fatalf("idempotent ledger rows = %d, want 1", ledgerCount)
	}
	_ = time.Second
}
