package repository

import (
	"context"
	"errors"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DBTX abstracts *pgxpool.Pool and pgx.Tx.
type DBTX interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func mapPGError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return domain.ErrConflict
		case "23503", "23514":
			return domain.ErrValidation
		}
	}
	return err
}

// getPolicyGroupLogging returns only the logging override fields needed to
// compute a consent policy signature for a policy group.
func getPolicyGroupLogging(ctx context.Context, q DBTX, where string, args ...any) (domain.PolicyGroup, error) {
	var g domain.PolicyGroup
	var forceSet, forceVal, choiceSet, choiceVal bool
	err := q.QueryRow(ctx, `
		SELECT log_force_override IS NOT NULL, COALESCE(log_force_override, false),
		       log_user_choice_override IS NOT NULL, COALESCE(log_user_choice_override, false)
		FROM policy_groups
		`+where+`
		LIMIT 1
	`, args...).Scan(&forceSet, &forceVal, &choiceSet, &choiceVal)
	if err != nil {
		return g, mapPGError(err)
	}
	if forceSet {
		v := forceVal
		g.LogForceOverride = &v
	}
	if choiceSet {
		v := choiceVal
		g.LogUserChoiceOverride = &v
	}
	return g, nil
}
