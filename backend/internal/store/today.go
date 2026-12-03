package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// StoredNight is the pair of local RFC 3339 values written by scoring.
type StoredNight struct {
	Day, Start, End string
}

// StoredNights reads the main night windows in [from, to] for the day endpoints.
func (s *Store) StoredNights(ctx context.Context, user uuid.UUID, from, to string) ([]StoredNight, error) {
	rows, err := s.pool.Query(ctx, `SELECT day::text, details->>'sleep_start', details->>'sleep_end'
		FROM daily_scores WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date
		AND details->>'sleep_start' IS NOT NULL AND details->>'sleep_end' IS NOT NULL`, user, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (StoredNight, error) {
		var n StoredNight
		err := r.Scan(&n.Day, &n.Start, &n.End)
		return n, err
	})
}

// CurrentCheckinRecoveries reads the unsuperseded check-in scores in [from, to].
// The caller checks recovery.checkin before using these values.
func (s *Store) CurrentCheckinRecoveries(ctx context.Context, user uuid.UUID, from, to string) (map[string]int, error) {
	return currentCheckinRecoveries(ctx, s.pool, user, from, to)
}

// currentCheckinRecoveries is CurrentCheckinRecoveries in the caller's snapshot (CoachBriefMorning).
func currentCheckinRecoveries(ctx context.Context, q querier, user uuid.UUID, from, to string) (map[string]int, error) {
	rows, err := q.Query(ctx, `SELECT c.wake_date::text, c.recovery_score
		FROM recovery_checkins c WHERE c.user_id=$1 AND c.wake_date BETWEEN $2::date AND $3::date
		AND NOT EXISTS (SELECT 1 FROM daily_scores d
			WHERE d.user_id=c.user_id AND d.day=c.wake_date AND `+wearableNightSQL+`)`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var day string
		var recovery int
		if err := rows.Scan(&day, &recovery); err != nil {
			return nil, err
		}
		out[day] = recovery
	}
	return out, rows.Err()
}
