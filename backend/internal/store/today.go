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

// CurrentCheckinRecoveries reads the unsuperseded check-ins used by recommendations.
func (s *Store) CurrentCheckinRecoveries(ctx context.Context, user uuid.UUID, from, to string,
	withoutN2R func(CheckinFacts) int) (map[string]int, error) {
	var out map[string]int
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = s.currentCheckinRecoveries(ctx, tx, user, from, to, withoutN2R)
		return err
	})
	return out, err
}

// currentCheckinRecoveries also runs in the brief's score and check-in snapshot.
// Retained check-ins that used N2R are scored from their report and non-pilot history
// when the pilot is closed. Their stored scores remain available to owner reads.
func (s *Store) currentCheckinRecoveries(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string,
	withoutN2R func(CheckinFacts) int) (map[string]int, error) {
	pilot, err := s.recoveryNutritionAllowed(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	const firstCivilDay = "0001-01-01"
	historyFrom := from
	if !pilot {
		historyFrom = max(firstCivilDay, addDays(from, -checkinHistoryDays))
	}
	rows, err := tx.Query(ctx, `SELECT c.wake_date::text, c.recovery_score,
		c.bedtime,c.wake_time,c.tz_offset_sec,c.perceived_sleep_quality,c.perceived_freshness,
		c.components->>'n2r' IS NOT NULL,
		c.wake_date >= $3::date AND NOT EXISTS (SELECT 1 FROM daily_scores d
			WHERE d.user_id=c.user_id AND d.day=c.wake_date AND `+wearableNightSQL+`)
		FROM recovery_checkins c WHERE c.user_id=$1 AND c.wake_date BETWEEN $2::date AND $4::date
		ORDER BY c.wake_date`, user, historyFrom, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	history := map[string]storedCheckin{}
	var recalculate []storedCheckin
	for rows.Next() {
		var c storedCheckin
		var usedN2R, active bool
		if err := rows.Scan(&c.date, &c.score, &c.rep.Bedtime, &c.rep.WakeTime, &c.rep.TZOffsetSec,
			&c.rep.Quality, &c.rep.Freshness, &usedN2R, &active); err != nil {
			return nil, err
		}
		history[c.date] = c
		if active {
			if usedN2R && !pilot {
				recalculate = append(recalculate, c)
			} else {
				out[c.date] = c.score
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(recalculate) == 0 {
		return out, nil
	}
	ru, err := readRecoveryUser(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	var nights map[string]PriorNight
	nightsFrom := max(firstCivilDay, addDays(recalculate[0].date, -checkinPriorNights))
	nightsTo := addDays(recalculate[len(recalculate)-1].date, -1)
	if nightsFrom <= nightsTo {
		nights, err = readWearableNights(ctx, tx, user, ru.loc, nightsFrom, nightsTo)
		if err != nil {
			return nil, err
		}
	}
	for _, c := range recalculate {
		out[c.date] = withoutN2R(checkinFactsFor(c, ru, history, nights))
	}
	return out, nil
}
