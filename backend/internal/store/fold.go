package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring/workoutdup"
)

// FoldScope is the part of a user's workouts a fold reads: Sources, and starts in
// [From, To]. The zero scope is the user's whole history, every source.
type FoldScope struct {
	Sources  []string
	From, To time.Time
}

// FoldGroup is one cluster the fold collapsed: the copy it keeps and the ones it removes.
type FoldGroup struct {
	Day    string      // local day of the kept workout's start
	Keep   uuid.UUID   // the most recently uploaded copy (created_at, then the higher id)
	Folded []uuid.UUID // the removed copies, by start then id
}

// FoldResult reports confirmed folds and candidate groups left intact.
type FoldResult struct {
	Groups    []FoldGroup
	Ambiguous int
}

type foldPlan struct {
	FoldResult
	days    []string
	drop    []uuid.UUID
	skipped bool
}

type foldRow struct {
	workoutdup.Copy
	hasSession bool
}

// foldRows reads workouts in scope. It excludes Train's own rows and ids an older
// image might have reinserted after an explicit deletion. lock takes rows FOR UPDATE.
//
// limit > 0 reads at most limit+1 rows, so the caller can tell "too many" without reading them all.
func foldRows(ctx context.Context, tx pgx.Tx, userID uuid.UUID, sc FoldScope, lock bool, limit int) ([]foldRow, error) {
	q := `SELECT id, activity, start_at, end_at, source, distance_m, created_at, session_id IS NOT NULL
		FROM workouts w WHERE user_id=$1 AND source <> $2
		AND NOT EXISTS (SELECT 1 FROM workout_deletions d WHERE d.user_id=w.user_id AND d.id=w.id)`
	args := []any{userID, model.SessionSource}
	if sc.Sources != nil {
		q += ` AND source = ANY($3) AND start_at >= $4 AND start_at <= $5`
		// Read a margin to detect ambiguous components connected to a row
		// just inside the scope. Only groups fully in scope can be folded.
		args = append(args, sc.Sources, sc.From.Add(-workoutdup.FoldTolerance), sc.To.Add(workoutdup.FoldTolerance))
	}
	q += ` ORDER BY start_at, id`
	if limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, limit+1)
	}
	if lock {
		q += ` FOR UPDATE`
	}
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (foldRow, error) {
		var x foldRow
		err := r.Scan(&x.ID, &x.Activity, &x.Start, &x.End, &x.Source, &x.DistanceM, &x.CreatedAt, &x.hasSession)
		return x, err
	})
}

// planFold folds rows by the same-source rule. days are the local days whose score can
// change, by the rules of a deletion (deleteWorkouts): every date a removed copy overlaps
// (model.LocalDatesOverlapping), the day after its start (tomorrow's sleep need uses today's
// strain) and, for a removed copy a session sits on, the day before.
func planFold(ctx context.Context, rows []foldRow, sc FoldScope, loc *time.Location) (foldPlan, error) {
	cs := make([]workoutdup.Copy, len(rows))
	session := map[uuid.UUID]bool{}
	for i, r := range rows {
		cs[i] = r.Copy
		session[r.ID] = r.hasSession
	}
	seen := map[string]struct{}{}
	add := func(t time.Time) { seen[t.In(loc).Format("2006-01-02")] = struct{}{} }
	candidates, err := workoutdup.PlanFolds(ctx, cs)
	if err != nil {
		return foldPlan{}, err
	}
	var plan foldPlan
	plan.Ambiguous = candidates.Ambiguous
	outside := func(c workoutdup.Copy) bool {
		return c.Start.Before(sc.From) || c.Start.After(sc.To)
	}
	for _, f := range candidates.Folds {
		if sc.Sources != nil && (outside(f.Keep) || slices.ContainsFunc(f.Drop, outside)) {
			continue
		}
		g := FoldGroup{Day: f.Keep.Start.In(loc).Format("2006-01-02"), Keep: f.Keep.ID}
		add(f.Keep.Start)
		for _, d := range f.Drop {
			g.Folded = append(g.Folded, d.ID)
			plan.drop = append(plan.drop, d.ID)
			// Active time counts the copy on every local date it overlaps (D311): its start, its end and the
			// dates between, by calendar date, so a clock-change day inside it is not skipped.
			for _, day := range model.LocalDatesOverlapping(d.Start, d.End, loc) {
				seen[day] = struct{}{}
			}
			// +-24 absolute hours, not the neighbouring local date: on a clock-change day the
			// neighbour can be missed, as in ApplySync and touchedDays (D178).
			add(d.Start.Add(24 * time.Hour))
			if session[d.ID] {
				add(d.Start.Add(-24 * time.Hour))
			}
		}
		plan.Groups = append(plan.Groups, g)
	}
	plan.days = slices.Sorted(func(yield func(string) bool) {
		for d := range seen {
			if !yield(d) {
				return
			}
		}
	})
	return plan, nil
}

// FoldMaxRows bounds the rows one sync's fold reads, locks and clusters. A scope with more
// is skipped (ryft_workouts_fold_skipped_total{reason="too_many"}); fold-workouts, a
// one-off per user, has no bound.
const FoldMaxRows = 5000

// The caller holds the account apply lock. A positive limit bounds the sync's read.
func foldTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, sc FoldScope, loc *time.Location, limit int) (foldPlan, error) {
	rows, err := foldRows(ctx, tx, userID, sc, true, limit)
	if err != nil {
		return foldPlan{}, fmt.Errorf("fold read: %w", err)
	}
	if limit > 0 && len(rows) > limit {
		return foldPlan{skipped: true}, nil
	}
	plan, err := planFold(ctx, rows, sc, loc)
	if err != nil {
		return foldPlan{}, fmt.Errorf("fold: %w", err)
	}
	if len(plan.drop) == 0 {
		return plan, nil
	}
	// A rating belongs to the workout the user sees: it moves to the copy that stays before the others go (the
	// delete cascades to a rating, D293).
	kept := make([]uuid.UUID, 0, len(plan.drop))
	for _, g := range plan.Groups {
		for range g.Folded {
			kept = append(kept, g.Keep)
		}
	}
	if _, err := tx.Exec(ctx, moveFoldedRatingsSQL, userID, plan.drop, kept); err != nil {
		return foldPlan{}, fmt.Errorf("fold ratings: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workout_folds (user_id, id, kept_id)
		SELECT $1, d, k FROM unnest($2::uuid[], $3::uuid[]) AS pairs(d, k)
		ON CONFLICT (user_id, id) DO NOTHING`, userID, plan.drop, kept); err != nil {
		return foldPlan{}, fmt.Errorf("remember folded workouts: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workouts WHERE user_id=$1 AND id = ANY($2) AND source <> $3`,
		userID, plan.drop, model.SessionSource); err != nil {
		return foldPlan{}, fmt.Errorf("fold delete: %w", err)
	}
	return plan, nil
}

func foldedCount(groups []FoldGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.Folded)
	}
	return n
}

// FoldAccounts lists live accounts and counts restored accounts awaiting erasure.
func (s *Store) FoldAccounts(ctx context.Context) ([]uuid.UUID, int, error) {
	var ids []uuid.UUID
	var deleted int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(u.id ORDER BY u.id) FILTER (WHERE d.id IS NULL), '{}'), count(d.id)
		FROM users u LEFT JOIN deleted_users d ON d.id=u.id`).Scan(&ids, &deleted)
	return ids, deleted, err
}

// FoldWorkouts plans or folds one account's history under the apply lock. The
// dry run takes the same lock in a read-only transaction. Both paths check the
// account tombstone and required consent before reading any workouts.
func (s *Store) FoldWorkouts(ctx context.Context, userID uuid.UUID, consentRequired, dryRun bool,
	emit func(pgx.Tx, []string) error) (FoldResult, error) {
	opts := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	if dryRun {
		opts.AccessMode = pgx.ReadOnly
	}
	var plan foldPlan
	err := pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
			return err
		}
		var deleted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_users WHERE id=$1)`, userID).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			return ErrDeleted
		}
		var tz string
		if err := tx.QueryRow(ctx, `SELECT tz FROM users WHERE id=$1`, userID).Scan(&tz); err != nil {
			return err
		}
		if consentRequired {
			grant, err := currentConsent(ctx, tx, userID)
			if err != nil {
				return err
			}
			if grant == nil {
				return ErrHealthKitConsentChanged
			}
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return err
		}
		if dryRun {
			rows, err := foldRows(ctx, tx, userID, FoldScope{}, false, 0)
			if err != nil {
				return err
			}
			plan, err = planFold(ctx, rows, FoldScope{}, loc)
			return err
		}
		plan, err = foldTx(ctx, tx, userID, FoldScope{}, loc, 0)
		if err != nil {
			return err
		}
		return queueAndEmit(ctx, tx, userID, plan.days, emit)
	})
	if err != nil {
		return FoldResult{}, err
	}
	if !dryRun {
		metrics.WorkoutsFolded.WithLabelValues("same_source").Add(float64(foldedCount(plan.Groups)))
	}
	return plan.FoldResult, nil
}

// foldRequest is the fold of one sync (D146): the request's workout sources, starts from
// one day before its first workout to one day after its last. nil without workouts.
func foldRequest(ws []model.Workout) *FoldScope {
	if len(ws) == 0 {
		return nil
	}
	seen := map[string]bool{}
	sc := FoldScope{Sources: []string{}, From: ws[0].Start, To: ws[0].Start}
	for _, w := range ws {
		if !seen[w.Source] {
			seen[w.Source] = true
			sc.Sources = append(sc.Sources, w.Source)
		}
		if w.Start.Before(sc.From) {
			sc.From = w.Start
		}
		if w.Start.After(sc.To) {
			sc.To = w.Start
		}
	}
	sc.From, sc.To = sc.From.Add(-24*time.Hour), sc.To.Add(24*time.Hour)
	return &sc
}
