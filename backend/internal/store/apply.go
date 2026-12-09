package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

// Apply is what one sync asks of the apply transaction.
type Apply struct {
	Workouts []model.Workout                // HealthKit workouts to write under the apply lock
	DaysOf   func([]model.Workout) []string // request days, using only eligible workouts
	Days     []string                       // local days the request's records touched
	Deleted  []model.DeletedRecord          // the request's deletions (any kind; unknown kinds are skipped)
	Loc      *time.Location                 // the user's tz, for the days of deleted rows
	Emit     func(pgx.Tx, []string) error   // runs in the transaction with the final days (the outbox insert)

	// Fold supplies a scope for a standalone apply. Sync derives its scope from
	// eligible workout uploads under the lock.
	Fold *FoldScope
}

// Applied is the outcome of Apply.
type Applied struct {
	Workouts           int
	WorkoutSourceError error // best-effort metadata; the workout write still committed
	FoldAmbiguous      int
	Deleted            model.SyncDeleted
	Unknown            model.SyncDeleted // distinct ids that named nothing deletable, per kind
	Days               []string          // request, moved, deleted and folded days, sorted and distinct
	Folded             int               // workouts the same-source fold removed; not part of Deleted
	FoldSkipped        bool              // the fold found more than FoldMaxRows rows in scope and did nothing
}

// ApplySync applies changes and queues scoring under the user's apply lock.
// The order is lock, skip removed ids, find moved days, upsert workouts,
// requested deletions, fold, queue and emit. A failure rolls back the apply.
func (s *Store) ApplySync(ctx context.Context, userID uuid.UUID, a Apply) (Applied, error) {
	del := dedupeDeletions(a.Deleted) // reads no row: outside the transaction, before the lock
	var out Applied
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		out, err = applyTx(ctx, tx, userID, a, del)
		return err
	})
	if err != nil {
		return Applied{}, err
	}
	countFold(out)
	return out, nil
}

// applyTx takes the same lock ApplyHealthKit uses before running applyLocked (D145).
func applyTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a Apply, del deletions) (Applied, error) {
	if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
		return Applied{}, err
	}
	return applyLocked(ctx, tx, userID, a, del)
}

// ErrHealthKitWorkoutUpsert preserves the sync handler's database error classification for upserts.
var ErrHealthKitWorkoutUpsert = errors.New("workouts")

func applyLocked(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a Apply, del deletions) (Applied, error) {
	var out Applied
	eligible, err := skipRemovedWorkouts(ctx, tx, userID, a.Workouts)
	if err != nil {
		return Applied{}, fmt.Errorf("read removed workouts: %w", err)
	}
	days := newDaySet(a.Loc, a.Days)
	if a.DaysOf != nil {
		for _, d := range a.DaysOf(eligible) {
			days.addDay(d)
		}
	}
	if len(eligible) > 0 {
		moved, err := movedWorkoutDays(ctx, tx, userID, eligible, a.Loc)
		if err != nil {
			return Applied{}, fmt.Errorf("moved workouts: %w", err)
		}
		for _, d := range moved {
			days.addDay(d)
		}
		run := func(ctx context.Context, batch *pgx.Batch) (int, error) { return runBatch(ctx, tx, batch) }
		if out.Workouts, err = upsertWorkouts(ctx, userID, eligible, run); err != nil {
			return Applied{}, fmt.Errorf("%w: %w", ErrHealthKitWorkoutUpsert, err)
		}
		a.Fold = foldRequest(eligible)
	}
	if out.Deleted, err = applyDeletions(ctx, tx, userID, del, days); err != nil {
		return Applied{}, err
	}
	if a.Fold != nil {
		if err := applyFold(ctx, tx, userID, a, days, &out); err != nil {
			return Applied{}, err
		}
	}
	out.Unknown = del.unknown(out.Deleted)
	out.Days = days.sorted()
	if err := queueAndEmit(ctx, tx, userID, out.Days, a.Emit); err != nil {
		return Applied{}, err
	}
	out.WorkoutSourceError = writeSyncSources(ctx, tx, userID, SourcesOf(nil, nil, eligible))
	return out, nil
}

// deletions is a request's deletions after dedupe.
type deletions struct {
	ids      map[string][]uuid.UUID // per kind, each id once; the nil id is not asked for
	distinct model.SyncDeleted      // per kind, the distinct ids named (the nil id counts)
}

// dedupeDeletions keeps the three kinds this server knows, each id once. A kind of a later
// app is skipped and not counted; the nil id is counted (it will be unknown) but not looked up.
func dedupeDeletions(deleted []model.DeletedRecord) deletions {
	d := deletions{ids: map[string][]uuid.UUID{}}
	seen := map[string]map[uuid.UUID]struct{}{}
	for _, r := range deleted {
		switch r.Kind {
		case model.DeletedSample, model.DeletedSleep, model.DeletedWorkout:
		default:
			continue
		}
		if seen[r.Kind] == nil {
			seen[r.Kind] = map[uuid.UUID]struct{}{}
		}
		if _, dup := seen[r.Kind][r.ID]; dup {
			continue
		}
		seen[r.Kind][r.ID] = struct{}{}
		if r.ID != uuid.Nil {
			d.ids[r.Kind] = append(d.ids[r.Kind], r.ID)
		}
	}
	d.distinct = model.SyncDeleted{
		Samples:  len(seen[model.DeletedSample]),
		Sleep:    len(seen[model.DeletedSleep]),
		Workouts: len(seen[model.DeletedWorkout]),
	}
	return d
}

// unknown is what named nothing deletable: the distinct ids less the rows removed.
func (d deletions) unknown(deleted model.SyncDeleted) model.SyncDeleted {
	return model.SyncDeleted{
		Samples:  d.distinct.Samples - deleted.Samples,
		Sleep:    d.distinct.Sleep - deleted.Sleep,
		Workouts: d.distinct.Workouts - deleted.Workouts,
	}
}

// daySet is the local days an apply touches, in the user's zone.
type daySet struct {
	loc  *time.Location
	days map[string]struct{}
}

func newDaySet(loc *time.Location, days []string) *daySet {
	s := &daySet{loc: loc, days: map[string]struct{}{}}
	for _, d := range days {
		s.days[d] = struct{}{}
	}
	return s
}

func (s *daySet) addDay(d string)     { s.days[d] = struct{}{} }
func (s *daySet) addTime(t time.Time) { s.days[t.In(s.loc).Format("2006-01-02")] = struct{}{} }

// addInterval adds every local date [start, end) overlaps (model.LocalDatesOverlapping).
func (s *daySet) addInterval(start, end time.Time) {
	for _, d := range model.LocalDatesOverlapping(start, end, s.loc) {
		s.days[d] = struct{}{}
	}
}

// sorted is the days in order; nil when there are none.
func (s *daySet) sorted() []string { return slices.Sorted(maps.Keys(s.days)) }

// applyDeletions deletes the named rows, samples then sleep then workouts, and adds the
// local days of every removed row to days. A statement runs only if its kind named an id.
func applyDeletions(ctx context.Context, tx pgx.Tx, userID uuid.UUID, d deletions, days *daySet) (model.SyncDeleted, error) {
	var out model.SyncDeleted
	var err error
	if ids := d.ids[model.DeletedSample]; len(ids) > 0 {
		if out.Samples, err = deleteSamples(ctx, tx, userID, ids, days); err != nil {
			return model.SyncDeleted{}, err
		}
	}
	if ids := d.ids[model.DeletedSleep]; len(ids) > 0 {
		if out.Sleep, err = deleteSleep(ctx, tx, userID, ids, days); err != nil {
			return model.SyncDeleted{}, err
		}
	}
	if ids := d.ids[model.DeletedWorkout]; len(ids) > 0 {
		if err := rememberWorkoutDeletions(ctx, tx, userID, ids); err != nil {
			return model.SyncDeleted{}, err
		}
		if out.Workouts, err = deleteWorkouts(ctx, tx, userID, ids, days); err != nil {
			return model.SyncDeleted{}, err
		}
	}
	return out, nil
}

// deleteRows runs a DELETE ... RETURNING, calls each per removed row (its columns are in
// dest) and returns how many rows went. what names the table in the error.
func deleteRows(ctx context.Context, tx pgx.Tx, what, sql string, args, dest []any, each func()) (int, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return 0, fmt.Errorf("delete %s: %w", what, err)
	}
	n := 0
	if _, err := pgx.ForEachRow(rows, dest, func() error {
		n++
		each()
		return nil
	}); err != nil {
		return 0, fmt.Errorf("delete %s: %w", what, err)
	}
	return n, nil
}

// deleteSamples: a night sample (hrv, respiration, SpO2) also belongs to the next
// morning's score, so its next day is touched too (model.SampleSpillsToNextDay).
// The next day is +24 absolute hours, not the next local date, so a clock-change
// day can miss it; pinned as it is, not fixed (D178), here and in deleteWorkouts.
func deleteSamples(ctx context.Context, tx pgx.Tx, userID uuid.UUID, ids []uuid.UUID, days *daySet) (int, error) {
	var typ string
	var at time.Time
	return deleteRows(ctx, tx, "samples", `DELETE FROM samples WHERE user_id=$1 AND hk_id = ANY($2) RETURNING type, start_at`,
		[]any{userID, ids}, []any{&typ, &at}, func() {
			days.addTime(at)
			if model.SampleSpillsToNextDay(typ) {
				days.addTime(at.Add(24 * time.Hour))
			}
		})
}

// deleteSleep: a segment belongs to the day it ends on.
func deleteSleep(ctx context.Context, tx pgx.Tx, userID uuid.UUID, ids []uuid.UUID, days *daySet) (int, error) {
	var at time.Time
	return deleteRows(ctx, tx, "sleep", `DELETE FROM sleep_segments WHERE user_id=$1 AND hk_id = ANY($2) RETURNING end_at`,
		[]any{userID, ids}, []any{&at}, func() { days.addTime(at) })
}

// Remember unknown ids too: their deletion can arrive before an older page that uploads them.
func rememberWorkoutDeletions(ctx context.Context, tx pgx.Tx, user uuid.UUID, ids []uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO workout_deletions (user_id, id)
		SELECT $1, d.id FROM unnest($2::uuid[]) AS d(id)
		WHERE NOT EXISTS (SELECT 1 FROM workouts w WHERE w.user_id=$1 AND w.id=d.id AND w.source=$3)
		ON CONFLICT (user_id, id) DO NOTHING`, user, ids, model.SessionSource)
	if err != nil {
		return fmt.Errorf("remember workout deletions: %w", err)
	}
	return nil
}

// deleteWorkouts never removes a ryft-session workout (the training log's own row; scoring
// re-creates it). The days follow the fold's rule (planFold): the day, the next (tomorrow's
// sleep need depends on today's strain) and, when a Train session sits on the row, the day
// before (MatchWorkout looks +-12 h); and every date it overlaps (model.LocalDatesOverlapping, by calendar date), since
// active time counts it on each of them (D311).
func deleteWorkouts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, ids []uuid.UUID, days *daySet) (int, error) {
	var at, end time.Time
	var hasSession bool
	return deleteRows(ctx, tx, "workouts", `DELETE FROM workouts WHERE user_id=$1 AND id = ANY($2) AND source <> $3
				RETURNING start_at, end_at, session_id IS NOT NULL`,
		[]any{userID, ids, model.SessionSource}, []any{&at, &end, &hasSession}, func() {
			days.addInterval(at, end)
			days.addTime(at.Add(24 * time.Hour))
			if hasSession {
				days.addTime(at.Add(-24 * time.Hour))
			}
		})
}

// applyFold adds the affected days and records the outcome of the locked fold.
func applyFold(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a Apply, days *daySet, out *Applied) error {
	plan, err := foldTx(ctx, tx, userID, *a.Fold, a.Loc, FoldMaxRows)
	if err != nil {
		return err
	}
	for _, d := range plan.days {
		days.addDay(d)
	}
	out.Folded, out.FoldSkipped, out.FoldAmbiguous = foldedCount(plan.Groups), plan.skipped, plan.Ambiguous
	return nil
}

// queueAndEmit stores score requests and their outbox event in the same transaction
// as the changes (D101, D145). If there are no affected days it writes neither.
func queueAndEmit(ctx context.Context, tx pgx.Tx, userID uuid.UUID, days []string, emit func(pgx.Tx, []string) error) error {
	if len(days) == 0 {
		return nil
	}
	if err := queueDays(ctx, tx, userID, days); err != nil {
		return fmt.Errorf("queue days: %w", err)
	}
	if emit != nil {
		return emit(tx, days)
	}
	return nil
}

// countFold counts a committed fold in the metrics; a rolled-back apply counts nothing.
func countFold(out Applied) {
	if out.FoldSkipped {
		metrics.WorkoutsFoldSkipped.WithLabelValues("too_many").Inc()
	}
	if out.FoldAmbiguous > 0 {
		metrics.WorkoutsFoldSkipped.WithLabelValues("ambiguous").Add(float64(out.FoldAmbiguous))
	}
	if out.Folded > 0 {
		metrics.WorkoutsFolded.WithLabelValues("same_source").Add(float64(out.Folded))
	}
}
