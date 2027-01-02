package store

import (
	"context"
	"errors"
	"time"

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

// ErrPurposeOff says the purpose's flag was off for the account inside the write transaction (D478): nothing was
// stored. The api answers it as the route's flag gate does, 404.
var ErrPurposeOff = errors.New("purpose flag off for the account")

// requirePurposeFlags re-reads the purpose's flag rows in the write transaction (D478, review class 7), FOR SHARE in
// key order like checkRecognitionFlags: an admin change waits for this write, or this write sees it. Under Repeatable
// Read a row changed after the snapshot fails with 40001, which nutritionSnapshot retries. An absent row is off.
// Callers take it after the grant check, so a withdrawal still answers consent_required.
func requirePurposeFlags(ctx context.Context, tx pgx.Tx, user uuid.UUID, on func([]model.FeatureFlag, uuid.UUID) bool, keys ...string) error {
	rows, err := tx.Query(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key = ANY($1) ORDER BY key FOR SHARE`, keys)
	if err != nil {
		return err
	}
	active, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.FeatureFlag, error) { return scanFlag(r) })
	if err != nil {
		return err
	}
	if !on(active, user) {
		return ErrPurposeOff
	}
	return nil
}

// requireDiaryFlags is requirePurposeFlags for every diary write: meal create and patch, the meal-photo confirm,
// custom foods, food submissions, favourite puts and goals. Deletes never read it.
func requireDiaryFlags(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	return requirePurposeFlags(ctx, tx, user, flags.FoodDiaryOn, model.FlagNutrition, model.FlagNutritionDiary)
}

// requireHydrationFlag is requirePurposeFlags for the hydration tag and log writes.
func requireHydrationFlag(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	return requirePurposeFlags(ctx, tx, user, flags.HydrationOn, model.FlagHydration)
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

// FlagPrecondition is a flag write's If-Match or If-None-Match: * (D483). The zero value writes unconditionally.
type FlagPrecondition struct {
	// UpdatedAt, when set, is the row version the caller read: the write happens only while the row still has it.
	UpdatedAt *time.Time
	// CreateOnly writes only when there is no row (PUT only).
	CreateOnly bool
}

// ErrFlagChanged reports that the flag's row is not the one the precondition names (changed, missing, or present for a
// create-only PUT). Nothing was written.
var ErrFlagChanged = errors.New("flag changed since it was read")

// flagNextVersion moves updated_at strictly forward, even within one transaction or when the clock steps back,
// so a version read once never matches again after a write.
const flagNextVersion = `greatest(now(), feature_flags.updated_at + interval '1 microsecond')`

// PutFlag creates or replaces a flag unconditionally; created says whether it was new.
func (s *Store) PutFlag(ctx context.Context, f model.FeatureFlag) (model.FeatureFlag, bool, error) {
	return s.PutFlagIf(ctx, f, FlagPrecondition{})
}

// PutFlagIf is PutFlag under a precondition, checked in the writing statement; ErrFlagChanged when it fails. The
// consent.grants switch is written under the exclusive consent-grants lock, so a returned pause means every grant
// admitted before it has committed (D432).
func (s *Store) PutFlagIf(ctx context.Context, f model.FeatureFlag, pre FlagPrecondition) (model.FeatureFlag, bool, error) {
	if f.AllowUserIDs == nil {
		f.AllowUserIDs = []uuid.UUID{}
	}
	if f.Key != model.FlagConsentGrants {
		return putFlag(ctx, s.pool, f, pre)
	}
	var out model.FeatureFlag
	var created bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockConsentGrantsExclusive, model.FlagConsentGrants); err != nil {
			return err
		}
		var err error
		out, created, err = putFlag(ctx, tx, f, pre)
		return err
	})
	return out, created, err
}

func putFlag(ctx context.Context, q querier, f model.FeatureFlag, pre FlagPrecondition) (model.FeatureFlag, bool, error) {
	var row pgx.Row
	switch {
	case pre.UpdatedAt != nil:
		row = q.QueryRow(ctx, `UPDATE feature_flags SET enabled=$2, rollout_pct=$3, allow_user_ids=$4,
			  updated_at=`+flagNextVersion+`
			WHERE key=$1 AND updated_at=$5
			RETURNING `+flagColumns+`, false`, f.Key, f.Enabled, f.RolloutPct, f.AllowUserIDs, *pre.UpdatedAt)
	case pre.CreateOnly:
		row = q.QueryRow(ctx, `INSERT INTO feature_flags (key, enabled, rollout_pct, allow_user_ids, updated_at)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (key) DO NOTHING
			RETURNING `+flagColumns+`, true`, f.Key, f.Enabled, f.RolloutPct, f.AllowUserIDs)
	default:
		row = q.QueryRow(ctx, `INSERT INTO feature_flags (key, enabled, rollout_pct, allow_user_ids, updated_at)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (key) DO UPDATE SET enabled=EXCLUDED.enabled, rollout_pct=EXCLUDED.rollout_pct,
			  allow_user_ids=EXCLUDED.allow_user_ids, updated_at=`+flagNextVersion+`
			RETURNING `+flagColumns+`, (xmax = 0)`, f.Key, f.Enabled, f.RolloutPct, f.AllowUserIDs)
	}
	var out model.FeatureFlag
	var created bool
	err := row.Scan(&out.Key, &out.Enabled, &out.RolloutPct, &out.AllowUserIDs, &out.UpdatedAt, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.FeatureFlag{}, false, ErrFlagChanged
	}
	return out, created, err
}

// DeleteFlag removes a flag; ErrNotFound when there is none.
func (s *Store) DeleteFlag(ctx context.Context, key string) error {
	return s.DeleteFlagIf(ctx, key, FlagPrecondition{})
}

// DeleteFlagIf is DeleteFlag under a precondition (UpdatedAt only); ErrFlagChanged when the row is missing or has
// another version. Deleting consent.grants takes the same exclusive lock as PutFlag: it reopens grants, so it is
// ordered against the grants in flight too.
func (s *Store) DeleteFlagIf(ctx context.Context, key string, pre FlagPrecondition) error {
	if pre.CreateOnly {
		return errors.New("store: a delete takes no create-only precondition")
	}
	if key != model.FlagConsentGrants {
		return deleteFlag(ctx, s.pool, key, pre)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockConsentGrantsExclusive, key); err != nil {
			return err
		}
		return deleteFlag(ctx, tx, key, pre)
	})
}

func deleteFlag(ctx context.Context, q sqlExecutor, key string, pre FlagPrecondition) error {
	if pre.UpdatedAt != nil {
		tag, err := q.Exec(ctx, `DELETE FROM feature_flags WHERE key=$1 AND updated_at=$2`, key, *pre.UpdatedAt)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrFlagChanged
		}
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM feature_flags WHERE key=$1`, key)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// D459. Only static SQL expressions are passed to these helpers. Array equality
// rejects a second entry, even a duplicate. Missing and disabled flags are off.
func previewAccountSQL(user string) string {
	return `EXISTS (SELECT 1 FROM public.feature_flags WHERE key='` + model.FlagConnectGarmin + `'
		AND enabled AND rollout_pct=0 AND allow_user_ids=ARRAY[` + user + `::uuid])`
}

// ConnectPreviewAccount is a preflight check. Writes repeat it in their own transaction.
func (s *Store) ConnectPreviewAccount(ctx context.Context, user uuid.UUID) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, "SELECT "+previewAccountSQL("$1"), user).Scan(&ok)
	return err == nil && ok, err
}

// Check the flag in the same snapshot as the grant, including for mixed refresh batches.
func connectConsentSQL(version, provider, user, named, preview string) string {
	return `(` + version + ` = ANY(` + named + `::text[]) OR
		(` + provider + ` = 'garmin' AND ` + version + ` = ANY(` + preview + `::text[]) AND ` + previewAccountSQL(user) + `))`
}

// ConnectVersions resolves the preview only when needed. A failed preflight
// never authorizes a connection, even if a reader returned true with an error.
func ConnectVersions(ctx context.Context, gate model.ConnectGate, provider string, user uuid.UUID, lookup func(context.Context, uuid.UUID) (bool, error)) ([]string, error) {
	if !gate.PreviewOn(provider) {
		return gate.Versions(provider, false), nil
	}
	ok, err := lookup(ctx, user)
	if err != nil {
		return nil, err
	}
	return gate.Versions(provider, ok), nil
}
