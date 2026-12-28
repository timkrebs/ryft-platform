package scoring

// Throwaway proof for PR #497 (model 2026.12.5), run on main at 2026.12.4 only: what a revert to 2026.12.4 does
// with the rows 2026.12.5 wrote. Not for merge.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestRollbackFrom1205Proof(t *testing.T) {
	if ModelVersion != "2026.12.4" {
		t.Skip("proof for the 2026.12.4 image only")
	}
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("needs RYFT_TEST_POSTGRES_URL")
	}
	st, pool, e := engineDB(t, admin)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, id, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "test", nil); err != nil {
		t.Fatal(err)
	}
	seedSignals(t, st, id, false, true)
	day := func(k int) string { return time.Date(2026, 9, k, 0, 0, 0, 0, time.UTC).Format(time.DateOnly) }
	var samples []model.Sample
	for k := 1; k <= 10; k++ {
		at := time.Date(2026, 9, k, 3, 0, 0, 0, time.UTC)
		samples = append(samples, model.Sample{Type: model.SampleHRVSDNN, Value: 45 + float64(k%3), Start: at, End: at, Source: "watch", Unit: "ms"})
	}
	for _, k := range []int{1, 11, 12} {
		start := time.Date(2026, 9, k, 0, 0, 0, 0, time.UTC).Add(-30 * time.Minute)
		samples = append(samples, model.Sample{Type: model.SampleHRVRMSSD, Value: 90, Start: start, End: start.Add(7 * time.Hour), Source: "ryft-direct-garmin", Unit: "ms"})
	}
	if _, err := st.UpsertSamples(ctx, id, samples); err != nil {
		t.Fatal(err)
	}
	// The truth: 2026.12.4 from scratch on these samples (RMSSD stored, never read).
	if err := e.ComputeRange(ctx, id, day(1), day(14)); err != nil {
		t.Fatal(err)
	}
	truth := scoresByDay(t, st, id, day(1), day(14))
	// What 2026.12.5 left behind: RMSSD won day 1 (both methods, no history: the tie) and days 11 and 12 (RMSSD alone).
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET hrv_ms=90, hrv_metric='rmssd', hrv_baseline_ms=NULL, model_version='2026.12.5'
		WHERE user_id=$1 AND day = ANY($2::date[])`, id, []string{day(1), day(11), day(12)}); err != nil {
		t.Fatal(err)
	}
	// 1. Reads: the stored RMSSD value reads back as stored; the metric-aware readers (drivers, N2R) see the label.
	got := scoresByDay(t, st, id, day(11), day(11))[day(11)]
	if got.HRVms == nil || *got.HRVms != 90 {
		t.Fatalf("read: %v", got.HRVms)
	}
	t.Logf("read 2026.12.4: day 11 hrv_ms %v; model.DailyScore has no coverage here, so the app reads it as SDNN", *got.HRVms)
	drivers := func(at int) map[string]store.DriverDay {
		ds, err := st.DriverDays(ctx, id, day(at))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]store.DriverDay{}
		for _, d := range ds {
			out[d.Day] = d
		}
		return out
	}
	if d := drivers(12); d[day(11)].HRVMetric != "rmssd" || d[day(5)].HRVMetric != "sdnn" {
		t.Fatalf("drivers before any rescore: %+v / %+v", d[day(11)], d[day(5)])
	}
	// 2. Before a rescore, 2026.12.4 counts the RMSSD days in its SDNN baseline.
	if err := e.ComputeDay(ctx, id, day(13)); err != nil {
		t.Fatal(err)
	}
	mixed := scoresByDay(t, st, id, day(13), day(13))[day(13)]
	t.Logf("day 13 hrv_baseline_ms: truth %v, against the 2026.12.5 rows %v", proofF(truth[day(13)].HRVBaselineMS), proofF(mixed.HRVBaselineMS))
	if proofF(mixed.HRVBaselineMS) == proofF(truth[day(13)].HRVBaselineMS) {
		t.Fatal("expected the mixed baseline before the rescore")
	}
	// 3. 2026.12.4 rescoring day 1 writes the SDNN value and leaves the RMSSD label (its upsert has no hrv_metric).
	if err := e.ComputeDay(ctx, id, day(1)); err != nil {
		t.Fatal(err)
	}
	d1 := drivers(1)[day(1)]
	t.Logf("day 1 after a 2026.12.4 rescore without the clear: hrv %v labelled %s", proofF(d1.HRV), d1.HRVMetric)
	if d1.HRV == nil || *d1.HRV != *truth[day(1)].HRVms || d1.HRVMetric != "rmssd" {
		t.Fatalf("expected the stale label: %+v", d1)
	}
	// 4. The rollback procedure: clear the labels, then the rescore. Every row is 2026.12.4's own again.
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET hrv_metric=NULL WHERE user_id=$1 AND hrv_metric='rmssd'`, id); err != nil {
		t.Fatal(err)
	}
	if err := e.ComputeRange(ctx, id, day(1), day(14)); err != nil {
		t.Fatal(err)
	}
	after := scoresByDay(t, st, id, day(1), day(14))
	for k := 1; k <= 14; k++ {
		a, w := after[day(k)], truth[day(k)]
		if proofF(a.HRVms) != proofF(w.HRVms) || proofF(a.HRVBaselineMS) != proofF(w.HRVBaselineMS) || proofI(a.Recovery) != proofI(w.Recovery) ||
			proofI(a.Readiness) != proofI(w.Readiness) || proofI(a.BaselineHRVDays) != proofI(w.BaselineHRVDays) || a.Calibrating != w.Calibrating {
			t.Fatalf("%s after clear and rescore differs from 2026.12.4's own", day(k))
		}
		if dd := drivers(14)[day(k)]; dd.HRVMetric != "sdnn" {
			t.Fatalf("%s still labelled %s", day(k), dd.HRVMetric)
		}
	}
	t.Log("clear + rescore at 2026.12.4: every row equals a 2026.12.4 run from scratch")
}

func proofF(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}

func proofI(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
