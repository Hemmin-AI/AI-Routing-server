package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ProviderRepo struct {
	pool *pgxpool.Pool
}

func NewProviderRepo(pool *pgxpool.Pool) *ProviderRepo {
	return &ProviderRepo{pool: pool}
}

func (r *ProviderRepo) ListProviders(ctx context.Context) ([]domain.ProviderInstance, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, adapter_type, base_url, auth_type, encrypted_credentials, extra_headers, enabled, created_at, updated_at
		FROM provider_instances
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []domain.ProviderInstance{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *ProviderRepo) GetProvider(ctx context.Context, id uuid.UUID) (domain.ProviderInstance, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, name, adapter_type, base_url, auth_type, encrypted_credentials, extra_headers, enabled, created_at, updated_at
		FROM provider_instances
		WHERE id = $1
	`, id)
	return scanProvider(row)
}

func scanProvider(row interface{ Scan(dest ...any) error }) (domain.ProviderInstance, error) {
	var p domain.ProviderInstance
	var hdrBytes []byte
	err := row.Scan(
		&p.ID, &p.Name, &p.AdapterType, &p.BaseURL, &p.AuthType,
		&p.EncryptedCredentials, &hdrBytes, &p.Enabled, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return p, mapPGError(err)
	}
	p.HasCredentials = p.EncryptedCredentials != ""
	p.ExtraHeaders = map[string]string{}
	if len(hdrBytes) > 0 {
		_ = json.Unmarshal(hdrBytes, &p.ExtraHeaders)
	}
	return p, nil
}

func (r *ProviderRepo) CreateProvider(ctx context.Context, p domain.ProviderInstance) (domain.ProviderInstance, error) {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	if p.ExtraHeaders == nil {
		p.ExtraHeaders = map[string]string{}
	}
	hdrBytes, err := json.Marshal(p.ExtraHeaders)
	if err != nil {
		return p, err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO provider_instances (id, name, adapter_type, base_url, auth_type, encrypted_credentials, extra_headers, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, p.ID, p.Name, p.AdapterType, p.BaseURL, p.AuthType, p.EncryptedCredentials, hdrBytes, p.Enabled)
	if err != nil {
		return p, mapPGError(err)
	}
	return r.GetProvider(ctx, p.ID)
}

func (r *ProviderRepo) UpdateProvider(ctx context.Context, p domain.ProviderInstance, replaceCredentials bool) (domain.ProviderInstance, error) {
	if p.ExtraHeaders == nil {
		p.ExtraHeaders = map[string]string{}
	}
	hdrBytes, err := json.Marshal(p.ExtraHeaders)
	if err != nil {
		return p, err
	}
	var errExec error
	var rowsAffected int64
	if replaceCredentials {
		tag, err := r.pool.Exec(ctx, `
			UPDATE provider_instances
			SET name = $2, adapter_type = $3, base_url = $4, auth_type = $5,
			    encrypted_credentials = $6, extra_headers = $7, enabled = $8, updated_at = now()
			WHERE id = $1
		`, p.ID, p.Name, p.AdapterType, p.BaseURL, p.AuthType, p.EncryptedCredentials, hdrBytes, p.Enabled)
		errExec, rowsAffected = err, tag.RowsAffected()
	} else {
		tag, err := r.pool.Exec(ctx, `
			UPDATE provider_instances
			SET name = $2, adapter_type = $3, base_url = $4, auth_type = $5,
			    extra_headers = $6, enabled = $7, updated_at = now()
			WHERE id = $1
		`, p.ID, p.Name, p.AdapterType, p.BaseURL, p.AuthType, hdrBytes, p.Enabled)
		errExec, rowsAffected = err, tag.RowsAffected()
	}
	if errExec != nil {
		return p, mapPGError(errExec)
	}
	if rowsAffected == 0 {
		return p, domain.ErrNotFound
	}
	return r.GetProvider(ctx, p.ID)
}

// UpdateProviderCredentials replaces only the encrypted credentials of a
// provider instance. It is used by OAuth token refresh/login flows so they do
// not overwrite concurrent provider configuration edits.
func (r *ProviderRepo) UpdateProviderCredentials(ctx context.Context, id uuid.UUID, encrypted string) (domain.ProviderInstance, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE provider_instances
		SET encrypted_credentials = $2, updated_at = now()
		WHERE id = $1
	`, id, encrypted)
	if err != nil {
		return domain.ProviderInstance{}, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ProviderInstance{}, domain.ErrNotFound
	}
	return r.GetProvider(ctx, id)
}

func (r *ProviderRepo) DeleteProvider(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM provider_instances WHERE id = $1", id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ProviderRepo) ListUpstreamModels(ctx context.Context) ([]domain.UpstreamModel, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.provider_instance_id, p.name, p.adapter_type,
		       u.upstream_model_id, u.display_name, u.pricing_version,
		       u.input_nano_usd_per_mtok, u.output_nano_usd_per_mtok,
		       u.cache_read_nano_usd_per_mtok, u.cache_write_nano_usd_per_mtok,
		       u.reasoning_nano_usd_per_mtok, u.embedding_nano_usd_per_mtok,
		       u.long_context_threshold_tokens, u.long_context_input_nano_usd_per_mtok,
		       u.long_context_output_nano_usd_per_mtok, u.pricing_tiers,
		       u.supported_reasoning_efforts, u.default_reasoning_effort,
		       u.enabled, u.created_at, u.updated_at
		FROM upstream_models u
		JOIN provider_instances p ON p.id = u.provider_instance_id
		ORDER BY p.name ASC, u.upstream_model_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []domain.UpstreamModel{}
	for rows.Next() {
		m, err := scanUpstreamModel(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *ProviderRepo) GetUpstreamModel(ctx context.Context, id uuid.UUID) (domain.UpstreamModel, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT u.id, u.provider_instance_id, p.name, p.adapter_type,
		       u.upstream_model_id, u.display_name, u.pricing_version,
		       u.input_nano_usd_per_mtok, u.output_nano_usd_per_mtok,
		       u.cache_read_nano_usd_per_mtok, u.cache_write_nano_usd_per_mtok,
		       u.reasoning_nano_usd_per_mtok, u.embedding_nano_usd_per_mtok,
		       u.long_context_threshold_tokens, u.long_context_input_nano_usd_per_mtok,
		       u.long_context_output_nano_usd_per_mtok, u.pricing_tiers,
		       u.supported_reasoning_efforts, u.default_reasoning_effort,
		       u.enabled, u.created_at, u.updated_at
		FROM upstream_models u
		JOIN provider_instances p ON p.id = u.provider_instance_id
		WHERE u.id = $1
	`, id)
	return scanUpstreamModel(row)
}

func scanUpstreamModel(row interface{ Scan(dest ...any) error }) (domain.UpstreamModel, error) {
	var m domain.UpstreamModel
	var tiersRaw []byte
	err := row.Scan(
		&m.ID, &m.ProviderInstanceID, &m.ProviderName, &m.AdapterType,
		&m.UpstreamModelID, &m.DisplayName, &m.PricingVersion,
		&m.InputNanoUSDPerMTok, &m.OutputNanoUSDPerMTok,
		&m.CacheReadNanoUSDPerMTok, &m.CacheWriteNanoUSDPerMTok,
		&m.ReasoningNanoUSDPerMTok, &m.EmbeddingNanoUSDPerMTok,
		&m.LongContextThresholdTokens, &m.LongContextInputNanoUSDPerMTok,
		&m.LongContextOutputNanoUSDPerMTok, &tiersRaw,
		&m.SupportedReasoningEfforts, &m.DefaultReasoningEffort,
		&m.Enabled, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return m, mapPGError(err)
	}
	m.PricingTiers = []domain.PricingTier{}
	if len(tiersRaw) > 0 {
		_ = json.Unmarshal(tiersRaw, &m.PricingTiers)
		if m.PricingTiers == nil {
			m.PricingTiers = []domain.PricingTier{}
		}
	}
	if m.SupportedReasoningEfforts == nil {
		m.SupportedReasoningEfforts = []string{}
	}
	return m, nil
}

func marshalPricingTiers(tiers []domain.PricingTier) []byte {
	if len(tiers) == 0 {
		return []byte("[]")
	}
	raw, err := json.Marshal(tiers)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

func (r *ProviderRepo) CreateUpstreamModel(ctx context.Context, m domain.UpstreamModel) (domain.UpstreamModel, error) {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	if m.DisplayName == "" {
		m.DisplayName = m.UpstreamModelID
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO upstream_models (
			id, provider_instance_id, upstream_model_id, display_name, pricing_version,
			input_nano_usd_per_mtok, output_nano_usd_per_mtok,
			cache_read_nano_usd_per_mtok, cache_write_nano_usd_per_mtok,
			reasoning_nano_usd_per_mtok, embedding_nano_usd_per_mtok,
			long_context_threshold_tokens, long_context_input_nano_usd_per_mtok,
			long_context_output_nano_usd_per_mtok, pricing_tiers,
			supported_reasoning_efforts, default_reasoning_effort, enabled
		) VALUES ($1,$2,$3,$4,1,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb,$15::text[],$16,$17)
	`, m.ID, m.ProviderInstanceID, m.UpstreamModelID, m.DisplayName,
		m.InputNanoUSDPerMTok, m.OutputNanoUSDPerMTok,
		m.CacheReadNanoUSDPerMTok, m.CacheWriteNanoUSDPerMTok,
		m.ReasoningNanoUSDPerMTok, m.EmbeddingNanoUSDPerMTok,
		m.LongContextThresholdTokens, m.LongContextInputNanoUSDPerMTok,
		m.LongContextOutputNanoUSDPerMTok, marshalPricingTiers(m.PricingTiers),
		normalizeEffortsArg(m.SupportedReasoningEfforts), strings.TrimSpace(m.DefaultReasoningEffort), m.Enabled,
	)
	if err != nil {
		return m, mapPGError(err)
	}
	return r.GetUpstreamModel(ctx, m.ID)
}

func (r *ProviderRepo) UpdateUpstreamModel(ctx context.Context, m domain.UpstreamModel) (domain.UpstreamModel, error) {
	if m.DisplayName == "" {
		m.DisplayName = m.UpstreamModelID
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE upstream_models
		SET provider_instance_id = $2,
		    upstream_model_id = $3,
		    display_name = $4,
		    pricing_version = pricing_version + 1,
		    input_nano_usd_per_mtok = $5,
		    output_nano_usd_per_mtok = $6,
		    cache_read_nano_usd_per_mtok = $7,
		    cache_write_nano_usd_per_mtok = $8,
		    reasoning_nano_usd_per_mtok = $9,
		    embedding_nano_usd_per_mtok = $10,
		    long_context_threshold_tokens = $11,
		    long_context_input_nano_usd_per_mtok = $12,
		    long_context_output_nano_usd_per_mtok = $13,
		    pricing_tiers = $14::jsonb,
		    supported_reasoning_efforts = $15::text[],
		    default_reasoning_effort = $16,
		    enabled = $17,
		    updated_at = now()
		WHERE id = $1
	`, m.ID, m.ProviderInstanceID, m.UpstreamModelID, m.DisplayName,
		m.InputNanoUSDPerMTok, m.OutputNanoUSDPerMTok,
		m.CacheReadNanoUSDPerMTok, m.CacheWriteNanoUSDPerMTok,
		m.ReasoningNanoUSDPerMTok, m.EmbeddingNanoUSDPerMTok,
		m.LongContextThresholdTokens, m.LongContextInputNanoUSDPerMTok,
		m.LongContextOutputNanoUSDPerMTok, marshalPricingTiers(m.PricingTiers),
		normalizeEffortsArg(m.SupportedReasoningEfforts), strings.TrimSpace(m.DefaultReasoningEffort), m.Enabled,
	)
	if err != nil {
		return m, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return m, domain.ErrNotFound
	}
	return r.GetUpstreamModel(ctx, m.ID)
}

func effortListContains(efforts []string, target string) bool {
	for _, e := range efforts {
		if strings.EqualFold(strings.TrimSpace(e), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func normalizeEffortsArg(efforts []string) []string {
	if efforts == nil {
		return []string{}
	}
	out := make([]string, 0, len(efforts))
	seen := make(map[string]struct{}, len(efforts))
	for _, e := range efforts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if _, dup := seen[e]; dup {
			continue
		}
		seen[e] = struct{}{}
		out = append(out, e)
	}
	return out
}

// UpdateUpstreamModelCapabilities updates only the reasoning effort capability
// metadata for an upstream model.
func (r *ProviderRepo) UpdateUpstreamModelCapabilities(ctx context.Context, id uuid.UUID, efforts []string, defaultEffort string) (domain.UpstreamModel, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE upstream_models
		SET supported_reasoning_efforts = $2::text[],
		    default_reasoning_effort = $3,
		    updated_at = now()
		WHERE id = $1
	`, id, normalizeEffortsArg(efforts), strings.ToLower(strings.TrimSpace(defaultEffort)))
	if err != nil {
		return domain.UpstreamModel{}, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.UpstreamModel{}, domain.ErrNotFound
	}
	return r.GetUpstreamModel(ctx, id)
}

// UpdateUpstreamModelsPricing updates only pricing-related columns for the given
// models in a single transaction and bumps each model's pricing_version.
func (r *ProviderRepo) UpdateUpstreamModelsPricing(ctx context.Context, models []domain.UpstreamModel) error {
	if len(models) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, m := range models {
		if _, err := tx.Exec(ctx, `
			UPDATE upstream_models
			SET input_nano_usd_per_mtok = $2,
			    output_nano_usd_per_mtok = $3,
			    cache_read_nano_usd_per_mtok = $4,
			    cache_write_nano_usd_per_mtok = $5,
			    reasoning_nano_usd_per_mtok = $6,
			    embedding_nano_usd_per_mtok = $7,
			    long_context_threshold_tokens = $8,
			    long_context_input_nano_usd_per_mtok = $9,
			    long_context_output_nano_usd_per_mtok = $10,
			    pricing_tiers = $11::jsonb,
			    pricing_version = pricing_version + 1,
			    updated_at = now()
			WHERE id = $1
		`, m.ID, m.InputNanoUSDPerMTok, m.OutputNanoUSDPerMTok,
			m.CacheReadNanoUSDPerMTok, m.CacheWriteNanoUSDPerMTok,
			m.ReasoningNanoUSDPerMTok, m.EmbeddingNanoUSDPerMTok,
			m.LongContextThresholdTokens, m.LongContextInputNanoUSDPerMTok,
			m.LongContextOutputNanoUSDPerMTok, marshalPricingTiers(m.PricingTiers),
		); err != nil {
			return mapPGError(err)
		}
	}
	return tx.Commit(ctx)
}

// UpstreamModelImportItem describes one model selected for import from a provider.
type UpstreamModelImportItem struct {
	UpstreamModelID           string
	DisplayName               string
	SupportedReasoningEfforts []string
	DefaultReasoningEffort    string
}

// ModelImportResult reports how many upstream and virtual models were created or skipped.
type ModelImportResult struct {
	CreatedUpstream   int      `json:"created_upstream"`
	SkippedUpstream   int      `json:"skipped_upstream"`
	CreatedVirtual    int      `json:"created_virtual"`
	SkippedVirtual    int      `json:"skipped_virtual"`
	VirtualModelNames []string `json:"virtual_model_names,omitempty"`
}

// ImportUpstreamModels inserts upstream models for a provider, skipping models that
// already exist for that provider. When createVirtualModels is true, a virtual model
// with the same name is also created (with the upstream model as its sole target)
// unless a virtual model with that name already exists.
func (r *ProviderRepo) ImportUpstreamModels(ctx context.Context, providerID uuid.UUID, items []UpstreamModelImportItem, createVirtualModels bool) (ModelImportResult, error) {
	res := ModelImportResult{}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, item := range items {
		modelID := strings.TrimSpace(item.UpstreamModelID)
		if modelID == "" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = modelID
		}
		newID := uuid.New()
		efforts := normalizeEffortsArg(item.SupportedReasoningEfforts)
		defaultEffort := strings.ToLower(strings.TrimSpace(item.DefaultReasoningEffort))
		tag, err := tx.Exec(ctx, `
			INSERT INTO upstream_models (id, provider_instance_id, upstream_model_id, display_name, supported_reasoning_efforts, default_reasoning_effort, enabled)
			VALUES ($1, $2, $3, $4, $5::text[], $6, true)
			ON CONFLICT (provider_instance_id, upstream_model_id) DO NOTHING
		`, newID, providerID, modelID, display, efforts, defaultEffort)
		if err != nil {
			return res, mapPGError(err)
		}
		var upstreamID uuid.UUID
		if tag.RowsAffected() > 0 {
			res.CreatedUpstream++
			upstreamID = newID
		} else {
			res.SkippedUpstream++
			if err := tx.QueryRow(ctx, `
				SELECT id FROM upstream_models WHERE provider_instance_id = $1 AND upstream_model_id = $2
			`, providerID, modelID).Scan(&upstreamID); err != nil {
				return res, mapPGError(err)
			}
			if len(efforts) > 0 || defaultEffort != "" {
				var existingEfforts []string
				var existingDefault string
				if err := tx.QueryRow(ctx, `
					SELECT supported_reasoning_efforts, default_reasoning_effort
					FROM upstream_models WHERE id = $1 FOR UPDATE
				`, upstreamID).Scan(&existingEfforts, &existingDefault); err != nil {
					return res, mapPGError(err)
				}
				finalEfforts := existingEfforts
				if len(efforts) > 0 {
					finalEfforts = efforts
				}
				finalDefault := strings.ToLower(strings.TrimSpace(existingDefault))
				if defaultEffort != "" {
					finalDefault = defaultEffort
				}
				if finalDefault != "" && len(finalEfforts) > 0 && !effortListContains(finalEfforts, finalDefault) {
					finalDefault = ""
				}
				if _, err := tx.Exec(ctx, `
					UPDATE upstream_models
					SET supported_reasoning_efforts = $2::text[],
					    default_reasoning_effort = $3,
					    updated_at = now()
					WHERE id = $1
				`, upstreamID, normalizeEffortsArg(finalEfforts), finalDefault); err != nil {
					return res, mapPGError(err)
				}
			}
		}

		if !createVirtualModels {
			continue
		}
		var existingVM uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM virtual_models WHERE name = $1`, modelID).Scan(&existingVM)
		if err == nil {
			res.SkippedVirtual++
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return res, mapPGError(err)
		}
		vmID := uuid.New()
		if _, err := tx.Exec(ctx, `
			INSERT INTO virtual_models (id, name, description, aliases, unsupported_feature_policy, enabled)
			VALUES ($1, $2, '', '{}'::text[], 'error', true)
		`, vmID, modelID); err != nil {
			return res, mapPGError(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO virtual_model_targets (id, virtual_model_id, upstream_model_id, priority, weight, enabled)
			VALUES ($1, $2, $3, 100, 100, true)
		`, uuid.New(), vmID, upstreamID); err != nil {
			return res, mapPGError(err)
		}
		res.CreatedVirtual++
		res.VirtualModelNames = append(res.VirtualModelNames, modelID)
	}

	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	return res, nil
}

func (r *ProviderRepo) DeleteUpstreamModel(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM upstream_models WHERE id = $1", id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ProviderRepo) ListVirtualModels(ctx context.Context) ([]domain.VirtualModel, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, description, aliases, unsupported_feature_policy, enabled, created_at, updated_at
		FROM virtual_models
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	models := []domain.VirtualModel{}
	for rows.Next() {
		var vm domain.VirtualModel
		if err := rows.Scan(
			&vm.ID, &vm.Name, &vm.Description, &vm.Aliases,
			&vm.UnsupportedFeaturePolicy, &vm.Enabled, &vm.CreatedAt, &vm.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if vm.Aliases == nil {
			vm.Aliases = []string{}
		}
		models = append(models, vm)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return models, nil
	}
	// Load all virtual model targets in a single query to avoid N+1 target
	// lookups when many virtual models are registered.
	targetRows, err := r.pool.Query(ctx, `
		SELECT t.id, t.virtual_model_id, t.upstream_model_id, t.priority, t.weight, t.enabled,
		       u.upstream_model_id, p.id, p.name, p.adapter_type
		FROM virtual_model_targets t
		JOIN upstream_models u ON u.id = t.upstream_model_id
		JOIN provider_instances p ON p.id = u.provider_instance_id
		ORDER BY t.virtual_model_id, t.priority ASC, t.created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer targetRows.Close()
	targetsByModel := make(map[uuid.UUID][]domain.VirtualModelTarget, len(models))
	for targetRows.Next() {
		var t domain.VirtualModelTarget
		if err := targetRows.Scan(
			&t.ID, &t.VirtualModelID, &t.UpstreamModelID, &t.Priority, &t.Weight, &t.Enabled,
			&t.UpstreamModelCode, &t.ProviderInstanceID, &t.ProviderName, &t.AdapterType,
		); err != nil {
			return nil, err
		}
		targetsByModel[t.VirtualModelID] = append(targetsByModel[t.VirtualModelID], t)
	}
	if err := targetRows.Err(); err != nil {
		return nil, err
	}
	for i := range models {
		if targets, ok := targetsByModel[models[i].ID]; ok {
			models[i].Targets = targets
		} else {
			models[i].Targets = []domain.VirtualModelTarget{}
		}
	}
	return models, nil
}

func (r *ProviderRepo) ListAllowedVirtualModelsForGroup(ctx context.Context, g domain.PolicyGroup) ([]domain.VirtualModel, error) {
	all, err := r.ListVirtualModels(ctx)
	if err != nil {
		return nil, err
	}
	allowedSet := make(map[uuid.UUID]struct{}, len(g.AllowedModelIDs))
	for _, id := range g.AllowedModelIDs {
		allowedSet[id] = struct{}{}
	}
	var out []domain.VirtualModel
	for _, vm := range all {
		if !vm.Enabled {
			continue
		}
		if !g.AllowAllModels {
			if _, ok := allowedSet[vm.ID]; !ok {
				continue
			}
		}
		out = append(out, vm)
	}
	return out, nil
}

func (r *ProviderRepo) GetVirtualModel(ctx context.Context, id uuid.UUID) (domain.VirtualModel, error) {
	var vm domain.VirtualModel
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, description, aliases, unsupported_feature_policy, enabled, created_at, updated_at
		FROM virtual_models
		WHERE id = $1
	`, id).Scan(
		&vm.ID, &vm.Name, &vm.Description, &vm.Aliases,
		&vm.UnsupportedFeaturePolicy, &vm.Enabled, &vm.CreatedAt, &vm.UpdatedAt,
	)
	if err != nil {
		return vm, mapPGError(err)
	}
	if vm.Aliases == nil {
		vm.Aliases = []string{}
	}
	targets, err := r.listTargetsForVirtualModel(ctx, vm.ID)
	if err != nil {
		return vm, err
	}
	vm.Targets = targets
	return vm, nil
}

func (r *ProviderRepo) listTargetsForVirtualModel(ctx context.Context, vmID uuid.UUID) ([]domain.VirtualModelTarget, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, t.virtual_model_id, t.upstream_model_id, t.priority, t.weight, t.enabled,
		       u.upstream_model_id, p.id, p.name, p.adapter_type
		FROM virtual_model_targets t
		JOIN upstream_models u ON u.id = t.upstream_model_id
		JOIN provider_instances p ON p.id = u.provider_instance_id
		WHERE t.virtual_model_id = $1
		ORDER BY t.priority ASC, t.created_at ASC
	`, vmID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []domain.VirtualModelTarget{}
	for rows.Next() {
		var t domain.VirtualModelTarget
		if err := rows.Scan(
			&t.ID, &t.VirtualModelID, &t.UpstreamModelID, &t.Priority, &t.Weight, &t.Enabled,
			&t.UpstreamModelCode, &t.ProviderInstanceID, &t.ProviderName, &t.AdapterType,
		); err != nil {
			return nil, err
		}
		targets = append(targets, t)
	}
	return targets, rows.Err()
}

func (r *ProviderRepo) CreateVirtualModel(ctx context.Context, vm domain.VirtualModel) (domain.VirtualModel, error) {
	if vm.ID == uuid.Nil {
		vm.ID = uuid.New()
	}
	if vm.Aliases == nil {
		vm.Aliases = []string{}
	}
	if vm.UnsupportedFeaturePolicy == "" {
		vm.UnsupportedFeaturePolicy = domain.UnsupportedPolicyError
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return vm, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		INSERT INTO virtual_models (id, name, description, aliases, unsupported_feature_policy, enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, vm.ID, vm.Name, vm.Description, vm.Aliases, vm.UnsupportedFeaturePolicy, vm.Enabled)
	if err != nil {
		return vm, mapPGError(err)
	}
	if err := replaceVirtualModelTargets(ctx, tx, vm.ID, vm.Targets); err != nil {
		return vm, err
	}
	if err := tx.Commit(ctx); err != nil {
		return vm, err
	}
	return r.GetVirtualModel(ctx, vm.ID)
}

func (r *ProviderRepo) UpdateVirtualModel(ctx context.Context, vm domain.VirtualModel) (domain.VirtualModel, error) {
	if vm.Aliases == nil {
		vm.Aliases = []string{}
	}
	if vm.UnsupportedFeaturePolicy == "" {
		vm.UnsupportedFeaturePolicy = domain.UnsupportedPolicyError
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return vm, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE virtual_models
		SET name = $2, description = $3, aliases = $4, unsupported_feature_policy = $5, enabled = $6, updated_at = now()
		WHERE id = $1
	`, vm.ID, vm.Name, vm.Description, vm.Aliases, vm.UnsupportedFeaturePolicy, vm.Enabled)
	if err != nil {
		return vm, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return vm, domain.ErrNotFound
	}
	if err := replaceVirtualModelTargets(ctx, tx, vm.ID, vm.Targets); err != nil {
		return vm, err
	}
	if err := tx.Commit(ctx); err != nil {
		return vm, err
	}
	return r.GetVirtualModel(ctx, vm.ID)
}

func (r *ProviderRepo) DeleteVirtualModel(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM virtual_models WHERE id = $1", id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func replaceVirtualModelTargets(ctx context.Context, tx DBTX, vmID uuid.UUID, targets []domain.VirtualModelTarget) error {
	if _, err := tx.Exec(ctx, "DELETE FROM virtual_model_targets WHERE virtual_model_id = $1", vmID); err != nil {
		return err
	}
	for i, t := range targets {
		tid := t.ID
		if tid == uuid.Nil {
			tid = uuid.New()
		}
		prio := t.Priority
		if prio == 0 {
			prio = (i + 1) * 100
		}
		weight := t.Weight
		if weight <= 0 {
			weight = 100
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO virtual_model_targets (id, virtual_model_id, upstream_model_id, priority, weight, enabled)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, tid, vmID, t.UpstreamModelID, prio, weight, t.Enabled); err != nil {
			return fmt.Errorf("insert virtual model target: %w", mapPGError(err))
		}
	}
	return nil
}
