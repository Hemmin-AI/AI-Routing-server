package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	return r.createUserBootstrap(ctx, email, displayName, passwordHash, "", "")
}

// CreateUserBootstrapWithEmailVerification atomically consumes a signup email
// verification challenge and creates the user in one transaction, so failed
// attempts (validation, duplicate email, etc.) do not burn the code.
func (r *UserRepo) CreateUserBootstrapWithEmailVerification(
	ctx context.Context,
	email, displayName, passwordHash, verifyEmail, verifyHash string,
) (domain.User, error) {
	return r.createUserBootstrap(ctx, email, displayName, passwordHash, verifyEmail, verifyHash)
}

func (r *UserRepo) createUserBootstrap(ctx context.Context, email, displayName, passwordHash, verifyEmail, verifyHash string) (domain.User, error) {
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

	if verifyHash != "" {
		verTarget := strings.ToLower(strings.TrimSpace(verifyEmail))
		tag, verr := tx.Exec(ctx, `
			UPDATE auth_challenges
			SET consumed_at = now()
			WHERE id = $1 AND challenge_type = 'email_verify' AND target_email = $2
			  AND consumed_at IS NULL AND expires_at > now()
		`, verifyHash, verTarget)
		if verr != nil {
			return domain.User{}, mapPGError(verr)
		}
		if tag.RowsAffected() == 0 {
			// A wrong guess is counted per target address; after a small number
			// of failures all outstanding codes for the address are invalidated.
			_, _ = tx.Exec(ctx, `
				UPDATE auth_challenges SET attempts = attempts + 1
				WHERE target_email = $1 AND challenge_type = 'email_verify'
				  AND consumed_at IS NULL AND expires_at > now()
			`, verTarget)
			_, _ = tx.Exec(ctx, `
				UPDATE auth_challenges SET consumed_at = now()
				WHERE target_email = $1 AND challenge_type = 'email_verify'
				  AND consumed_at IS NULL AND attempts >= 5
			`, verTarget)
			_ = tx.Commit(ctx)
			return domain.User{}, domain.ErrEmailVerificationRequired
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

// CreateUserWithInvite atomically validates and redeems an invite link, creates the user in the invite's
// pre-assigned policy group, and credits any initial top-up tokens/USD with a balance ledger entry.
func (r *UserRepo) CreateUserWithInvite(
	ctx context.Context,
	email, displayName, passwordHash, inviteCode string,
) (domain.User, domain.InviteLink, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	inviteCode = strings.TrimSpace(inviteCode)

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, domain.InviteLink{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var inv domain.InviteLink
	err = tx.QueryRow(ctx, `
		SELECT id, code, created_by, policy_group_id, initial_topup_tokens, initial_topup_nano_usd,
		       invited_email, memo, max_uses, used_count, expires_at, revoked_at, created_at
		FROM invite_links
		WHERE code = $1
		FOR UPDATE
	`, inviteCode).Scan(
		&inv.ID, &inv.Code, &inv.CreatedBy, &inv.PolicyGroupID, &inv.InitialTopupTokens, &inv.InitialTopupNanoUSD,
		&inv.InvitedEmail, &inv.Memo, &inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.RevokedAt, &inv.CreatedAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return domain.User{}, domain.InviteLink{}, domain.ErrInviteInvalid
		}
		return domain.User{}, domain.InviteLink{}, mapPGError(err)
	}
	now := time.Now().UTC()
	if inv.RevokedAt != nil || (inv.ExpiresAt != nil && !inv.ExpiresAt.After(now)) || (inv.MaxUses > 0 && inv.UsedCount >= inv.MaxUses) {
		return domain.User{}, domain.InviteLink{}, domain.ErrInviteInvalid
	}
	if inv.InvitedEmail != "" && !strings.EqualFold(strings.TrimSpace(inv.InvitedEmail), email) {
		return domain.User{}, domain.InviteLink{}, domain.ErrInviteInvalid
	}
	if err := inviteIssuerAuthorizedTx(ctx, tx, inv.CreatedBy, inv.PolicyGroupID); err != nil {
		return domain.User{}, domain.InviteLink{}, err
	}

	userID := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO users (id, email, display_name, password_hash, policy_group_id, is_active, onboarding_completed)
		VALUES ($1, $2, $3, $4, $5, true, false)
	`, userID, email, displayName, passwordHash, inv.PolicyGroupID)
	if err != nil {
		return domain.User{}, domain.InviteLink{}, mapPGError(err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_balances (user_id, topup_tokens, topup_nano_usd)
		VALUES ($1, $2, $3)
	`, userID, inv.InitialTopupTokens, inv.InitialTopupNanoUSD); err != nil {
		return domain.User{}, domain.InviteLink{}, mapPGError(err)
	}

	if inv.InitialTopupTokens > 0 || inv.InitialTopupNanoUSD > 0 {
		memo := inv.Memo
		if memo == "" {
			memo = "Invite initial credit (" + inv.ID.String() + ")"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO balance_ledger (id, user_id, actor_user_id, delta_tokens, delta_nano_usd, memo)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, uuid.New(), userID, inv.CreatedBy, inv.InitialTopupTokens, inv.InitialTopupNanoUSD, memo); err != nil {
			return domain.User{}, domain.InviteLink{}, mapPGError(err)
		}
	}

	if _, err := tx.Exec(ctx, "UPDATE invite_links SET used_count = used_count + 1 WHERE id = $1", inv.ID); err != nil {
		return domain.User{}, domain.InviteLink{}, mapPGError(err)
	}
	inv.UsedCount++

	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, domain.InviteLink{}, err
	}
	user, err := r.GetWithGroupByID(ctx, userID)
	return user, inv, err
}

// inviteIssuerAuthorizedTx revalidates that the invite creator still exists, is
// active, and currently holds every permission and log-view scope granted by the
// invite's target policy group. Fails closed when the creator is missing.
func inviteIssuerAuthorizedTx(ctx context.Context, tx pgx.Tx, createdBy *uuid.UUID, targetGroupID uuid.UUID) error {
	if createdBy == nil {
		return domain.ErrInviteInvalid
	}
	var active bool
	var creatorGroupID uuid.UUID
	var raw []byte
	err := tx.QueryRow(ctx, `
		SELECT u.is_active, u.policy_group_id, g.permissions
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE u.id = $1
	`, *createdBy).Scan(&active, &creatorGroupID, &raw)
	if err != nil || !active {
		return domain.ErrInviteInvalid
	}
	var creatorPerms []string
	if err := json.Unmarshal(raw, &creatorPerms); err != nil {
		return domain.ErrInviteInvalid
	}
	var targetRaw []byte
	if err := tx.QueryRow(ctx, `SELECT permissions FROM policy_groups WHERE id = $1`, targetGroupID).Scan(&targetRaw); err != nil {
		return domain.ErrInviteInvalid
	}
	var targetPerms []string
	if err := json.Unmarshal(targetRaw, &targetPerms); err != nil {
		return domain.ErrInviteInvalid
	}
	creatorScopes, err := scopesForGroupTx(ctx, tx, creatorGroupID)
	if err != nil {
		return domain.ErrInviteInvalid
	}
	targetScopes, err := scopesForGroupTx(ctx, tx, targetGroupID)
	if err != nil {
		return domain.ErrInviteInvalid
	}
	if !GroupGrantCovered(creatorPerms, creatorScopes, targetPerms, targetScopes) {
		return domain.ErrInviteInvalid
	}
	return nil
}

func scopesForGroupTx(ctx context.Context, tx pgx.Tx, groupID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT target_group_id FROM policy_group_log_scopes WHERE policy_group_id = $1`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func containsPerm(perms []string, p string) bool {
	for _, x := range perms {
		if x == p {
			return true
		}
	}
	return false
}

// GroupGrantCovered reports whether callerPerms/callerScopes cover all
// permissions and log-view scopes of the target group.
func GroupGrantCovered(callerPerms []string, callerScopes []uuid.UUID, targetPerms []string, targetScopes []uuid.UUID) bool {
	for _, p := range targetPerms {
		if !domain.HasPermission(callerPerms, p) {
			return false
		}
	}
	if len(targetScopes) == 0 {
		return true
	}
	needBodyScope := containsPerm(targetPerms, domain.PermAdminLogsScopedBody)
	needMetaScope := containsPerm(targetPerms, domain.PermAdminLogsScopedMetadata)
	globalCovers := true
	if needBodyScope && !domain.HasPermission(callerPerms, domain.PermAdminLogsBody) {
		globalCovers = false
	}
	if needMetaScope && !domain.HasPermission(callerPerms, domain.PermAdminLogsMetadata) {
		globalCovers = false
	}
	if !needBodyScope && !needMetaScope {
		// Target uses scoped log scopes without a global permission: require subset.
		globalCovers = false
	}
	if globalCovers {
		return true
	}
	for _, targetGID := range targetScopes {
		found := false
		for _, callerGID := range callerScopes {
			if callerGID == targetGID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// FindOrCreateExternalUser resolves an OIDC/SAML login into an existing account (matching external_idp+subject
// or email) or creates a new user in the default 'user' group (quota 0) if autoCreate is true.
func (r *UserRepo) FindOrCreateExternalUser(
	ctx context.Context,
	idp, subject, email, displayName string,
	emailVerified, autoCreate bool,
) (domain.User, bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	subject = strings.TrimSpace(subject)
	idp = strings.TrimSpace(idp)

	if idp != "" && subject != "" {
		u, err := r.getOneWithGroup(ctx, "u.external_idp = $1 AND u.external_subject = $2", idp, subject)
		if err == nil {
			return u, false, nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return domain.User{}, false, err
		}
	}
	if email != "" {
		u, err := r.GetByEmail(ctx, email)
		if err == nil {
			if !emailVerified {
				return domain.User{}, false, fmt.Errorf("%w: external identity email is not verified", domain.ErrUnauthorized)
			}
			if u.ExternalIdP == "" && u.ExternalSubject == "" {
				// Do not auto-link an external identity to an existing local account
				// that has a local password: otherwise whoever pre-registered the
				// email with a password keeps password access to the SSO-linked account.
				if strings.TrimSpace(u.PasswordHash) != "" {
					return domain.User{}, false, fmt.Errorf("%w: an existing local account with this email requires local login", domain.ErrUnauthorized)
				}
				if idp != "" && subject != "" {
					tag, uerr := r.pool.Exec(ctx, `
						UPDATE users
						SET external_idp = $2, external_subject = $3, updated_at = now()
						WHERE id = $1 AND external_idp = '' AND external_subject = ''
					`, u.ID, idp, subject)
					if uerr != nil {
						return domain.User{}, false, mapPGError(uerr)
					}
					if tag.RowsAffected() == 0 {
						return domain.User{}, false, fmt.Errorf("%w: account was linked concurrently", domain.ErrUnauthorized)
					}
					// Revoke any sessions created before the external link so they
					// cannot be used to access the now SSO-linked account.
					_, _ = r.pool.Exec(ctx, "UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL", u.ID)
					u.ExternalIdP = idp
					u.ExternalSubject = subject
				}
				return u, false, nil
			}
			if u.ExternalIdP == idp && u.ExternalSubject == subject {
				return u, false, nil
			}
			return domain.User{}, false, fmt.Errorf("%w: email is already linked to a different external identity", domain.ErrUnauthorized)
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return domain.User{}, false, err
		}
	}
	if !autoCreate {
		return domain.User{}, false, domain.ErrSignupDisabled
	}

	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", userBootstrapAdvisoryLockID); err != nil {
		return domain.User{}, false, err
	}

	// Another concurrent login for the same external identity may have created
	// the user while this request waited for the lock.
	if idp != "" && subject != "" {
		var existingID uuid.UUID
		err := tx.QueryRow(ctx, "SELECT id FROM users WHERE external_idp = $1 AND external_subject = $2", idp, subject).Scan(&existingID)
		if err == nil {
			if cerr := tx.Commit(ctx); cerr != nil {
				return domain.User{}, false, cerr
			}
			u, gerr := r.GetWithGroupByID(ctx, existingID)
			return u, false, gerr
		}
		if err != pgx.ErrNoRows {
			return domain.User{}, false, err
		}
	}

	var existingCount int64
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&existingCount); err != nil {
		return domain.User{}, false, err
	}

	var groupID uuid.UUID
	if existingCount == 0 {
		if err := tx.QueryRow(ctx, "SELECT id FROM policy_groups WHERE is_admin_group = true LIMIT 1").Scan(&groupID); err != nil {
			return domain.User{}, false, fmt.Errorf("find admin policy group: %w", err)
		}
	} else {
		if err := tx.QueryRow(ctx, "SELECT id FROM policy_groups WHERE is_default_group = true LIMIT 1").Scan(&groupID); err != nil {
			return domain.User{}, false, fmt.Errorf("find default policy group: %w", err)
		}
	}

	userID := uuid.New()
	onboardingDone := existingCount == 0
	_, err = tx.Exec(ctx, `
		INSERT INTO users (id, email, display_name, password_hash, policy_group_id, is_active, onboarding_completed, external_idp, external_subject)
		VALUES ($1, $2, $3, '', $4, true, $5, $6, $7)
	`, userID, email, displayName, groupID, onboardingDone, idp, subject)
	if err != nil {
		return domain.User{}, false, mapPGError(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO user_balances (user_id, topup_tokens, topup_nano_usd) VALUES ($1, 0, 0)", userID); err != nil {
		return domain.User{}, false, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, false, err
	}
	u, err := r.GetWithGroupByID(ctx, userID)
	return u, true, err
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	return r.getOneWithGroup(ctx, "u.email = $1", email)
}

func (r *UserRepo) GetWithGroupByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return r.getOneWithGroup(ctx, "u.id = $1", id)
}

func (r *UserRepo) getOneWithGroup(ctx context.Context, where string, args ...any) (domain.User, error) {
	var u domain.User
	var g domain.PolicyGroup
	var permBytes []byte
	var recoveryBytes []byte
	err := r.pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.display_name, u.password_hash, u.policy_group_id, u.is_active,
		       u.data_sharing_enabled, u.onboarding_completed, u.consented_logging_signature,
		       u.totp_enabled, u.totp_secret_enc, u.totp_pending_secret_enc, u.totp_recovery_hashes, u.totp_verified_at,
		       u.external_idp, u.external_subject,
		       u.created_at, u.updated_at,
		       g.id, g.slug, g.name, g.description, g.is_system, g.is_admin_group, g.is_default_group,
		       g.allow_all_models, g.quota_mode, g.quota_limit, g.reset_cycle, g.reset_day, g.reset_interval_days,
		       g.rpm_limit, g.tpm_limit, g.permissions,
		       g.log_force_override, g.log_user_choice_override, g.log_self_view_override, g.log_self_delete_override, g.log_self_usage_override,
		       g.created_at, g.updated_at
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE `+where, args...,
	).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash, &u.PolicyGroupID, &u.IsActive,
		&u.DataSharingEnabled, &u.OnboardingCompleted, &u.ConsentedLoggingSignature,
		&u.TOTPEnabled, &u.TOTPSecretEnc, &u.TOTPPendingSecretEnc, &recoveryBytes, &u.TOTPVerifiedAt,
		&u.ExternalIdP, &u.ExternalSubject,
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
	if len(recoveryBytes) > 0 {
		_ = json.Unmarshal(recoveryBytes, &u.TOTPRecoveryHashes)
	}
	if u.TOTPRecoveryHashes == nil {
		u.TOTPRecoveryHashes = []string{}
	}
	pgRepo := &PolicyGroupRepo{pool: r.pool}
	ids, err := pgRepo.GetAllowedModelIDs(ctx, g.ID)
	if err != nil {
		return u, err
	}
	g.AllowedModelIDs = ids
	scopeIDs, err := pgRepo.GetLogViewGroupIDs(ctx, g.ID)
	if err != nil {
		return u, err
	}
	g.LogViewGroupIDs = scopeIDs
	u.PolicyGroup = &g
	return u, nil
}

func (r *UserRepo) List(ctx context.Context) ([]domain.User, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.email, u.display_name, u.policy_group_id, u.is_active,
		       u.data_sharing_enabled, u.onboarding_completed, u.totp_enabled, u.external_idp,
		       u.created_at, u.updated_at,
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
			&u.DataSharingEnabled, &u.OnboardingCompleted, &u.TOTPEnabled, &u.ExternalIdP,
			&u.CreatedAt, &u.UpdatedAt,
			&g.ID, &g.Slug, &g.Name, &g.QuotaMode, &g.QuotaLimit, &g.IsAdminGroup,
		); err != nil {
			return nil, err
		}
		u.PolicyGroup = &g
		list = append(list, u)
	}
	return list, rows.Err()
}

// ListScopedForLogs returns users visible within the caller's AdminLogScope.
func (r *UserRepo) ListScopedForLogs(ctx context.Context, scope domain.AdminLogScope) ([]domain.User, error) {
	if scope.AllowAll {
		return r.List(ctx)
	}
	if len(scope.AllowedGroupIDs) == 0 {
		return []domain.User{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.email, u.display_name, u.policy_group_id, u.is_active,
		       u.data_sharing_enabled, u.onboarding_completed, u.totp_enabled, u.external_idp,
		       u.created_at, u.updated_at,
		       g.id, g.slug, g.name, g.quota_mode, g.quota_limit, g.is_admin_group
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE u.policy_group_id = ANY($1)
		ORDER BY u.created_at ASC
	`, scope.AllowedGroupIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []domain.User{}
	for rows.Next() {
		var u domain.User
		var g domain.PolicyGroup
		if err := rows.Scan(
			&u.ID, &u.Email, &u.DisplayName, &u.PolicyGroupID, &u.IsActive,
			&u.DataSharingEnabled, &u.OnboardingCompleted, &u.TOTPEnabled, &u.ExternalIdP,
			&u.CreatedAt, &u.UpdatedAt,
			&g.ID, &g.Slug, &g.Name, &g.QuotaMode, &g.QuotaLimit, &g.IsAdminGroup,
		); err != nil {
			return nil, err
		}
		u.PolicyGroup = &g
		list = append(list, u)
	}
	return list, rows.Err()
}

// GetDefaultPolicyGroupLogging returns logging override flags for the default user group.
func (r *UserRepo) GetDefaultPolicyGroupLogging(ctx context.Context) (domain.PolicyGroup, error) {
	return getPolicyGroupLogging(ctx, r.pool, "WHERE is_default_group = true", nil)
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

	// Disabling an account revokes all of its sessions so they cannot resume
	// when the account is re-enabled later.
	if !isActive {
		if _, err := tx.Exec(ctx, `
			UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL
		`, userID); err != nil {
			return domain.User{}, err
		}
	}
	// Deactivating or moving a user to another group shrinks their authority;
	// revoke unredeemed invites they created so those cannot outlive it.
	if !isActive || newGroupID != currentGroupID {
		if _, err := tx.Exec(ctx, `
			UPDATE invite_links SET revoked_at = now()
			WHERE created_by = $1 AND revoked_at IS NULL
			  AND (max_uses = 0 OR used_count < max_uses)
		`, userID); err != nil {
			return domain.User{}, err
		}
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

func (r *UserRepo) UpdatePasswordHash(ctx context.Context, userID uuid.UUID, passwordHash string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1
	`, userID, passwordHash); err != nil {
		return mapPGError(err)
	}
	// Rotating the password revokes existing sessions and pending MFA logins
	// started with the old password.
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id = $1 AND challenge_type = 'mfa_login'`, userID); err != nil {
		// Older schemas may not have this challenge type; ignore a constraint error.
		if !isUndefinedTableOrCheckErr(err) {
			return err
		}
	}
	return tx.Commit(ctx)
}

func isUndefinedTableOrCheckErr(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "violates check constraint"))
}

func (r *UserRepo) UpdateConsentedLoggingSignature(ctx context.Context, userID uuid.UUID, sig string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET consented_logging_signature = $2, updated_at = now() WHERE id = $1
	`, userID, sig)
	return mapPGError(err)
}

// TOTP 2FA persistence & CLI recovery methods

func (r *UserRepo) SetPendingTOTPSecret(ctx context.Context, userID uuid.UUID, encSecret string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE users SET totp_pending_secret_enc = $2, updated_at = now() WHERE id = $1 AND totp_enabled = false
	`, userID, encSecret)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: two-factor authentication is already enabled", domain.ErrValidation)
	}
	return nil
}

func (r *UserRepo) EnableTOTP(ctx context.Context, userID uuid.UUID, encSecret string, recoveryHashes []string) error {
	raw, err := json.Marshal(recoveryHashes)
	if err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE users
		SET totp_enabled = true,
		    totp_secret_enc = $2,
		    totp_pending_secret_enc = '',
		    totp_recovery_hashes = $3,
		    totp_verified_at = now(),
		    updated_at = now()
		WHERE id = $1 AND totp_enabled = false
	`, userID, encSecret, raw)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: two-factor authentication is already enabled", domain.ErrValidation)
	}
	// Evict password-only sessions issued before 2FA enrollment.
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// VerifyAndRecordTOTPStep atomically records the matched TOTP time step and
// rejects reuse of the same or an earlier step.
func (r *UserRepo) VerifyAndRecordTOTPStep(ctx context.Context, userID uuid.UUID, step int64) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE users
		SET totp_last_used_step = $2
		WHERE id = $1 AND totp_last_used_step < $2
	`, userID, step)
	if err != nil {
		return false, mapPGError(err)
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteChallengesForUserType removes outstanding challenges of a type for a user.
func (r *UserRepo) DeleteChallengesForUserType(ctx context.Context, userID uuid.UUID, challengeType string) error {
	_, err := r.pool.Exec(ctx, `
		DELETE FROM auth_challenges WHERE user_id = $1 AND challenge_type = $2
	`, userID, challengeType)
	return err
}

func (r *UserRepo) ConsumeRecoveryHash(ctx context.Context, userID uuid.UUID, hash string) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var raw []byte
	if err := tx.QueryRow(ctx, "SELECT totp_recovery_hashes FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&raw); err != nil {
		return false, mapPGError(err)
	}
	var hashes []string
	_ = json.Unmarshal(raw, &hashes)

	found := false
	remaining := make([]string, 0, len(hashes))
	for _, h := range hashes {
		if !found && h == hash {
			found = true
			continue
		}
		remaining = append(remaining, h)
	}
	if !found {
		return false, nil
	}
	updated, err := json.Marshal(remaining)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET totp_recovery_hashes = $2, updated_at = now() WHERE id = $1", userID, updated); err != nil {
		return false, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *UserRepo) DisableTOTP(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE users
		SET totp_enabled = false,
		    totp_secret_enc = '',
		    totp_pending_secret_enc = '',
		    totp_recovery_hashes = '[]'::jsonb,
		    totp_verified_at = NULL,
		    totp_last_used_step = 0,
		    updated_at = now()
		WHERE id = $1
	`, userID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	// Changing the second-factor state invalidates existing sessions.
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PromoteToSystemAdminByEmail is used by the CLI `recover-admin` recovery command.
func (r *UserRepo) PromoteToSystemAdminByEmail(ctx context.Context, email string) (domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var adminGroupID uuid.UUID
	if err := r.pool.QueryRow(ctx, "SELECT id FROM policy_groups WHERE is_admin_group = true LIMIT 1").Scan(&adminGroupID); err != nil {
		return domain.User{}, mapPGError(err)
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE users SET policy_group_id = $2, is_active = true, updated_at = now() WHERE email = $1
	`, email, adminGroupID)
	if err != nil {
		return domain.User{}, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.User{}, domain.ErrNotFound
	}
	return r.GetByEmail(ctx, email)
}

// ResetTOTPByEmail is used by the CLI `reset-2fa` recovery command.
func (r *UserRepo) ResetTOTPByEmail(ctx context.Context, email string) (domain.User, error) {
	u, err := r.GetByEmail(ctx, email)
	if err != nil {
		return domain.User{}, err
	}
	if err := r.DisableTOTP(ctx, u.ID); err != nil {
		return domain.User{}, err
	}
	return r.GetWithGroupByID(ctx, u.ID)
}

// ListUpdateAdminEmails returns active user emails that hold admin.update or wildcard permission.
func (r *UserRepo) ListUpdateAdminEmails(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT u.email
		FROM users u
		JOIN policy_groups g ON g.id = u.policy_group_id
		WHERE u.is_active = true
		  AND (g.permissions @> '["*"]'::jsonb OR g.permissions @> '["admin.update"]'::jsonb)
		ORDER BY u.email ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		emails = append(emails, email)
	}
	return emails, rows.Err()
}
