package billing_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

func resetTestDB(ctx context.Context, pool *pgxpool.Pool) error {
	return db.ResetTestDatabase(ctx, pool, `
		TRUNCATE users, sessions, api_keys, user_balances, quota_usage_periods,
		         balance_ledger, request_logs, audit_logs, virtual_models,
		         upstream_models, provider_instances, policy_group_models,
		         billing_reservations
		RESTART IDENTITY CASCADE;
		DELETE FROM policy_groups WHERE is_system = false;
		UPDATE policy_groups SET quota_mode='tokens', quota_limit=0, reset_cycle='monthly_day', reset_day=1, allow_all_models=true WHERE slug='user';
		UPDATE system_settings SET value_json='true'::jsonb WHERE key='self_signup_enabled';
		UPDATE system_settings SET value_json='"UTC"'::jsonb WHERE key='timezone';
	`)
}

func setupTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	t.Cleanup(pool.Close)
	t.Cleanup(func() {
		_ = resetTestDB(context.Background(), pool)
	})

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate error: %v", err)
	}
	if err := resetTestDB(ctx, pool); err != nil {
		t.Fatalf("reset db error: %v", err)
	}
	return pool
}

func TestConcurrentFirstUserBootstrapAndLockout(t *testing.T) {
	pool := setupTestDB(t)
	ctx := context.Background()

	users := repository.NewUserRepo(pool)
	sessions := repository.NewSessionRepo(pool)
	keys := repository.NewAPIKeyRepo(pool)
	settings := repository.NewSettingsRepo(pool)
	logs := repository.NewLogRepo(pool)
	groups := repository.NewPolicyGroupRepo(pool)

	authSvc := auth.NewService(users, sessions, keys, settings, logs)

	const n = 10
	var wg sync.WaitGroup
	var adminCount atomic.Int32
	var userCount atomic.Int32
	var adminUser domain.User
	var mu sync.Mutex

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bundle, err := authSvc.Signup(ctx, fmt.Sprintf("u%d@example.com", idx), "User", "password123")
			if err != nil {
				t.Errorf("signup %d failed: %v", idx, err)
				return
			}
			if bundle.User.PolicyGroup.IsAdminGroup {
				adminCount.Add(1)
				mu.Lock()
				adminUser = bundle.User
				mu.Unlock()
			} else if bundle.User.PolicyGroup.IsDefaultGroup {
				userCount.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if adminCount.Load() != 1 || userCount.Load() != n-1 {
		t.Fatalf("expected 1 admin and %d regular users, got admin=%d user=%d", n-1, adminCount.Load(), userCount.Load())
	}

	// Lockout protection: cannot delete system group or demote/deactivate last active admin
	userGroup, err := groups.GetBySlug(ctx, "user")
	if err != nil {
		t.Fatalf("GetBySlug user error: %v", err)
	}
	if err := groups.Delete(ctx, userGroup.ID); err != domain.ErrSystemGroupProtected {
		t.Fatalf("expected ErrSystemGroupProtected, got %v", err)
	}
	if _, err := users.UpdatePolicyGroupAndActive(ctx, adminUser.ID, userGroup.ID, true); err != domain.ErrLastAdminProtected {
		t.Fatalf("expected ErrLastAdminProtected on demote, got %v", err)
	}
	if _, err := users.UpdatePolicyGroupAndActive(ctx, adminUser.ID, adminUser.PolicyGroupID, false); err != domain.ErrLastAdminProtected {
		t.Fatalf("expected ErrLastAdminProtected on deactivate, got %v", err)
	}

	// Self-signup disabled blocks new non-first users
	if err := settings.SetMany(ctx, map[string]any{"self_signup_enabled": false}); err != nil {
		t.Fatalf("SetMany error: %v", err)
	}
	if _, err := authSvc.Signup(ctx, "late@example.com", "Late", "password123"); err != domain.ErrSignupDisabled {
		t.Fatalf("expected ErrSignupDisabled, got %v", err)
	}
}

func TestQuotaZeroTopUpSplitRolloverAndConcurrency(t *testing.T) {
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
		t.Fatalf("admin signup error: %v", err)
	}
	userBundle, err := authSvc.Signup(ctx, "dev@example.com", "Dev", "password123")
	if err != nil {
		t.Fatalf("user signup error: %v", err)
	}
	key, _, err := authSvc.CreateAPIKey(ctx, userBundle.User.ID, "cli", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatalf("CreateAPIKey error: %v", err)
	}

	day1 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	// 1. Default user group has quota_limit=0 -> blocked immediately
	_, err = billSvc.Reserve(ctx, billing.ReserveInput{
		User: userBundle.User, APIKey: key, EstimatedTokens: 10, EstimatedNanoUSD: 100, Now: day1,
	})
	if err != domain.ErrQuotaExceeded {
		t.Fatalf("expected ErrQuotaExceeded for quota=0 user, got %v", err)
	}

	// 2. Open default user group to 100 daily tokens & top up 50 tokens
	userGroup := *userBundle.User.PolicyGroup
	userGroup.QuotaMode = domain.QuotaModeTokens
	userGroup.QuotaLimit = 100
	userGroup.ResetCycle = domain.ResetCycleDaily
	updatedGroup, err := groups.Update(ctx, userGroup)
	if err != nil {
		t.Fatalf("Update group error: %v", err)
	}
	userBundle.User.PolicyGroup = &updatedGroup

	if _, err := billSvc.TopUpUser(ctx, adminBundle.User.ID, userBundle.User.ID, 50, 0, "initial bonus"); err != nil {
		t.Fatalf("TopUpUser error: %v", err)
	}

	// 3. Boundary split deduction: consume 120 tokens -> 100 from group quota, 20 from top-up (leaving 30 top-up)
	res, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: userBundle.User, APIKey: key, EstimatedTokens: 80, EstimatedNanoUSD: 100, Now: day1,
	})
	if err != nil {
		t.Fatalf("Reserve error: %v", err)
	}
	if err := billSvc.Settle(ctx, res, 120, 1200, true); err != nil {
		t.Fatalf("Settle error: %v", err)
	}

	bal, err := billingRepo.GetBalance(ctx, userBundle.User.ID)
	if err != nil {
		t.Fatalf("GetBalance error: %v", err)
	}
	if bal.TopupTokens != 30 {
		t.Fatalf("expected 30 topup tokens remaining after boundary split, got %d", bal.TopupTokens)
	}

	// 4. Period rollover on day2 resets daily group quota to 100 while preserving 30 topup tokens
	day2 := day1.Add(24 * time.Hour)
	// Total remaining on day2 = 100 (group) + 30 (topup) = 130.
	// Wait: test concurrent saturation with 10 goroutines each requesting 10 tokens (10*10=100) vs let's consume 105 first leaving 25!
	res2, err := billSvc.Reserve(ctx, billing.ReserveInput{
		User: userBundle.User, APIKey: key, EstimatedTokens: 10, EstimatedNanoUSD: 10, Now: day2,
	})
	if err != nil {
		t.Fatalf("day2 Reserve error: %v", err)
	}
	if err := billSvc.Settle(ctx, res2, 105, 1000, true); err != nil {
		t.Fatalf("day2 Settle error: %v", err)
	}
	// Now group remaining = 0, topup remaining = 25.
	bal, _ = billingRepo.GetBalance(ctx, userBundle.User.ID)
	if bal.TopupTokens != 25 {
		t.Fatalf("expected 25 topup tokens remaining, got %d", bal.TopupTokens)
	}

	// Concurrent saturation: 10 goroutines each trying to reserve 10 tokens -> strictly 2 succeed, 8 get ErrQuotaExceeded
	var okCount, deniedCount atomic.Int32
	var wg sync.WaitGroup
	var reservationsMu sync.Mutex
	var held []*billing.Reservation

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := billSvc.Reserve(ctx, billing.ReserveInput{
				User: userBundle.User, APIKey: key, EstimatedTokens: 10, EstimatedNanoUSD: 10, Now: day2,
			})
			if err == nil {
				okCount.Add(1)
				reservationsMu.Lock()
				held = append(held, r)
				reservationsMu.Unlock()
			} else if err == domain.ErrQuotaExceeded {
				deniedCount.Add(1)
			} else {
				t.Errorf("unexpected Reserve error: %v", err)
			}
		}()
	}
	wg.Wait()

	if okCount.Load() != 2 || deniedCount.Load() != 8 {
		t.Fatalf("concurrent saturation failed: ok=%d denied=%d (want 2, 8)", okCount.Load(), deniedCount.Load())
	}

	// Release with usageKnown=false (e.g. failed upstream): preserves balance 25!
	for _, r := range held {
		if err := billSvc.Settle(ctx, r, 0, 0, false); err != nil {
			t.Fatalf("release Settle error: %v", err)
		}
	}
	bal, _ = billingRepo.GetBalance(ctx, userBundle.User.ID)
	if bal.TopupTokens != 25 || bal.ReservedTopupTokens != 0 {
		t.Fatalf("expected preserved 25 topup tokens and 0 reserved, got %+v", bal)
	}
}
