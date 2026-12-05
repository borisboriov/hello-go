package pg

import (
	"context"
	"database/sql"
	"errors"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

func (s *Store) CacheVersions(ctx context.Context, userID int64) (domain.CacheVersions, error) {
	var versions domain.CacheVersions
	err := s.db.QueryRowContext(ctx, `
		SELECT report_version, budgets_version
		FROM ledger_cache_versions WHERE user_id = $1`, userID).
		Scan(&versions.Report, &versions.Budgets)
	if errors.Is(err, sql.ErrNoRows) {
		return versions, nil
	}
	return versions, err
}

func (s *Store) AdvanceCacheVersions(ctx context.Context, userID int64, budgetsChanged bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ledger_cache_versions (user_id, report_version, budgets_version)
		VALUES ($1, 1, $2::boolean::int)
		ON CONFLICT (user_id) DO UPDATE SET
			report_version = ledger_cache_versions.report_version + 1,
			budgets_version = ledger_cache_versions.budgets_version + EXCLUDED.budgets_version`,
		userID, budgetsChanged)
	return err
}
