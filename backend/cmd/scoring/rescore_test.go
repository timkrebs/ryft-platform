package main

import (
	"testing"
	"time"

	"github.com/google/uuid"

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
