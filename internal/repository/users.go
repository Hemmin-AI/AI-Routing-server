package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userBootstrapAdvisoryLockID int64 = 732194812
const adminLockoutAdvisoryLockID int64 = 732194813

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(pool *pgxpool.Pool) *UserRepo {
	return &UserRepo{pool: pool}
}

func (r *UserRepo) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&count)
	return count, err
}

// CreateUserBootstrap atomically assigns the first registered user to the 'admin' group
// (bypassing self_signup_enabled) and subsequent users to the default 'user' group
// (respecting self_signup_enabled).
func (r *UserRepo) CreateUserBootstrap(ctx context.Context, email, displayName, passwordHash string) (domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", userBootstrapAdvisoryLockID); err != nil {
		return domain.User{}, err
	}

	var existingCount int64
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&existingCount); err != nil {
		return domain.User{}, err
	}

	var groupID uuid.UUID
	if existingCount == 0 {
		if err := tx.QueryRow(ctx, "SELECT id FROM policy_groups WHERE is_admin_group = true LIMIT 1").Scan(&groupID); err != nil {
			return domain.User{}, fmt.Errorf("find admin policy group: %w", err)
		}
	} else {
		var signupEnabled bool
		var raw []byte
		if err := tx.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key = 'self_signup_enabled'").Scan(&raw); err == nil {
			_ = json.Unmarshal(raw, &signupEnabled)
		} else {
			signupEnabled = true
		}
		if !signupEnabled {
			return domain.User{}, domain.ErrSignupDisabled
		}
		if err := tx.QueryRow(ctx, "SELECT id FROM policy_groups WHERE is_default_group = true LIMIT 1").Scan(&groupID); err != nil {
			return domain.User{}, fmt.Errorf("find default policy group: %w", err)
		}
	}

	userID := uuid.New()
	onboardingDone := existingCount == 0
	_, err = tx.Exec(ctx, `
		INSERT INTO users (id, email, display_name, password_hash, policy_group_id, is_active, onboarding_completed)
		VALUES ($1, $2, $3, $4, $5, true, $6)
	`, userID, email, displayName, passwordHash, groupID, onboardingDone)
	if err != nil {
		return domain.User{}, mapPGError(err)
	}

	if _, err := tx.Exec(ctx, "INSERT INTO user_balances (user_id, topup_tokens, topup_nano_usd) VALUES ($1, 0, 0)", userID); err != nil {
		return domain.User{}, mapPGError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return r.GetWithGroupByID(ctx, userID)
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	return r.getOneWithGroup(ctx, "u.email = $1", email)
}

func (r *UserRepo) GetWithGroupByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return r.getOneWithGroup(ctx, "u.id = $1", id)
}

func (r *UserRepo) getOneWithGroup(ctx context.Context, where string, arg any) (domain.User, error) {
	var u domain.User
	var g domain.PolicyGroup
	var permBytes []byte
	err := r.pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.display_name, u.password_hash, u.policy_group_id, u.is_active,
		       u.data_sharing_enabled, u.onboarding_completed, u.consented_logging_signature,
		       u.created_at, u.updated_at,
		       g.id, g.slug, g.name, g.description, g.is_system, g.is_admin_group, g.is_default_group,
		       g.allow_all_models, g.quota_mode, g.quota_limit, g.reset_cycle, g.reset_day, g.reset_interval_days,
		       g.rpm_limit, g.tpm_limit, g.permissions,
		       g.log_force_override, g.log_user_choice_override, g.log_self_view_override, g.log_self_delete_override, g.log_self_usage_override,
		       g.created_at, g.updated_at
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE `+where, arg,
	).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &u.PolicyGroupID, &u.IsActive,
		&u.DataSharingEnabled, &u.OnboardingCompleted, &u.ConsentedLoggingSignature,
		&u.CreatedAt, &u.UpdatedAt,
		&g.ID, &g.Slug, &g.Name, &g.Description, &g.IsSystem, &g.IsAdminGroup, &g.IsDefaultGroup,
		&g.AllowAllModels, &g.QuotaMode, &g.QuotaLimit, &g.ResetCycle, &g.ResetDay, &g.ResetIntervalDays,
		&g.RPMLimit, &g.TPMLimit, &permBytes,
		&g.LogForceOverride, &g.LogUserChoiceOverride, &g.LogSelfViewOverride, &g.LogSelfDeleteOverride, &g.LogSelfUsageOverride,
		&g.CreatedAt, &g.UpdatedAt,
	)
	if err != nil {
		return u, mapPGError(err)
	}
	if err := json.Unmarshal(permBytes, &g.Permissions); err != nil {
		return u, fmt.Errorf("unmarshal group permissions: %w", err)
	}
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	ids, err := (&PolicyGroupRepo{pool: r.pool}).GetAllowedModelIDs(ctx, g.ID)
	if err != nil {
		return u, err
	}
	g.AllowedModelIDs = ids
	u.PolicyGroup = &g
	return u, nil
}

func (r *UserRepo) List(ctx context.Context) ([]domain.User, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.email, u.display_name, u.policy_group_id, u.is_active,
		       u.data_sharing_enabled, u.onboarding_completed, u.created_at, u.updated_at,
		       g.id, g.slug, g.name, g.quota_mode, g.quota_limit, g.is_admin_group
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		ORDER BY u.created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []domain.User
	for rows.Next() {
		var u domain.User
		var g domain.PolicyGroup
		if err := rows.Scan(
			&u.ID, &u.Email, &u.DisplayName, &u.PolicyGroupID, &u.IsActive,
			&u.DataSharingEnabled, &u.OnboardingCompleted, &u.CreatedAt, &u.UpdatedAt,
			&g.ID, &g.Slug, &g.Name, &g.QuotaMode, &g.QuotaLimit, &g.IsAdminGroup,
		); err != nil {
			return nil, err
		}
		u.PolicyGroup = &g
		list = append(list, u)
	}
	return list, rows.Err()
}

// UpdatePolicyGroupAndActive updates a user's group and active state while preventing
// lockout of the last remaining active administrator.
func (r *UserRepo) UpdatePolicyGroupAndActive(ctx context.Context, userID uuid.UUID, newGroupID uuid.UUID, isActive bool) (domain.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", adminLockoutAdvisoryLockID); err != nil {
		return domain.User{}, err
	}

	var currentGroupID uuid.UUID
	var currentIsAdmin bool
	var currentActive bool
	err = tx.QueryRow(ctx, `
		SELECT u.policy_group_id, g.is_admin_group, u.is_active
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE u.id = $1
		FOR UPDATE
	`, userID).Scan(&currentGroupID, &currentIsAdmin, &currentActive)
	if err != nil {
		return domain.User{}, mapPGError(err)
	}

	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, "SELECT is_admin_group FROM policy_groups WHERE id = $1", newGroupID).Scan(&targetIsAdmin); err != nil {
		return domain.User{}, mapPGError(err)
	}

	if currentIsAdmin && currentActive && (!targetIsAdmin || !isActive) {
		var otherActiveAdmins int64
		err := tx.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM users u
			JOIN policy_groups g ON g.id = u.policy_group_id
			WHERE g.is_admin_group = true AND u.is_active = true AND u.id <> $1
		`, userID).Scan(&otherActiveAdmins)
		if err != nil {
			return domain.User{}, err
		}
		if otherActiveAdmins == 0 {
			return domain.User{}, domain.ErrLastAdminProtected
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET policy_group_id = $2, is_active = $3, updated_at = now()
		WHERE id = $1
	`, userID, newGroupID, isActive); err != nil {
		return domain.User{}, mapPGError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return r.GetWithGroupByID(ctx, userID)
}

func (r *UserRepo) UpdatePreferences(ctx context.Context, userID uuid.UUID, dataSharing *bool, completeOnboarding bool) (domain.User, error) {
	if dataSharing != nil && completeOnboarding {
		_, err := r.pool.Exec(ctx, `
			UPDATE users
			SET data_sharing_enabled = $2, onboarding_completed = true, updated_at = now()
			WHERE id = $1
		`, userID, *dataSharing)
		if err != nil {
			return domain.User{}, mapPGError(err)
		}
	} else if dataSharing != nil {
		_, err := r.pool.Exec(ctx, `
			UPDATE users
			SET data_sharing_enabled = $2, updated_at = now()
			WHERE id = $1
		`, userID, *dataSharing)
		if err != nil {
			return domain.User{}, mapPGError(err)
		}
	} else if completeOnboarding {
		_, err := r.pool.Exec(ctx, `
			UPDATE users
			SET onboarding_completed = true, updated_at = now()
			WHERE id = $1
		`, userID)
		if err != nil {
			return domain.User{}, mapPGError(err)
		}
	}
	return r.GetWithGroupByID(ctx, userID)
}

func (r *UserRepo) UpdateConsentedLoggingSignature(ctx context.Context, userID uuid.UUID, sig string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET consented_logging_signature = $2, updated_at = now() WHERE id = $1
	`, userID, sig)
	return mapPGError(err)
}
