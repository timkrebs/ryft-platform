package store

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
)

// MuscleSet is a working set with the muscles its exercise loads (D309).
type MuscleSet struct {
	CompletedAt        time.Time
	Kind               string // the exercise's kind: a cardio set weighs less (scoring.MuscleFreshnessAt)
	Primary, Secondary []string
}

// MuscleHistory is what DayDetail.muscles is computed from (D309).
type MuscleHistory struct {
	HasCompletedSession bool                 // any completed session, at any time
	Sets                []MuscleSet          // working sets completed in (since, until), oldest first (by completion time)
	Last                map[string]time.Time // per muscle, the latest working set in (lookback, until)
}

// muscleHistorySQL reads the account's working sets of (lookback, until) once: a working set is completed,
// not a warm-up, in a completed session, on an exercise the user can see. The sets of the range are their own
// MATERIALIZED CTE, so Postgres reads session_sets by that predicate alone (session_sets_user_completed, 0078)
// and never drives the read from the account's session_exercises, whatever it estimates for the joins (the
// lookup per entry it chose without statistics on exercises touches the whole history). work is referenced
// twice, so it is materialized too. The rows are the recent sets (kind 's'), the latest time per muscle (kind
// 'm', the muscle in primary_muscles[1]) and one row 'c' when the account has completed a session, at any time.
const muscleHistorySQL = `WITH ranged AS MATERIALIZED (
		SELECT session_exercise_id, completed_at
		FROM session_sets
		WHERE user_id = $1 AND NOT is_warmup AND completed_at IS NOT NULL AND completed_at > $4 AND completed_at < $2),
	work AS (
		SELECT st.completed_at, x.kind, x.primary_muscles, x.secondary_muscles
		FROM ranged st
		JOIN session_exercises e ON e.user_id = $1 AND e.id = st.session_exercise_id
		JOIN sessions s ON s.user_id = e.user_id AND s.id = e.session_id
		JOIN exercises x ON x.id = e.exercise_id AND (x.user_id IS NULL OR x.user_id = $1)
		WHERE s.status = 'completed')
	SELECT 's', w.completed_at, w.kind, w.primary_muscles, w.secondary_muscles
		FROM work w WHERE w.completed_at > $3
	UNION ALL
	SELECT 'm', max(w.completed_at), '', ARRAY[m.muscle], '{}'::text[]
		FROM work w CROSS JOIN LATERAL unnest(w.primary_muscles || w.secondary_muscles) AS m(muscle)
		GROUP BY m.muscle
	UNION ALL
	SELECT 'c', NULL, '', '{}'::text[], '{}'::text[]
		WHERE EXISTS (SELECT 1 FROM sessions WHERE user_id = $1 AND status = 'completed')`

// muscleHistoryUntil rounds an exclusive upper bound up to Postgres's microsecond precision, so a set stored
// at the microsecond before a request clock's fractional time still counts; the scoring filters exactly.
func muscleHistoryUntil(until time.Time) time.Time {
	return until.Add(time.Microsecond - time.Nanosecond).Truncate(time.Microsecond)
}

// MuscleHistory reads the working sets of (since, until), the latest working set per muscle in
// (lookback, until) and whether the account ever completed a session, in one round trip. lookback is at or
// before since; scoring.FreshnessLookback sets it.
func (s *Store) MuscleHistory(ctx context.Context, userID uuid.UUID, lookback, since, until time.Time) (MuscleHistory, error) {
	out := MuscleHistory{Last: map[string]time.Time{}}
	rows, err := s.pool.Query(ctx, muscleHistorySQL, userID, muscleHistoryUntil(until), since.Truncate(time.Microsecond),
		lookback.Truncate(time.Microsecond))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			row string
			at  *time.Time
			set MuscleSet
		)
		if err := rows.Scan(&row, &at, &set.Kind, &set.Primary, &set.Secondary); err != nil {
			return out, err
		}
		switch row {
		case "s":
			set.CompletedAt = *at
			out.Sets = append(out.Sets, set)
		case "m":
			if at != nil && len(set.Primary) == 1 {
				out.Last[set.Primary[0]] = *at
			}
		case "c":
			out.HasCompletedSession = true
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// UNION ALL keeps no order: oldest first here, so the scoring sums in a fixed order.
	slices.SortStableFunc(out.Sets, func(a, b MuscleSet) int { return a.CompletedAt.Compare(b.CompletedAt) })
	return out, nil
}
