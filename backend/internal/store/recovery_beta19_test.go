package store

import (
	"context"
	"sync"
	"testing"
	"time"
)

// TestConcurrentCheckinWritesAreSerialisedIntoOneRow documents today's behaviour for two check-in writes racing on the
// same wake day (beta 19 proof, docs/work/2026-12-25-beta19-proof/numbers.md §2, RC1): PutCheckin takes the
// check-in lock and upserts, so both calls succeed, exactly one row remains, and it holds one of the two reports
// whole, with that report's own score: the writes are serialised and the later one wins. There is no precondition
// (no If-Match or base revision); this test does not say there should not be one.
func TestConcurrentCheckinWritesAreSerialisedIntoOneRow(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	now := utc("2026-11-26T10:00:00Z")
	// Five rounds, each on its own account so no earlier check-in enters the score (fakeScorer's prior qualities).
	for _, day := range []string{"2026-11-20", "2026-11-21", "2026-11-22", "2026-11-23", "2026-11-24"} {
		u := recoveryUserUTC(t, st, pool)
		a, b := report(day, 3), report(day, 5)
		b.Bedtime, b.Freshness, b.Soreness = b.Bedtime.Add(45*time.Minute), 2, true

		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for k, rep := range []CheckinReport{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[k] = st.PutCheckin(ctx, u, nil, day, rep, now, fakeScorer)
			}()
		}
		close(start)
		wg.Wait()
		for k, err := range errs {
			if err != nil {
				t.Fatalf("%s: write %d failed: %v", day, k, err)
			}
		}

		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM recovery_checkins WHERE user_id=$1 AND wake_date=$2::date`, u, day).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("%s: %d rows, want exactly one", day, n)
		}
		got, err := st.Checkin(ctx, u, time.UTC, day)
		if err != nil {
			t.Fatal(err)
		}
		matches := func(r CheckinReport) bool {
			return got.Bedtime.Equal(r.Bedtime) && got.WakeTime.Equal(r.WakeTime) && got.PerceivedSleepQuality == r.Quality &&
				got.PerceivedFreshness == r.Freshness && got.Soreness == r.Soreness && got.TZOffsetSec == r.TZOffsetSec
		}
		var won CheckinReport
		switch {
		case matches(a):
			won = a
		case matches(b):
			won = b
		default:
			t.Fatalf("%s: the stored check-in %+v is neither report whole: %+v or %+v", day, got, a, b)
		}
		// The day's score is the winning report's (fakeScorer: ten times the quality, no earlier check-ins here), not
		// a mix of the two writes.
		want := fakeScorer(CheckinFacts{Date: day, Report: won})
		if got.RecoveryScore != want.RecoveryScore || got.SleepDurationMin != want.SleepDurationMin {
			t.Errorf("%s: score %d, duration %d; the stored report's are %d, %d", day, got.RecoveryScore, got.SleepDurationMin,
				want.RecoveryScore, want.SleepDurationMin)
		}
	}
}
