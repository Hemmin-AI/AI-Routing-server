package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PolicyGroupRepo struct {
	pool *pgxpool.Pool
}

func NewPolicyGroupRepo(pool *pgxpool.Pool) *PolicyGroupRepo {
	return &PolicyGroupRepo{pool: pool}
}

func (r *PolicyGroupRepo) List(ctx context.Context) ([]domain.PolicyGroup, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, slug, name, description, is_system, is_admin_group, is_default_group,
		       allow_all_models, quota_mode, quota_limit, reset_cycle, reset_day, reset_interval_days,
		       rpm_limit, tpm_limit, permissions,
		       log_force_override, log_user_choice_override, log_self_view_override, log_self_delete_override, log_self_usage_override,
		       created_at, updated_at
		FROM policy_groups
		ORDER BY is_admin_group DESC, is_default_group DESC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []domain.PolicyGroup
	for rows.Next() {
		var g domain.PolicyGroup
		var permBytes []byte
		if err := rows.Scan(
			&g.ID, &g.Slug, &g.Name, &g.Description, &g.IsSystem, &g.IsAdminGroup, &g.IsDefaultGroup,
			&g.AllowAllModels, &g.QuotaMode, &g.QuotaLimit, &g.ResetCycle, &g.ResetDay, &g.ResetIntervalDays,
			&g.RPMLimit, &g.TPMLimit, &permBytes,
			&g.LogForceOverride, &g.LogUserChoiceOverride, &g.LogSelfViewOverride, &g.LogSelfDeleteOverride, &g.LogSelfUsageOverride,
			&g.CreatedAt, &g.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(permBytes, &g.Permissions); err != nil {
			return nil, fmt.Errorf("unmarshal permissions: %w", err)
		}
		if g.Permissions == nil {
			g.Permissions = []string{}
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range groups {
		ids, err := r.GetAllowedModelIDs(ctx, groups[i].ID)
		if err != nil {
			return nil, err
		}
		groups[i].AllowedModelIDs = ids
		scopeIDs, err := r.GetLogViewGroupIDs(ctx, groups[i].ID)
		if err != nil {
			return nil, err
		}
		groups[i].LogViewGroupIDs = scopeIDs
	}
	return groups, nil
}

func (r *PolicyGroupRepo) GetByID(ctx context.Context, id uuid.UUID) (domain.PolicyGroup, error) {
	return r.getOne(ctx, r.pool, "id = $1", id)
}

func (r *PolicyGroupRepo) GetBySlug(ctx context.Context, slug string) (domain.PolicyGroup, error) {
	return r.getOne(ctx, r.pool, "slug = $1", slug)
}

func (r *PolicyGroupRepo) getOne(ctx context.Context, q DBTX, where string, arg any) (domain.PolicyGroup, error) {
	var g domain.PolicyGroup
	var permBytes []byte
	err := q.QueryRow(ctx, `
		SELECT id, slug, name, description, is_system, is_admin_group, is_default_group,
		       allow_all_models, quota_mode, quota_limit, reset_cycle, reset_day, reset_interval_days,
		       rpm_limit, tpm_limit, permissions,
		       log_force_override, log_user_choice_override, log_self_view_override, log_self_delete_override, log_self_usage_override,
		       created_at, updated_at
		FROM policy_groups
		WHERE `+where, arg,
	).Scan(
		&g.ID, &g.Slug, &g.Name, &g.Description, &g.IsSystem, &g.IsAdminGroup, &g.IsDefaultGroup,
		&g.AllowAllModels, &g.QuotaMode, &g.QuotaLimit, &g.ResetCycle, &g.ResetDay, &g.ResetIntervalDays,
		&g.RPMLimit, &g.TPMLimit, &permBytes,
		&g.LogForceOverride, &g.LogUserChoiceOverride, &g.LogSelfViewOverride, &g.LogSelfDeleteOverride, &g.LogSelfUsageOverride,
		&g.CreatedAt, &g.UpdatedAt,
	)
	if err != nil {
		return g, mapPGError(err)
	}
	if err := json.Unmarshal(permBytes, &g.Permissions); err != nil {
		return g, fmt.Errorf("unmarshal permissions: %w", err)
	}
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	ids, err := r.getAllowedModelIDsTx(ctx, q, g.ID)
	if err != nil {
		return g, err
	}
	g.AllowedModelIDs = ids
	scopeIDs, err := r.getLogViewGroupIDsTx(ctx, q, g.ID)
	if err != nil {
		return g, err
	}
	g.LogViewGroupIDs = scopeIDs
	return g, nil
}

func (r *PolicyGroupRepo) GetLogViewGroupIDs(ctx context.Context, groupID uuid.UUID) ([]uuid.UUID, error) {
	return r.getLogViewGroupIDsTx(ctx, r.pool, groupID)
}

func (r *PolicyGroupRepo) getLogViewGroupIDsTx(ctx context.Context, q DBTX, groupID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, "SELECT target_group_id FROM policy_group_log_scopes WHERE policy_group_id = $1", groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *PolicyGroupRepo) GetAllowedModelIDs(ctx context.Context, groupID uuid.UUID) ([]uuid.UUID, error) {
	return r.getAllowedModelIDsTx(ctx, r.pool, groupID)
}

func (r *PolicyGroupRepo) getAllowedModelIDsTx(ctx context.Context, q DBTX, groupID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, "SELECT virtual_model_id FROM policy_group_models WHERE policy_group_id = $1", groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *PolicyGroupRepo) Create(ctx context.Context, g domain.PolicyGroup) (domain.PolicyGroup, error) {
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	if g.ResetDay < 1 || g.ResetDay > 31 {
		g.ResetDay = 1
	}
	if g.ResetIntervalDays < 1 {
		g.ResetIntervalDays = 30
	}
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	permBytes, err := json.Marshal(g.Permissions)
	if err != nil {
		return g, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return g, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		INSERT INTO policy_groups (
			id, slug, name, description, is_system, is_admin_group, is_default_group,
			allow_all_models, quota_mode, quota_limit, reset_cycle, reset_day, reset_interval_days,
			rpm_limit, tpm_limit, permissions,
			log_force_override, log_user_choice_override, log_self_view_override, log_self_delete_override, log_self_usage_override
		) VALUES ($1,$2,$3,$4,false,false,false,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
	`, g.ID, g.Slug, g.Name, g.Description,
		g.AllowAllModels, g.QuotaMode, g.QuotaLimit, g.ResetCycle, g.ResetDay, g.ResetIntervalDays,
		g.RPMLimit, g.TPMLimit, permBytes,
		g.LogForceOverride, g.LogUserChoiceOverride, g.LogSelfViewOverride, g.LogSelfDeleteOverride, g.LogSelfUsageOverride,
	)
	if err != nil {
		return g, mapPGError(err)
	}

	if err := replaceGroupModels(ctx, tx, g.ID, g.AllowedModelIDs); err != nil {
		return g, err
	}
	if err := replaceGroupLogScopes(ctx, tx, g.ID, g.LogViewGroupIDs); err != nil {
		return g, err
	}
	if err := tx.Commit(ctx); err != nil {
		return g, err
	}
	return r.GetByID(ctx, g.ID)
}

func (r *PolicyGroupRepo) Update(ctx context.Context, g domain.PolicyGroup) (domain.PolicyGroup, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return g, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := r.getOne(ctx, tx, "id = $1", g.ID)
	if err != nil {
		return g, err
	}
	if existing.IsAdminGroup && !domain.HasPermission(g.Permissions, domain.PermAll) {
		return g, fmt.Errorf("%w: system admin group must retain wildcard permission", domain.ErrValidation)
	}
	if g.ResetDay < 1 || g.ResetDay > 31 {
		g.ResetDay = 1
	}
	if g.ResetIntervalDays < 1 {
		g.ResetIntervalDays = 30
	}
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	permBytes, err := json.Marshal(g.Permissions)
	if err != nil {
		return g, err
	}

	_, err = tx.Exec(ctx, `
		UPDATE policy_groups
		SET name = $2, description = $3, allow_all_models = $4,
		    quota_mode = $5, quota_limit = $6, reset_cycle = $7,
		    reset_day = $8, reset_interval_days = $9,
		    rpm_limit = $10, tpm_limit = $11, permissions = $12,
		    log_force_override = $13, log_user_choice_override = $14,
		    log_self_view_override = $15, log_self_delete_override = $16, log_self_usage_override = $17,
		    updated_at = now()
		WHERE id = $1
	`, g.ID, g.Name, g.Description, g.AllowAllModels,
		g.QuotaMode, g.QuotaLimit, g.ResetCycle, g.ResetDay, g.ResetIntervalDays,
		g.RPMLimit, g.TPMLimit, permBytes,
		g.LogForceOverride, g.LogUserChoiceOverride, g.LogSelfViewOverride, g.LogSelfDeleteOverride, g.LogSelfUsageOverride,
	)
	if err != nil {
		return g, mapPGError(err)
	}

	if err := replaceGroupModels(ctx, tx, g.ID, g.AllowedModelIDs); err != nil {
		return g, err
	}
	if err := replaceGroupLogScopes(ctx, tx, g.ID, g.LogViewGroupIDs); err != nil {
		return g, err
	}
	if err := tx.Commit(ctx); err != nil {
		return g, err
	}
	return r.GetByID(ctx, g.ID)
}

func (r *PolicyGroupRepo) Delete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := r.getOne(ctx, tx, "id = $1", id)
	if err != nil {
		return err
	}
	if existing.IsSystem {
		return domain.ErrSystemGroupProtected
	}
	var userCount int
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE policy_group_id = $1", id).Scan(&userCount); err != nil {
		return err
	}
	if userCount > 0 {
		return fmt.Errorf("%w: group still has %d assigned users", domain.ErrConflict, userCount)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM policy_groups WHERE id = $1", id); err != nil {
		return mapPGError(err)
	}
	return tx.Commit(ctx)
}

func replaceGroupModels(ctx context.Context, tx DBTX, groupID uuid.UUID, modelIDs []uuid.UUID) error {
	if _, err := tx.Exec(ctx, "DELETE FROM policy_group_models WHERE policy_group_id = $1", groupID); err != nil {
		return err
	}
	for _, mid := range modelIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO policy_group_models (policy_group_id, virtual_model_id)
			VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, groupID, mid); err != nil {
			return mapPGError(err)
		}
	}
	return nil
}

func replaceGroupLogScopes(ctx context.Context, tx DBTX, groupID uuid.UUID, targetGroupIDs []uuid.UUID) error {
	if _, err := tx.Exec(ctx, "DELETE FROM policy_group_log_scopes WHERE policy_group_id = $1", groupID); err != nil {
		return err
	}
	for _, tid := range targetGroupIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO policy_group_log_scopes (policy_group_id, target_group_id)
			VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, groupID, tid); err != nil {
			return mapPGError(err)
		}
	}
	return nil
}

// DefaultPolicyGroupTemplates returns ready-to-use enterprise role presets (docs/policy-groups.md).
func DefaultPolicyGroupTemplates() []domain.PolicyGroupTemplate {
	return []domain.PolicyGroupTemplate{
		{
			Slug:        "ops-admin",
			Name:        "운영 관리자",
			Description: "시스템 설정·프로바이더·모델·사용자·비용 관리 권한 (대화 본문 열람 제외)",
			QuotaMode:   domain.QuotaModeUnlimited,
			QuotaLimit:  0,
			ResetCycle:  domain.ResetCycleNever,
			Permissions: []string{
				domain.PermSelfKeys,
				domain.PermSelfUsage,
				domain.PermSelfBYOK,
				domain.PermSelfPlayground,
				domain.PermAdminSettings,
				domain.PermAdminUpdate,
				domain.PermAdminProviders,
				domain.PermAdminModels,
				domain.PermAdminUsers,
				domain.PermAdminGroups,
				domain.PermAdminBilling,
				domain.PermAdminLogsMetadata,
			},
		},
		{
			Slug:        "auditor",
			Name:        "전사 감사자",
			Description: "전체 사용자 요청 메타데이터·대화 본문 열람 및 데이터셋 내보내기 전용 권한",
			QuotaMode:   domain.QuotaModeTokens,
			QuotaLimit:  0,
			ResetCycle:  domain.ResetCycleMonthlyDay,
			Permissions: []string{
				domain.PermSelfKeys,
				domain.PermSelfUsage,
				domain.PermAdminLogsMetadata,
				domain.PermAdminLogsBody,
				domain.PermAdminLogsExport,
			},
		},
		{
			Slug:        "team-auditor",
			Name:        "지정 그룹 감사자",
			Description: "관리자가 지정한 특정 정책 그룹 소속 사용자의 기록과 대화 본문만 열람",
			QuotaMode:   domain.QuotaModeTokens,
			QuotaLimit:  0,
			ResetCycle:  domain.ResetCycleMonthlyDay,
			Permissions: []string{
				domain.PermSelfKeys,
				domain.PermSelfUsage,
				domain.PermAdminLogsScopedMetadata,
				domain.PermAdminLogsScopedBody,
			},
		},
	}
}
