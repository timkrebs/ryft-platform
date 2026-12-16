package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestDriverDaysWindowAndAccount(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{user, other} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day)
		SELECT $1::uuid, DATE '2026-12-31' + offset_days FROM generate_series(-32, 1) AS g(offset_days)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, hrv_ms) VALUES ($1, '2026-12-31', 99)`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET hrv_ms=62, hrv_metric='rmssd', rhr=53,
		sleep_performance=91, strain=13.4, resp_rate=14.2, details='{"rhr_carried":true,"sleep_in_bed_only":true}'
		WHERE user_id=$1 AND day='2026-12-31'`, user); err != nil {
		t.Fatal(err)
	}

	rows, err := st.DriverDays(ctx, user, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 32 || rows[0].Day != "2026-11-30" || rows[31].Day != "2026-12-31" {
		t.Fatalf("want 32 rows from day−31 through day, got %v", rows)
	}
	if want := (DriverDay{Day: "2026-11-30", HRVMetric: "sdnn"}); rows[0] != want {
		t.Errorf("oldest row = %+v, want %+v", rows[0], want)
	}
	last := rows[31]
	if last.HRVMetric != "rmssd" || !last.RHRCarried || !last.SleepInBedOnly ||
		last.HRV == nil || *last.HRV != 62 || last.RHR == nil || *last.RHR != 53 ||
		last.SleepPerformance == nil || *last.SleepPerformance != 91 ||
		last.Strain == nil || *last.Strain != 13.4 || last.RespRate == nil || *last.RespRate != 14.2 {
		t.Errorf("did not read the caller's stored values and flags: %+v", last)
	}
}
