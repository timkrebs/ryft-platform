package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

// ErrHealthKitConsentChanged means the grant that admitted an upload is no
// longer active. Regranting consent requires a new request.
var ErrHealthKitConsentChanged = errors.New("HealthKit consent changed")

// HealthKitBodyMassAllowed restricts optional weight collection to the
// protected Nutrition pilot. Ordinary HealthKit streams use the consent gate.
func (s *Store) HealthKitBodyMassAllowed(ctx context.Context, user uuid.UUID) (bool, error) {
	var allowlisted bool
	var percentage int
	err := s.pool.QueryRow(ctx, `SELECT allowlisted, rollout_pct FROM public.healthkit_body_mass_rollout($1)`, user).Scan(&allowlisted, &percentage)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && (allowlisted || flags.Bucket(user, model.FlagNutrition) < percentage), err
}

// SyncFitnessTypesAllowed evaluates the sync.fitness_types flag for ingest (D304, D307) through
// sync_fitness_types_rollout (0069), which shows ingest the calling account's membership only. A missing or
// disabled flag is off. The consent half of the gate is the caller's.
func (s *Store) SyncFitnessTypesAllowed(ctx context.Context, user uuid.UUID) (bool, error) {
	var allowlisted bool
	var percentage int
	err := s.pool.QueryRow(ctx, `SELECT allowlisted, rollout_pct FROM public.sync_fitness_types_rollout($1)`, user).Scan(&allowlisted, &percentage)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && (allowlisted || flags.Bucket(user, model.FlagSyncFitnessTypes) < percentage), err
}

func (s *Store) healthKitTx(ctx context.Context, user uuid.UUID, grant *model.Consent, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		if err := requireGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		return fn(tx)
	})
}

// lockGrant is what a write of health data outside healthKitTx does first: with a grant, take lockApply (the lock
// RevokeConsent takes) and check the grant under it. A nil grant takes no lock: consent is not enforced.
func lockGrant(ctx context.Context, tx pgx.Tx, user uuid.UUID, grant *model.Consent) error {
	if grant == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, lockApply, user); err != nil {
		return err
	}
	return requireGrant(ctx, tx, user, grant)
}

// requireGrant checks, inside tx, that grant is still the user's current health-processing consent, as
// ErrHealthKitConsentChanged when it was revoked or replaced. A nil grant is reserved for explicit unenforced modes.
// The caller holds lockApply, the lock RevokeConsent takes, so a withdrawal either committed before the check
// (the write is refused) or waits for the write's transaction. The recovery writes use it too (D300).
func requireGrant(ctx context.Context, tx pgx.Tx, user uuid.UUID, grant *model.Consent) error {
	if grant == nil {
		return nil
	}
	current, err := currentConsent(ctx, tx, user) // the one selection (currentConsentSQL, D319)
	if err != nil {
		return err
	}
	if !sameGrant(current, grant) { // by the grant's id: a regrant of the same version is another grant (D319)
		return ErrHealthKitConsentChanged
	}
	return nil
}

// WriteHealthKitRecords stores the device, samples and sleep under the consent lock.
// ApplyHealthKit writes workouts with the deletions and fold in a second transaction.
func (s *Store) WriteHealthKitRecords(ctx context.Context, user uuid.UUID, grant *model.Consent, req model.SyncRequest) (counts model.SyncCounts, sourceErr, err error) {
	err = s.healthKitTx(ctx, user, grant, func(tx pgx.Tx) error {
		if err := touchDevice(ctx, tx, user, req.DeviceID, req.DeviceName, req.AppVersion, req.OSVersion); err != nil {
			return fmt.Errorf("device: %w", err)
		}
		run := func(ctx context.Context, batch *pgx.Batch) (int, error) { return runBatch(ctx, tx, batch) }
		var err error
		if counts.Samples, err = upsertSamples(ctx, user, req.Samples, run); err != nil {
			return fmt.Errorf("samples: %w", err)
		}
		if counts.Sleep, err = upsertSleep(ctx, user, req.Sleep, run); err != nil {
			return fmt.Errorf("sleep: %w", err)
		}
		sourceErr = writeSyncSources(ctx, tx, user, SourcesOf(req.Samples, req.Sleep, nil))
		return nil
	})
	return
}

// Source metadata remains best effort. A savepoint keeps its failure from aborting the sync.
func writeSyncSources(ctx context.Context, tx pgx.Tx, user uuid.UUID, sources []SourceSeen) error {
	if len(sources) == 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, tx, func(savepoint pgx.Tx) error {
		return upsertSources(ctx, savepoint, user, sources)
	})
}

// skipRemovedWorkouts keeps folded or explicitly deleted ids out of the replay’s
// writes, touched days and fold scope. The input stays intact for response counts.
func skipRemovedWorkouts(ctx context.Context, tx pgx.Tx, user uuid.UUID, in []model.Workout) ([]model.Workout, error) {
	if len(in) == 0 {
		return in, nil
	}
	ids := make([]uuid.UUID, 0, len(in))
	for _, w := range in {
		ids = append(ids, w.ID)
	}
	// An older image running during rollback may have reinserted a live workout.
	rows, err := tx.Query(ctx, `SELECT id FROM workout_folds WHERE user_id=$1 AND id=ANY($2)
		AND NOT EXISTS (SELECT 1 FROM workouts w WHERE w.user_id=workout_folds.user_id AND w.id=workout_folds.id)
		UNION SELECT id FROM workout_deletions WHERE user_id=$1 AND id=ANY($2)`, user, ids)
	if err != nil {
		return nil, err
	}
	removed := make(map[uuid.UUID]bool)
	var id uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		removed[id] = true
		return nil
	}); err != nil {
		return nil, err
	}
	if len(removed) == 0 {
		return in, nil
	}
	eligible := make([]model.Workout, 0, len(in))
	for _, w := range in {
		if !removed[w.ID] {
			eligible = append(eligible, w)
		}
	}
	return eligible, nil
}

// movedWorkoutDays reads, in tx before the upsert, the stored times of the request's workouts and returns the
// local dates of those the upsert will move: the days deleteWorkouts queues for the old row. A ryft-session row is
// never moved by a sync (upsertWorkouts), so it is skipped.
func movedWorkoutDays(ctx context.Context, tx pgx.Tx, user uuid.UUID, in []model.Workout, loc *time.Location) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	next := map[uuid.UUID]model.Workout{}
	ids := make([]uuid.UUID, 0, len(in))
	for _, w := range in {
		if _, dup := next[w.ID]; !dup {
			ids = append(ids, w.ID)
		}
		// The request's last copy of an id is compared. upsertWorkouts sorts by (start, id) before the batch, so
		// the copy that stays is the one with the latest start, not necessarily this one. Harmless: a stored row
		// that equals one of the request's copies has that copy's dates queued by the request anyway (touchedDays);
		// only the day before, for a row with a session, is then not added.
		next[w.ID] = w
	}
	rows, err := tx.Query(ctx, `SELECT id, start_at, end_at, session_id IS NOT NULL FROM workouts
		WHERE user_id=$1 AND id = ANY($2) AND source <> $3`, user, ids, model.SessionSource)
	if err != nil {
		return nil, err
	}
	days := newDaySet(loc, nil)
	var id uuid.UUID
	var start, end time.Time
	var hasSession bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &start, &end, &hasSession}, func() error {
		if w := next[id]; !w.Start.Equal(start) || !w.End.Equal(end) {
			// The old interval's dates (model.LocalDatesOverlapping), as deleteWorkouts queues them.
			days.addInterval(start, end)
			days.addTime(start.Add(24 * time.Hour))
			if hasSession {
				days.addTime(start.Add(-24 * time.Hour))
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return days.sorted(), nil
}

// ApplyHealthKit commits workout upserts, explicit deletions, folding, queue and
// outbox writes, and the device cursor together under the same grant and apply lock.
func (s *Store) ApplyHealthKit(ctx context.Context, user uuid.UUID, grant *model.Consent, device uuid.UUID, cursor *model.HealthKitCursor, a Apply) (Applied, error) {
	var out Applied
	del := dedupeDeletions(a.Deleted)
	err := s.healthKitTx(ctx, user, grant, func(tx pgx.Tx) error {
		var err error
		if len(a.Workouts) > 0 || len(a.Days) > 0 || len(a.Deleted) > 0 || a.DaysOf != nil || a.Fold != nil {
			if out, err = applyLocked(ctx, tx, user, a, del); err != nil {
				return err
			}
		}
		if cursor != nil {
			if err := setNutritionScope(ctx, tx, user); err != nil {
				return err
			}
			return recordHealthKitCursor(ctx, tx, user, device, *cursor)
		}
		return nil
	})
	if err != nil {
		return Applied{}, err
	}
	countFold(out)
	return out, nil
}

// RecordHealthKitSync writes the admin sync summary under the current grant.
func (s *Store) RecordHealthKitSync(ctx context.Context, user uuid.UUID, grant *model.Consent, device uuid.UUID, summary map[string]any) error {
	return s.healthKitTx(ctx, user, grant, func(tx pgx.Tx) error {
		return recordSync(ctx, tx, user, device, summary)
	})
}
