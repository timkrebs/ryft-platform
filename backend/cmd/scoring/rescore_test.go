package main

import (
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// The rescore job covers RescoreDays dates in chunks the engine accepts (scoring.MaxRangeDays, D22): consecutive,
// oldest first, no gap and no overlap, exactly [today-days+1, today].
func TestRescoreChunksCoverTheRangeExactly(t *testing.T) {
	today := time.Date(2026, 12, 2, 13, 30, 0, 0, time.UTC)
	for _, days := range []int{1, 2, 7, scoring.MaxRangeDays - 1, scoring.MaxRangeDays, scoring.MaxRangeDays + 1, ryftage.RescoreDays} {
		chunks := rescoreChunks(today, days)
		next := today.AddDate(0, 0, -(days - 1))
		covered := 0
		for i, c := range chunks {
			from, err := time.Parse(time.DateOnly, c.from)
			if err != nil {
				t.Fatal(err)
			}
			to, err := time.Parse(time.DateOnly, c.to)
			if err != nil {
				t.Fatal(err)
			}
			n, err := scoring.RangeDays(c.from, c.to)
			if err != nil || n+1 > scoring.MaxRangeDays || n < 0 {
				t.Errorf("days=%d chunk %d %v holds %d dates (%v); the engine takes at most %d", days, i, c, n+1, err, scoring.MaxRangeDays)
			}
			if from.Format(time.DateOnly) != next.Format(time.DateOnly) {
				t.Errorf("days=%d chunk %d starts %s; want %s (a gap or an overlap)", days, i, c.from, next.Format(time.DateOnly))
			}
			covered += n + 1
			next = to.AddDate(0, 0, 1)
		}
		if want := today.AddDate(0, 0, 1).Format(time.DateOnly); next.Format(time.DateOnly) != want || covered != days {
			t.Errorf("days=%d: chunks end before %s with %d dates; want before %s with %d", days, next.Format(time.DateOnly), covered, want, days)
		}
	}
	chunks := rescoreChunks(today, ryftage.RescoreDays)
	if len(chunks) != 2 || chunks[0].from != "2025-09-04" || chunks[0].to != "2026-10-08" ||
		chunks[1].from != "2026-10-09" || chunks[1].to != "2026-12-02" {
		t.Errorf("455 days = %v; want 2025-09-04..2026-10-08 (400) and 2026-10-09..2026-12-02 (55)", chunks)
	}
}

func TestRescoreChunksScoreEachSantiagoDateOnce(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	skipped, _, err := scoring.DayBoundsIn("2026-09-06", loc)
	if err != nil || skipped.Hour() != 1 {
		t.Fatalf("expected a skipped midnight, got %v (%v)", skipped, err)
	}

	st, engine, user, pool := scoringStoreAndPool(t)
	ctx := t.Context()
	name := loc.String()
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: &name}, nil); err != nil {
		t.Fatal(err)
	}
	today := skipped.AddDate(0, 0, 1)
	chunks := rescoreChunks(today, scoring.MaxRangeDays+1)
	if chunks[0].to != "2026-09-06" || chunks[1].from != "2026-09-07" {
		t.Fatalf("expected a chunk boundary at the skipped midnight, got %v", chunks)
	}
	// One reading just before the transition and another in its last local hour
	// belong to different dates, even though neither day ends 24 hours after it began.
	for _, sample := range []struct {
		wall  string
		steps float64
	}{
		{"2026-09-05 23:30", 123},
		{"2026-09-06 23:30", 456},
	} {
		at, err := time.ParseInLocation("2006-01-02 15:04", sample.wall, loc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertSamples(ctx, user, []model.Sample{{
			Type: model.SampleSteps, Start: at, End: at.Add(time.Minute), Value: sample.steps, Unit: "count", Source: "test",
		}}); err != nil {
			t.Fatal(err)
		}
	}
	// The second chunk's date is already stored, so a walk that propagates the
	// first chunk's history changes into it would try to score it twice.
	if err := engine.ComputeDay(ctx, user, chunks[1].from); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE TABLE rescore_attempts (day date NOT NULL);
		CREATE FUNCTION record_rescore_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO rescore_attempts VALUES (NEW.day);
			RETURN NEW;
		END;
		$$;
		CREATE TRIGGER record_rescore_attempt BEFORE INSERT ON daily_scores
		    FOR EACH ROW EXECUTE FUNCTION record_rescore_attempt();
	`); err != nil {
		t.Fatal(err)
	}
	// The chunks alone: rescoreAccount's sleep-base step scores its own window first, on purpose.
	if err := scoreChunks(ctx, engine, user, chunks); err != nil {
		t.Fatal(err)
	}
	var missing, duplicates int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE attempts = 0), count(*) FILTER (WHERE attempts > 1)
		FROM (
		    SELECT d.day, count(a.day) AS attempts
		    FROM generate_series($1::date::timestamp, $2::date::timestamp, interval '1 day') AS d(day)
		    LEFT JOIN rescore_attempts a ON a.day = d.day::date
		    GROUP BY d.day
		) counts`, chunks[0].from, chunks[1].to).Scan(&missing, &duplicates); err != nil {
		t.Fatal(err)
	}
	if missing != 0 || duplicates != 0 {
		t.Fatalf("chunk scoring: %d missing dates, %d scored more than once; want 0 and 0", missing, duplicates)
	}
	rows, err := st.DailyScores(ctx, user, "2026-09-05", "2026-09-06")
	if err != nil {
		t.Fatal(err)
	}
	for day, want := range map[string]int{"2026-09-05": 123, "2026-09-06": 456} {
		var got int
		for _, row := range rows {
			if row.Day == day && row.Steps != nil {
				got = *row.Steps
			}
		}
		if got != want {
			t.Errorf("%s got %d steps, want %d", day, got, want)
		}
	}
}

// Codex #311 r1 (D340): the old model learned a sleep base from phone nights (time in bed only). The new learner
// cannot confirm it from measured nights, so the rescore puts it back to the default before it scores the range, and
// the rescored days carry the default; an account with a base set by hand keeps it, and the unconfirmed estimate is
// dropped so turning the manual base off cannot bring it back. A second run (a retry) changes nothing.
func TestRescoreResetsALearnedBaseThatMeasuredNightsCannotConfirm(t *testing.T) {
	st, engine, auto := scoringStore(t)
	ctx := t.Context()
	manual := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: manual}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, manual, model.UserPatch{TZ: new("UTC"), SleepBaseMin: new(450)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, manual, "test", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	today := ryftage.CivilDate(now)
	for _, id := range []uuid.UUID{auto, manual} {
		// 30 phone nights, 23:00–07:00 in bed and nothing else, before today.
		var segs []model.SleepSegment
		for k := 1; k <= 30; k++ {
			wake := today.AddDate(0, 0, -k)
			segs = append(segs, model.SleepSegment{Start: wake.Add(-time.Hour), End: wake.Add(7 * time.Hour),
				Stage: model.SleepInBed, Source: "iPhone"})
		}
		if _, err := st.UpsertSleep(ctx, id, segs); err != nil {
			t.Fatal(err)
		}
		// What the old model's weekly estimate left behind.
		if _, err := st.SetLearnedBase(ctx, id, 540); err != nil {
			t.Fatal(err)
		}
	}
	check := func(run int) {
		t.Helper()
		u, _, err := st.GetUser(ctx, auto)
		if err != nil {
			t.Fatal(err)
		}
		if u.SleepBaseMin != 460 || u.SleepBaseSource != model.BaseDefault || u.SleepBaseLearnedMin != nil || u.SleepBaseLearnedAt != nil {
			t.Errorf("run %d: base %d (%s), learned %v at %v; want the default 460 and no estimate",
				run, u.SleepBaseMin, u.SleepBaseSource, u.SleepBaseLearnedMin, u.SleepBaseLearnedAt)
		}
		// Yesterday, and a day of the learner's window before a 7-day range (the reconcile scored it with 540 first).
		for _, back := range []int{1, 20} {
			day := today.AddDate(0, 0, -back).Format(time.DateOnly)
			rows, err := st.DailyScores(ctx, auto, day, day)
			if err != nil || len(rows) != 1 {
				t.Fatalf("run %d: %d rows for %s: %v", run, len(rows), day, err)
			}
			if d := rows[0]; !d.SleepEstimated || d.SleepNeedBaseMin == nil || *d.SleepNeedBaseMin != 460 {
				t.Errorf("run %d: %s estimated=%t need base %v; want an estimated night scored with the default 460",
					run, day, d.SleepEstimated, d.SleepNeedBaseMin)
			}
		}
		m, _, err := st.GetUser(ctx, manual)
		if err != nil {
			t.Fatal(err)
		}
		if m.SleepBaseMin != 450 || m.SleepBaseSource != model.BaseManual || m.SleepBaseLearnedMin != nil {
			t.Errorf("run %d: manual base %d (%s), learned %v; want 450 by hand and no estimate",
				run, m.SleepBaseMin, m.SleepBaseSource, m.SleepBaseLearnedMin)
		}
	}
	// Run 1 is a short range (-days 7): the reset widens it to the learner's window. Run 2, the retry, is longer.
	for _, r := range []struct{ run, days int }{{1, 7}, {2, 40}} {
		for _, id := range []uuid.UUID{auto, manual} {
			if err := rescoreAccount(ctx, engine, id, rescoreChunks(now, r.days)); err != nil {
				t.Fatal(err)
			}
		}
		check(r.run)
	}
}

// thresholdNights stores 29 measured nights (a watch's core sleep, waking at 07:00 UTC on each of the 29 dates before
// today) whose recovery the sleep base decides, and the base an older model learned, 540 (Codex #311 r2). The account
// has no heart rate, HRV or resting HR, so a night's recovery is its sleep performance alone, against a need of the
// base plus the debt term (no strain, no naps). The nights repeat 430, 470 and 360 minutes asleep:
//
//   - scored with 540, the shortfall holds the debt term at its cap, a need of 600: recovery 72, 78 and 60. The 430 and
//     470 nights reach the learner's 67 (20 of 29), the 360 nights miss it by 7: median 450.
//   - scored with 450, a need of 510 at most: recovery 84, 92 and 71. All 29 nights qualify: median 430.
//
// So the learner moves 540 to 450 on the window scored with 540, and 450 to 430 on the same window scored with 450:
// a reconcile that learns again from the rows its own range scored ends on another base. Every recovery is at least 4
// points from the threshold.
func thresholdNights(t *testing.T, st *store.Store, id uuid.UUID, today time.Time) {
	t.Helper()
	asleep := [3]int{360, 430, 470}
	var segs []model.SleepSegment
	for k := 1; k <= 29; k++ {
		wake := today.AddDate(0, 0, -k).Add(7 * time.Hour)
		segs = append(segs, model.SleepSegment{Start: wake.Add(-time.Duration(asleep[k%3]) * time.Minute), End: wake,
			Stage: model.SleepCore, Source: "watch"})
	}
	if _, err := st.UpsertSleep(t.Context(), id, segs); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetLearnedBase(t.Context(), id, 540); err != nil {
		t.Fatal(err)
	}
}

// learnedState is the account's sleep base and its daily_scores rows, each as JSON without the user and computed_at,
// by day: what a rescore leaves behind.
type learnedState struct {
	base    int
	source  string
	learned *int
	rows    map[string]string
}

func learnedStateOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) learnedState {
	t.Helper()
	ctx := t.Context()
	var s learnedState
	if err := pool.QueryRow(ctx, `SELECT sleep_base_min, sleep_base_source, sleep_base_learned_min FROM users WHERE id=$1`,
		id).Scan(&s.base, &s.source, &s.learned); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), (to_jsonb(d) - 'user_id' - 'computed_at')::text
		FROM daily_scores d WHERE user_id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	s.rows = map[string]string{}
	for rows.Next() {
		var day, row string
		if err := rows.Scan(&day, &row); err != nil {
			t.Fatal(err)
		}
		s.rows[day] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return s
}

// sameLearnedState reports where got differs from want: the base, the estimate, a row.
func sameLearnedState(t *testing.T, what string, got, want learnedState) {
	t.Helper()
	if got.base != want.base || got.source != want.source || (got.learned == nil) != (want.learned == nil) ||
		(got.learned != nil && *got.learned != *want.learned) {
		t.Errorf("%s: base %d (%s), learned %v; want %d (%s), learned %v", what, got.base, got.source, deref(got.learned),
			want.base, want.source, deref(want.learned))
	}
	if !maps.Equal(got.rows, want.rows) {
		n := 0
		for day, row := range want.rows {
			if got.rows[day] != row {
				n++
			}
		}
		t.Errorf("%s: %d of %d daily_scores rows differ (%d rows); want the same rows", what, n, len(want.rows), len(got.rows))
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// Codex #311 r2 (D340): the reconcile decides once per model version. A completed rescore followed by a rerun (the
// job started again) ends on the first run's base and the first run's rows: the rerun gets the stored decision back
// and scores the same widened range with the same base. The fixture is checked first: the rows the first run left
// teach the learner another base, so a rerun that learned again would move it.
func TestRescoreRerunEndsOnTheFirstRunsBaseAndRows(t *testing.T) {
	st, engine, id, pool := scoringStoreAndPool(t)
	ctx := t.Context()
	now := time.Now().UTC()
	thresholdNights(t, st, id, ryftage.CivilDate(now))
	chunks := rescoreChunks(now, 7) // the base moves, so the range widens to the learner's window
	today := chunks[len(chunks)-1].to

	if err := rescoreAccount(ctx, engine, id, chunks); err != nil {
		t.Fatal(err)
	}
	first := learnedStateOf(t, pool, id)
	if first.source != model.BaseLearned || first.base == 540 || first.learned == nil || *first.learned != first.base {
		t.Fatalf("first run: base %d (%s), learned %v; want a learned base moved from 540 (450)", first.base, first.source,
			deref(first.learned))
	}
	hist, err := st.ScoreHistory(ctx, id, ryftage.CivilDate(now).AddDate(0, 0, 1).Format(time.DateOnly), 31)
	if err != nil {
		t.Fatal(err)
	}
	if again, ok := scoring.LearnedSleepBase(today, hist); !ok || again == first.base {
		t.Fatalf("fixture: the rows scored with %d teach %d (%v); want another base (430)", first.base, again, ok)
	}

	if err := rescoreAccount(ctx, engine, id, chunks); err != nil {
		t.Fatal(err)
	}
	sameLearnedState(t, "rerun", learnedStateOf(t, pool, id), first)
}

// Codex #311 r2 (D340): a run interrupted right after the reconcile stored the new base (before the range) and
// retried ends where one uninterrupted run of a twin account with the same data ends: the same base, the same rows.
func TestRescoreRetryAfterTheBaseWriteEndsLikeOneRun(t *testing.T) {
	st, engine, interrupted, pool := scoringStoreAndPool(t)
	ctx := t.Context()
	twin := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: twin}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, twin, model.UserPatch{TZ: new("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, twin, "test", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []uuid.UUID{interrupted, twin} {
		thresholdNights(t, st, id, ryftage.CivilDate(now))
	}
	chunks := rescoreChunks(now, 7)
	today := chunks[len(chunks)-1].to

	// The interrupted run: the reconcile alone (window, estimate, base write), then the job again from the start.
	outcome, err := engine.ReconcileLearnedBase(ctx, interrupted, today)
	if err != nil || outcome != scoring.LearnApplied {
		t.Fatalf("reconcile before the interruption: %q, %v; want %q", outcome, err, scoring.LearnApplied)
	}
	if err := rescoreAccount(ctx, engine, interrupted, chunks); err != nil {
		t.Fatal(err)
	}
	if err := rescoreAccount(ctx, engine, twin, chunks); err != nil {
		t.Fatal(err)
	}
	want := learnedStateOf(t, pool, twin)
	if want.source != model.BaseLearned || want.base == 540 {
		t.Fatalf("one run: base %d (%s); want a learned base moved from 540 (450)", want.base, want.source)
	}
	sameLearnedState(t, "retry after the base write", learnedStateOf(t, pool, interrupted), want)
}

func TestRescore455DaysBoundsOnlyHeartZoneKeys(t *testing.T) {
	st, engine, user, _ := scoringStoreAndPool(t)
	ctx := t.Context()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 23, 45, 0, 0, time.UTC)
	st.ScoringNow = func() time.Time { return now }
	today := now.In(loc)
	tz, birth, maxHR := loc.String(), 1990, 190
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: &tz, BirthYear: &birth}, &maxHR); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	var samples []model.Sample
	for i := range ryftage.RescoreDays {
		at := today.AddDate(0, 0, -i)
		for _, t := range []time.Time{at, at.Add(time.Minute)} {
			samples = append(samples, model.Sample{Type: model.SampleHeartRate, Start: t, End: t, Value: 155, Unit: "count/min", Source: "watch"})
		}
	}
	if _, err := st.UpsertSamples(ctx, user, samples); err != nil {
		t.Fatal(err)
	}
	// Populate just day 401 while it is still day 400. The full job must retain it
	// while leaving other older dates without a measurement.
	retained := today.AddDate(0, 0, -401).Format(time.DateOnly)
	now = now.AddDate(0, 0, -1)
	if err := engine.ComputeDay(ctx, user, retained); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 1)
	chunks := rescoreChunks(today, ryftage.RescoreDays)
	if err := scoreChunks(ctx, engine, user, chunks); err != nil {
		t.Fatal(err)
	}
	rows, err := st.DailyScores(ctx, user, chunks[0].from, today.Format(time.DateOnly))
	if err != nil || len(rows) != 455 {
		t.Fatalf("scored %d days, want 455: %v", len(rows), err)
	}
	first := today.AddDate(0, 0, -400).Format(time.DateOnly)
	for _, row := range rows {
		if row.Strain == nil || *row.Strain <= 0 {
			t.Fatalf("missing ordinary Strain on %s", row.Day)
		}
		for _, key := range []string{"heart_zone_minutes", "hr_minutes_awake"} {
			value, present := row.Details[key]
			if present != (row.Day >= first || row.Day == retained) || present && value == float64(0) {
				t.Fatalf("%s on %s: %v (present %t)", key, row.Day, value, present)
			}
		}
	}
}
