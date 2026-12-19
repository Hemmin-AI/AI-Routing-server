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

type LegalRepo struct {
	pool *pgxpool.Pool
}

func NewLegalRepo(pool *pgxpool.Pool) *LegalRepo {
	return &LegalRepo{pool: pool}
}

func (r *LegalRepo) SeedIfMissing(ctx context.Context, docs []domain.LegalDocument) error {
	for _, d := range docs {
		if d.ID == uuid.Nil {
			d.ID = uuid.New()
		}
		if d.Translations == nil {
			d.Translations = map[string]domain.LegalTranslation{}
		}
		raw, err := json.Marshal(d.Translations)
		if err != nil {
			return err
		}
		_, err = r.pool.Exec(ctx, `
			INSERT INTO legal_documents (id, slug, doc_type, version, is_required, enabled, display_order, translations)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (slug) DO NOTHING
		`, d.ID, d.Slug, d.DocType, max(1, d.Version), d.IsRequired, d.Enabled, d.DisplayOrder, raw)
		if err != nil {
			return mapPGError(err)
		}
	}
	return nil
}

func (r *LegalRepo) ListAll(ctx context.Context) ([]domain.LegalDocument, error) {
	return r.listWhere(ctx, "")
}

func (r *LegalRepo) ListActive(ctx context.Context) ([]domain.LegalDocument, error) {
	return r.listWhere(ctx, "WHERE enabled = true")
}

func (r *LegalRepo) listWhere(ctx context.Context, where string) ([]domain.LegalDocument, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, slug, doc_type, version, is_required, enabled, display_order, translations, published_at, created_at, updated_at
		FROM legal_documents
		`+where+`
		ORDER BY display_order ASC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	docs := []domain.LegalDocument{}
	for rows.Next() {
		var d domain.LegalDocument
		var raw []byte
		if err := rows.Scan(
			&d.ID, &d.Slug, &d.DocType, &d.Version, &d.IsRequired, &d.Enabled,
			&d.DisplayOrder, &raw, &d.PublishedAt, &d.CreatedAt, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}
		d.Translations = map[string]domain.LegalTranslation{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &d.Translations)
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

func (r *LegalRepo) GetByID(ctx context.Context, id uuid.UUID) (domain.LegalDocument, error) {
	var d domain.LegalDocument
	var raw []byte
	err := r.pool.QueryRow(ctx, `
		SELECT id, slug, doc_type, version, is_required, enabled, display_order, translations, published_at, created_at, updated_at
		FROM legal_documents
		WHERE id = $1
	`, id).Scan(
		&d.ID, &d.Slug, &d.DocType, &d.Version, &d.IsRequired, &d.Enabled,
		&d.DisplayOrder, &raw, &d.PublishedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return d, mapPGError(err)
	}
	d.Translations = map[string]domain.LegalTranslation{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &d.Translations)
	}
	return d, nil
}

func (r *LegalRepo) Create(ctx context.Context, d domain.LegalDocument) (domain.LegalDocument, error) {
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	d.Slug = strings.TrimSpace(strings.ToLower(d.Slug))
	if d.Slug == "" {
		return d, fmt.Errorf("%w: slug is required", domain.ErrValidation)
	}
	if d.DocType == "" {
		d.DocType = "custom"
	}
	if d.Version < 1 {
		d.Version = 1
	}
	if d.Translations == nil {
		d.Translations = map[string]domain.LegalTranslation{}
	}
	raw, err := json.Marshal(d.Translations)
	if err != nil {
		return d, err
	}
	err = r.pool.QueryRow(ctx, `
		INSERT INTO legal_documents (id, slug, doc_type, version, is_required, enabled, display_order, translations)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING published_at, created_at, updated_at
	`, d.ID, d.Slug, d.DocType, d.Version, d.IsRequired, d.Enabled, d.DisplayOrder, raw).Scan(
		&d.PublishedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	return d, mapPGError(err)
}

func (r *LegalRepo) Update(ctx context.Context, d domain.LegalDocument, bumpVersion bool) (domain.LegalDocument, error) {
	if d.Translations == nil {
		d.Translations = map[string]domain.LegalTranslation{}
	}
	raw, err := json.Marshal(d.Translations)
	if err != nil {
		return d, err
	}
	query := `
		UPDATE legal_documents
		SET doc_type = $2,
		    is_required = $3,
		    enabled = $4,
		    display_order = $5,
		    translations = $6,
		    updated_at = now()
		WHERE id = $1
		RETURNING slug, version, published_at, created_at, updated_at
	`
	if bumpVersion {
		query = `
			UPDATE legal_documents
			SET doc_type = $2,
			    is_required = $3,
			    enabled = $4,
			    display_order = $5,
			    translations = $6,
			    version = version + 1,
			    published_at = now(),
			    updated_at = now()
			WHERE id = $1
			RETURNING slug, version, published_at, created_at, updated_at
		`
	}
	err = r.pool.QueryRow(ctx, query, d.ID, d.DocType, d.IsRequired, d.Enabled, d.DisplayOrder, raw).Scan(
		&d.Slug, &d.Version, &d.PublishedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	return d, mapPGError(err)
}

func (r *LegalRepo) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM legal_documents WHERE id = $1`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *LegalRepo) RecordConsents(ctx context.Context, userID uuid.UUID, docs []domain.LegalDocument, locale, loggingSig string) error {
	if locale == "" {
		locale = "ko"
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, d := range docs {
		_, err := tx.Exec(ctx, `
			INSERT INTO user_legal_consents (id, user_id, document_id, document_slug, document_version, locale, logging_policy_snapshot)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, uuid.New(), userID, d.ID, d.Slug, d.Version, locale, loggingSig)
		if err != nil {
			return mapPGError(err)
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE users
		SET consented_logging_signature = $2, updated_at = now()
		WHERE id = $1
	`, userID, loggingSig)
	if err != nil {
		return mapPGError(err)
	}
	return tx.Commit(ctx)
}

// GetUserConsentedVersions returns the highest document_version consented by userID per document_id.
func (r *LegalRepo) GetUserConsentedVersions(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT document_id, MAX(document_version)
		FROM user_legal_consents
		WHERE user_id = $1
		GROUP BY document_id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := map[uuid.UUID]int{}
	for rows.Next() {
		var docID uuid.UUID
		var ver int
		if err := rows.Scan(&docID, &ver); err != nil {
			return nil, err
		}
		res[docID] = ver
	}
	return res, rows.Err()
}
