package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DriverDay contains only the stored inputs for the day-detail driver ranges.
type DriverDay struct {
	Day              string
	HRV              *float64
	HRVMetric        string
	RHR              *float64
	RHRCarried       bool
	SleepPerformance *int
	SleepInBedOnly   bool
	Strain           *float64
	RespRate         *float64
}

// DriverDays returns at most 32 rows, including the requested day and the
// earliest day that could enter the previous day's strain window (D437).
func (s *Store) DriverDays(ctx context.Context, userID uuid.UUID, day string) ([]DriverDay, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), hrv_ms, COALESCE(hrv_metric,'sdnn'),
		rhr, `+rhrCarriedSQL+`, sleep_performance, `+sleepInBedOnlySQL+`, strain, resp_rate
		FROM daily_scores WHERE user_id=$1 AND day >= $2::date - 31 AND day <= $2::date ORDER BY day`, userID, day)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DriverDay, error) {
		var d DriverDay
		err := r.Scan(&d.Day, &d.HRV, &d.HRVMetric, &d.RHR, &d.RHRCarried,
			&d.SleepPerformance, &d.SleepInBedOnly, &d.Strain, &d.RespRate)
		return d, err
	})
}
