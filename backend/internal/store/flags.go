package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

const flagColumns = `key, enabled, rollout_pct, allow_user_ids, updated_at`

func scanFlag(r pgx.Row) (model.FeatureFlag, error) {
	var f model.FeatureFlag
	err := r.Scan(&f.Key, &f.Enabled, &f.RolloutPct, &f.AllowUserIDs, &f.UpdatedAt)
	if f.AllowUserIDs == nil {
		f.AllowUserIDs = []uuid.UUID{}
	}
	return f, err
}

// Flags returns every feature flag, by key.
func (s *Store) Flags(ctx context.Context) ([]model.FeatureFlag, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+flagColumns+` FROM feature_flags ORDER BY key`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.FeatureFlag, error) { return scanFlag(r) })
}

// lockNutritionRollout holds the row through the account write so an admin update serializes with it.
func lockNutritionRollout(ctx context.Context, tx pgx.Tx, user uuid.UUID) (bool, error) {
	flag, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1 FOR SHARE`, model.FlagNutrition))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && flags.On(flag, user), err
}

// EnabledFlags evaluates the requested keys for one account in a single read.
// A lookup of a missing key returns false.
func (s *Store) EnabledFlags(ctx context.Context, user uuid.UUID, keys ...string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	selected, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.FeatureFlag, error) { return scanFlag(r) })
	if err != nil {
		return nil, err
	}
	return flags.Evaluate(selected, user), nil
}

// StrainTargetEnabled reports whether the account can see DailyScore.strain_target.
func (s *Store) StrainTargetEnabled(ctx context.Context, user uuid.UUID) (bool, error) {
	on, err := s.EnabledFlags(ctx, user, model.FlagTodayStrainTarget)
	return on[model.FlagTodayStrainTarget], err
}

// DeletedUserIDs returns the input ids with tombstones, in input order.
func (s *Store) DeletedUserIDs(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM deleted_users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	deleted := make(map[uuid.UUID]struct{})
	var id uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		deleted[id] = struct{}{}
		return nil
	}); err != nil {
		return nil, err
	}
	var matches []uuid.UUID
	for _, id := range ids {
		if _, ok := deleted[id]; ok {
			matches = append(matches, id)
		}
	}
	return matches, nil
}

// PutFlag creates or replaces a flag; created says whether it was new.
func (s *Store) PutFlag(ctx context.Context, f model.FeatureFlag) (model.FeatureFlag, bool, error) {
	if f.AllowUserIDs == nil {
		f.AllowUserIDs = []uuid.UUID{}
	}
	var created bool
	row := s.pool.QueryRow(ctx, `INSERT INTO feature_flags (key, enabled, rollout_pct, allow_user_ids, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (key) DO UPDATE SET enabled=EXCLUDED.enabled, rollout_pct=EXCLUDED.rollout_pct,
		  allow_user_ids=EXCLUDED.allow_user_ids, updated_at=now()
		RETURNING `+flagColumns+`, (xmax = 0)`, f.Key, f.Enabled, f.RolloutPct, f.AllowUserIDs)
	var out model.FeatureFlag
	err := row.Scan(&out.Key, &out.Enabled, &out.RolloutPct, &out.AllowUserIDs, &out.UpdatedAt, &created)
	return out, created, err
}

// DeleteFlag removes a flag; ErrNotFound when there is none.
func (s *Store) DeleteFlag(ctx context.Context, key string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM feature_flags WHERE key=$1`, key)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
