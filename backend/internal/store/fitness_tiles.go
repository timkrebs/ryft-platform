package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// DayRange is one local day of the caller's: start_at in [From, To).
type DayRange struct{ From, To time.Time }

func dayBounds(days []DayRange) (from, to []time.Time) {
	from, to = make([]time.Time, len(days)), make([]time.Time, len(days))
	for i, d := range days {
		from[i], to[i] = d.From, d.To
	}
	return from, to
}

// LatestSamplePerDay is, for each day, the newest sample of typ whose start falls in it and whose value lies in
// [lo, hi] (NaN is outside), ties on start to the higher value: at most one row per day, ordered by start. Only Type,
// Start, End and Value are set. No unit, source or other free text is read, so a dense history or an oversized stored
// field costs the caller one bounded row per day (the Fitness tiles' VO₂ max, Codex round 3 on #271).
func (s *Store) LatestSamplePerDay(ctx context.Context, userID uuid.UUID, typ string, days []DayRange, lo, hi float64) ([]model.Sample, error) {
	if len(days) == 0 {
		return nil, nil
	}
	from, to := dayBounds(days)
	rows, err := s.pool.Query(ctx, `SELECT x.start_at, x.end_at, x.value
		FROM unnest($3::timestamptz[], $4::timestamptz[]) AS d(lo, hi)
		CROSS JOIN LATERAL (
			SELECT start_at, end_at, value FROM samples
			WHERE user_id = $1 AND type = $2 AND start_at >= d.lo AND start_at < d.hi AND value >= $5 AND value <= $6
			ORDER BY start_at DESC, value DESC
			LIMIT 1) x
		ORDER BY x.start_at`, userID, typ, from, to, lo, hi)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Sample, error) {
		x := model.Sample{Type: typ}
		err := r.Scan(&x.Start, &x.End, &x.Value)
		return x, err
	})
}

// MeanSamplePerDay is, for each day with at least one sample of typ whose value lies in [lo, hi] (NaN is outside),
// the mean of those values rounded to one decimal, computed in PostgreSQL: one row per such day, ordered by day, as a Sample whose Start
// and End are the day's From and whose Value is the mean. No unit, source or other free text is read (the Fitness
// tiles' recovery, Codex round 3 on #271).
func (s *Store) MeanSamplePerDay(ctx context.Context, userID uuid.UUID, typ string, days []DayRange, lo, hi float64) ([]model.Sample, error) {
	if len(days) == 0 {
		return nil, nil
	}
	from, to := dayBounds(days)
	// The mean is taken and rounded to one decimal in numeric, half away from zero (D349, the architect's review of
	// #305, finding 3): avg(double precision) of 19.8, 18.0, 18.3 and 18.1 is 18.549999999999997 and rounds to 18.5.
	rows, err := s.pool.Query(ctx, `SELECT d.lo, round(avg(x.value::numeric), 1)::float8
		FROM unnest($3::timestamptz[], $4::timestamptz[]) AS d(lo, hi)
		JOIN samples x ON x.user_id = $1 AND x.type = $2 AND x.start_at >= d.lo AND x.start_at < d.hi
			AND x.value >= $5 AND x.value <= $6
		GROUP BY d.lo
		ORDER BY d.lo`, userID, typ, from, to, lo, hi)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Sample, error) {
		x := model.Sample{Type: typ}
		err := r.Scan(&x.Start, &x.Value)
		x.End = x.Start
		return x, err
	})
}
