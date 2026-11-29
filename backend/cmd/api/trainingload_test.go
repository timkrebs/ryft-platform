package main

import (
	"context"
	"encoding/json"
	"math"
	"math/rand"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestDaysServeTrainingLoad(t *testing.T) {
	rr := newRecoveryRig(t)
	ctx := context.Background()
	a, b := rr.user(), rr.user()
	if _, err := rr.pool.Exec(ctx, `UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, trimp, hr_min, muscular_trimp) VALUES
		($1, '2026-09-27', 800, 60, NULL), ($1, '2026-09-28', 16.21, NULL, NULL),
		($1, '2026-10-24', 10.04, 60, 6.15), ($1, '2026-10-25', 33.37, 0, 7.28),
		($1, '2026-10-26', NULL, NULL, NULL), ($2, '2026-10-25', 900, 900, 900),
		($2, '2026-10-27', 900, 900, 900)`, a, b); err != nil {
		t.Fatal(err)
	}
	// The samples below are inserted after these rows, so by their created_at the
	// rollups would not have seen them (D320). This test is about the load numbers,
	// not about late samples: the rows were computed after everything arrived.
	if _, err := rr.pool.Exec(ctx, `UPDATE daily_scores SET computed_at = now() + interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	sessionA := uuid.New()
	if _, err := rr.pool.Exec(ctx, `INSERT INTO sessions (user_id, id, status, started_at) VALUES
		($1, $3, 'completed', '2026-10-24T22:15:00Z'), ($2, $4, 'completed', '2026-10-01T00:00:00Z')`,
		a, b, sessionA, uuid.New()); err != nil {
		t.Fatal(err)
	}

	// Local dates straddle the end of daylight saving time in Berlin.
	midnightWorkout := time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC)
	curveWorkout := time.Date(2026, 10, 25, 11, 0, 0, 0, time.UTC)
	addWorkout := func(user uuid.UUID, start time.Time, src string, avg *float64, rpe float64) uuid.UUID {
		t.Helper()
		w := model.Workout{ID: uuid.New(), Activity: "running", Start: start, End: start.Add(time.Hour), Source: src, AvgHR: avg}
		if _, err := rr.st.UpsertWorkouts(ctx, user, []model.Workout{w}); err != nil {
			t.Fatal(err)
		}
		if _, err := rr.st.PutWorkoutRating(ctx, user, nil, w.ID, rpe); err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	noHR := addWorkout(a, midnightWorkout, "phone", nil, 8)
	avgHR := 150.0
	addWorkout(a, curveWorkout.Add(-3*time.Hour), "watch", &avgHR, 10)
	addWorkout(a, curveWorkout, "watch", nil, 10)
	dupe := addWorkout(a, midnightWorkout, "second watch", nil, 10)
	if _, err := rr.pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$2 WHERE user_id=$1 AND id=$3`, a, noHR, dupe); err != nil {
		t.Fatal(err)
	}
	// A phone-only workout on a local date without a score row (Oct 23, 00:30
	// Berlin): it still counts, 60 min at RPE 10 → 261.925, and as a data day.
	addWorkout(a, midnightWorkout.AddDate(0, 0, -2), "phone", nil, 10)
	addWorkout(a, curveWorkout.Add(12*time.Hour+30*time.Minute), "phone", nil, 2.5)
	// A rated Train session's workout without heart rate (Oct 25, 17:00 Berlin):
	// its sets are the muscular part, so the rating adds no cardio TRIMP (D308).
	lift := addWorkout(a, curveWorkout.Add(5*time.Hour), "phone", nil, 10)
	if _, err := rr.pool.Exec(ctx, `UPDATE workouts SET session_id=$2 WHERE user_id=$1 AND id=$3`, a, sessionA, lift); err != nil {
		t.Fatal(err)
	}
	// Sept 27, 23:30 Berlin: inside the padded workout read, before the lookback
	// of the first row (Sept 28): dropped, else 261.9 would move its chronic load.
	addWorkout(a, time.Date(2026, 9, 27, 21, 30, 0, 0, time.UTC), "phone", nil, 10)
	addWorkout(b, midnightWorkout, "watch", nil, 10)

	sample := func(at time.Time, source string) model.Sample {
		return model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: 150, Unit: "bpm", Source: source}
	}
	// The competing same-hour samples collapse to one in the first workout.
	// The later workout has two samples, including one exactly at its end.
	if _, err := rr.st.UpsertSamples(ctx, a, []model.Sample{
		sample(midnightWorkout, "watch"), sample(midnightWorkout.Add(time.Minute), "second watch"),
		sample(curveWorkout, "watch"), sample(curveWorkout.Add(time.Hour), "watch"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.st.UpsertSamples(ctx, b, []model.Sample{
		sample(midnightWorkout.Add(2*time.Minute), "watch"), sample(midnightWorkout.Add(3*time.Minute), "watch"),
	}); err != nil {
		t.Fatal(err)
	}

	// recovery.checkin off (the seeded default): ratings count nowhere (D298,
	// D299), so cardio is the stored heart-rate TRIMP alone (10.04 + 33.37). Oct 24
	// (hr_min 60) is a data day, and so is Oct 25: its watch workout has an avg_hr
	// and no samples, a heart-rate data day whatever the flag says (stored trimp
	// still null, so no load: D320).
	var off []model.DailyScore
	rr.call(a, http.MethodGet, "/v1/days?from=2026-10-25&to=2026-10-26", nil, 200, &off)
	if len(off) != 2 {
		t.Fatalf("score rows with the flag off: %+v", off)
	}
	for _, row := range off {
		c := row.TrainingLoad.Cardio
		if c.Acute7D != 43.4 || c.DaysWithData != 2 {
			t.Errorf("flag off, %s: cardio %+v, want acute 43.4 over 2 data days (no ratings)", row.Day, c)
		}
	}

	rr.flags(nil, []uuid.UUID{a})
	var rows []model.DailyScore
	rr.call(a, http.MethodGet, "/v1/days?from=2026-10-25&to=2026-10-26", nil, 200, &rows)
	if len(rows) != 2 || rows[0].Day != "2026-10-25" || rows[1].Day != "2026-10-26" {
		t.Fatalf("score rows: %+v", rows)
	}
	part := func(acute, chronic float64, days int) model.LoadPart {
		return model.LoadPart{Acute7D: acute, Chronic28DWeekly: chronic, DaysWithData: days, WindowDays: 28}
	}
	// Cardio acute is 261.925 (Oct 23, unscored) + 10.04 + 33.37 + 115.112… =
	// 420.447; Sept 28 (16.21) contributes only to the first row's chronic window.
	// Data days: Oct 23 (rating), 24 (heart rate), 25 (ratings), and on the
	// second row Oct 26 (the 2.5 rating: no load, but data).
	for i, want := range []model.TrainingLoad{
		{Cardio: part(420.4, 109.2, 3), Muscular: part(13.4, 3.4, 1)},
		{Cardio: part(420.4, 105.1, 4), Muscular: part(13.4, 3.4, 2)},
	} {
		got := rows[i].TrainingLoad
		if got == nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("training load on %s: %+v, want %+v", rows[i].Day, got, want)
		}
	}
	var detail model.DayDetail
	rr.call(a, http.MethodGet, "/v1/days/2026-10-25", nil, 200, &detail)
	if detail.Score.TrainingLoad == nil || !reflect.DeepEqual(detail.Score.TrainingLoad, rows[0].TrainingLoad) {
		t.Errorf("detail load: %+v, want %+v", detail.Score.TrainingLoad, rows[0].TrainingLoad)
	}
	if len(detail.Workouts) != 4 || detail.Workouts[0].ID != noHR {
		t.Errorf("detail workouts: %+v", detail.Workouts)
	}

	var placeholder struct {
		Score map[string]json.RawMessage `json:"score"`
	}
	rr.call(a, http.MethodGet, "/v1/days/2026-10-27", nil, 200, &placeholder)
	if got := string(placeholder.Score["training_load"]); got != "null" {
		t.Errorf("placeholder training_load = %q, want null", got)
	}
}

// loadRig seeds workouts, samples and score rows for the training-load tests below.
type loadRig struct {
	*recoveryRig
	user uuid.UUID
}

func newLoadRig(t *testing.T) loadRig {
	rr := newRecoveryRig(t)
	return loadRig{recoveryRig: rr, user: rr.user()}
}

// workout stores a one-hour-or-so workout of the user with its stored trimp (nil: not scored yet) and, when rpe is
// set, a session rating.
func (lr loadRig) workout(start time.Time, minutes int, source string, avgHR *float64, trimp *float64, rpe float64) uuid.UUID {
	lr.t.Helper()
	ctx := context.Background()
	w := model.Workout{ID: uuid.New(), Activity: "running", Start: start, End: start.Add(time.Duration(minutes) * time.Minute), Source: source, AvgHR: avgHR}
	if _, err := lr.st.UpsertWorkouts(ctx, lr.user, []model.Workout{w}); err != nil {
		lr.t.Fatal(err)
	}
	if trimp != nil {
		if _, err := lr.pool.Exec(ctx, `UPDATE workouts SET trimp=$3 WHERE user_id=$1 AND id=$2`, lr.user, w.ID, *trimp); err != nil {
			lr.t.Fatal(err)
		}
	}
	if rpe > 0 {
		if _, err := lr.st.PutWorkoutRating(ctx, lr.user, nil, w.ID, rpe); err != nil {
			lr.t.Fatal(err)
		}
	}
	return w.ID
}

func (lr loadRig) heartRate(source string, times ...time.Time) {
	lr.t.Helper()
	var in []model.Sample
	for _, at := range times {
		in = append(in, model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: 150, Unit: "bpm", Source: source})
	}
	if _, err := lr.st.UpsertSamples(context.Background(), lr.user, in); err != nil {
		lr.t.Fatal(err)
	}
}

func (lr loadRig) exec(sql string, args ...any) {
	lr.t.Helper()
	if _, err := lr.pool.Exec(context.Background(), sql, args...); err != nil {
		lr.t.Fatal(err)
	}
}

// cardio reads the cardio part of the day's training load from GET /v1/days.
func (lr loadRig) cardio(day string) model.LoadPart {
	lr.t.Helper()
	var rows []model.DailyScore
	lr.call(lr.user, http.MethodGet, "/v1/days?from="+day+"&to="+day, nil, 200, &rows)
	if len(rows) != 1 || rows[0].TrainingLoad == nil {
		lr.t.Fatalf("score rows on %s: %+v", day, rows)
	}
	return rows[0].TrainingLoad.Cardio
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// A workout with an average heart rate and fewer than two samples has its load from scoring's average-heart-rate path
// (stored in workouts.trimp), which daily_scores.trimp (raw samples only) does not hold: the API adds it and counts the
// date as a heart-rate data day, with the ratings flag off or on, and a rating never adds on top (D320).
func TestDaysCountAverageHeartRateWorkouts(t *testing.T) {
	lr := newLoadRig(t)
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min, computed_at) VALUES ($1, '2026-11-10', 0, 0, now() + interval '1 day')`, lr.user)
	avg, scored, big, small := 140.0, 50.0, 999.0, 20.0
	// No samples: counts with its stored 50. Rated 8 as well, which adds nothing.
	lr.workout(t0, 60, "watch", &avg, &scored, 8)
	// Three samples: the day's rollup has them, its stored trimp must not count twice.
	lr.workout(t0.Add(2*time.Hour), 60, "watch", &avg, &big, 0)
	lr.heartRate("watch", t0.Add(2*time.Hour+10*time.Minute), t0.Add(2*time.Hour+20*time.Minute), t0.Add(2*time.Hour+30*time.Minute))
	// One sample: still no curve, so the average-heart-rate load (20) counts.
	lr.workout(t0.Add(4*time.Hour), 60, "watch", &avg, &small, 0)
	lr.heartRate("watch", t0.Add(4*time.Hour+10*time.Minute))
	// A Train session's workout and a workout not scored yet: no cardio from the first, zero from the second.
	lr.workout(t0.Add(6*time.Hour), 60, model.SessionSource, &avg, &big, 0)
	lr.workout(t0.Add(8*time.Hour), 60, "watch", &avg, nil, 0)

	for _, ratings := range []bool{false, true} {
		if ratings {
			lr.flags(nil, []uuid.UUID{lr.user})
		}
		c := lr.cardio("2026-11-10")
		if c.Acute7D != 70 || c.DaysWithData != 1 {
			t.Errorf("ratings %v: cardio %+v, want acute 70 (50 + 20) over 1 heart-rate data day", ratings, c)
		}
	}

	// Nov 11 has no score row of its own: its workout still counts, from its stored load. Nov 12 is read.
	lr.workout(t0.AddDate(0, 0, 1), 60, "watch", &avg, &scored, 0)
	lr.exec(`INSERT INTO daily_scores (user_id, day) VALUES ($1, '2026-11-12')`, lr.user)
	if c := lr.cardio("2026-11-12"); c.Acute7D != 120 || c.DaysWithData != 2 {
		t.Errorf("a date without a score row: cardio %+v, want acute 120 over 2 data days", c)
	}
}

// Samples that arrive after a day was scored are not in its stored trimp until the rescore: judging the rating by them
// would drop the load before it is added back (D320). Eligibility looks only at samples created by the day's computed_at.
func TestDaysJudgeHeartRateBySamplesTheRollupSaw(t *testing.T) {
	lr := newLoadRig(t)
	lr.flags(nil, []uuid.UUID{lr.user})
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min, computed_at) VALUES
		($1, '2026-11-10', 0, 0, now() - interval '1 hour'), ($1, '2026-11-12', 0, 0, now() - interval '1 hour')`, lr.user)
	avg, stored := 150.0, 30.0
	lr.workout(t0, 60, "phone", nil, nil, 8)
	lr.workout(t0.Add(5*time.Hour), 60, "watch", &avg, &stored, 0)
	// The watch uploaded after the scoring ran.
	lr.heartRate("watch", t0.Add(10*time.Minute), t0.Add(20*time.Minute), t0.Add(5*time.Hour+10*time.Minute), t0.Add(5*time.Hour+20*time.Minute))

	rated := round1(scoring.RatedWorkoutTRIMP(60, 8) + stored)
	if c := lr.cardio("2026-11-12"); c.Acute7D != rated || c.DaysWithData != 1 {
		t.Errorf("before the rescore: cardio %+v, want acute %v (the rating and the average-heart-rate load) over 1 data day", c, rated)
	}
	// The rescore integrates the samples into the day's trimp and moves computed_at.
	lr.exec(`UPDATE daily_scores SET computed_at = now(), trimp = trimp + 40, hr_min = 30 WHERE day = '2026-11-10'`)
	if c := lr.cardio("2026-11-12"); c.Acute7D != 40 || c.DaysWithData != 1 {
		t.Errorf("after the rescore: cardio %+v, want acute 40 (the samples' load, no rating, no average) over 1 data day", c)
	}
}

// A sample's load lives in the score row of the sample's own local date, and ingest rescores only that date. A rated
// workout across local midnight whose after-midnight samples arrive late: the next date is rescored (its trimp holds
// them), the workout's start date is not. Its samples are judged by their own date's computed_at, so the rating adds
// nothing: the load is the next date's trimp once (D320).
func TestDaysJudgeSamplesByTheirOwnDate(t *testing.T) {
	lr := newLoadRig(t)
	lr.flags(nil, []uuid.UUID{lr.user})
	lr.exec(`UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, lr.user)
	// Berlin is UTC+1 in November. 23:58 on Nov 10 local is 22:58Z; the workout ends 00:40 on Nov 11 local (23:40Z).
	start := time.Date(2026, 11, 10, 22, 58, 0, 0, time.UTC)
	lr.workout(start, 42, "phone", nil, nil, 8)
	// Both samples start after the local midnight (23:00Z): 00:10 and 00:20 on Nov 11 local.
	lr.heartRate("watch", time.Date(2026, 11, 10, 23, 10, 0, 0, time.UTC), time.Date(2026, 11, 10, 23, 20, 0, 0, time.UTC))
	// The samples were created just now. Nov 10 was computed an hour before they arrived and never since; Nov 11 was
	// rescored afterwards and integrated them: trimp 40.
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min, computed_at) VALUES
		($1, '2026-11-10', 0, 0, now() - interval '1 hour'), ($1, '2026-11-11', 40, 60, now() + interval '1 day')`, lr.user)

	// Acute = Nov 11's 40 + Nov 10's 0, the rating not added (the 2 samples, both of Nov 11, were seen by Nov 11's
	// row). Judged by Nov 10's computed_at they would be unseen and the rating would add on top:
	// round1(RatedWorkoutTRIMP(42, 8)) more. Chronic = 40 / 4 = 10. Data days: Nov 10 (the rating), Nov 11 (heart rate).
	got := lr.cardio("2026-11-11")
	if got.Acute7D != 40 || got.Chronic28DWeekly != 10 || got.DaysWithData != 2 {
		t.Errorf("cardio %+v, want acute 40, chronic 10 over 2 data days (not %v on top)", got, round1(scoring.RatedWorkoutTRIMP(42, 8)))
	}
}

// seenSpans cuts a window at local midnights (Berlin is UTC+1 in November, so the midnights are at 23:00Z) and leaves out
// the dates without a score row.
func TestSeenSpans(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	z := func(day, h int) time.Time { return time.Date(2026, 11, day, h, 0, 0, 0, time.UTC) }
	b10, b11, b12 := z(1, 0), z(2, 0), z(3, 0)
	all := map[string]time.Time{"2026-11-10": b10, "2026-11-11": b11, "2026-11-12": b12}
	for _, c := range []struct {
		name     string
		from, to time.Time
		rows     map[string]time.Time
		want     []store.HRSeen
	}{
		{"one date", z(10, 8), z(10, 10), all, []store.HRSeen{{From: z(10, 8), To: z(10, 10), By: b10}}},
		{"across one midnight", z(10, 22), z(11, 0), all,
			[]store.HRSeen{{From: z(10, 22), To: z(10, 23), By: b10}, {From: z(10, 23), To: z(11, 0), By: b11}}},
		{"the first date has no row", z(10, 22), z(11, 0), map[string]time.Time{"2026-11-11": b11},
			[]store.HRSeen{{From: z(10, 23), To: z(11, 0), By: b11}}},
		{"across two midnights", z(10, 22), z(12, 1), all, []store.HRSeen{
			{From: z(10, 22), To: z(10, 23), By: b10}, {From: z(10, 23), To: z(11, 23), By: b11}, {From: z(11, 23), To: z(12, 1), By: b12}}},
		{"no rows", z(10, 22), z(11, 0), nil, nil},
	} {
		got := seenSpans(c.from, c.to, berlin, c.rows)
		same := len(got) == len(c.want)
		for i := 0; same && i < len(got); i++ { // instants, whatever their location
			same = got[i].From.Equal(c.want[i].From) && got[i].To.Equal(c.want[i].To) && got[i].By.Equal(c.want[i].By)
		}
		if !same {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A score row in year 1 puts the lookback before year 1, which Postgres has no date for: the lookback stops at 0001-01-01.
func TestDaysLookbackStopsAtYearOne(t *testing.T) {
	lr := newLoadRig(t)
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min) VALUES ($1, '0001-01-15', 12, 20)`, lr.user)
	var rows []model.DailyScore
	lr.call(lr.user, http.MethodGet, "/v1/days?from=0001-01-01&to=0001-01-31", nil, 200, &rows)
	if len(rows) != 1 || rows[0].TrainingLoad == nil || rows[0].TrainingLoad.Cardio.Acute7D != 12 {
		t.Errorf("year-1 rows: %+v", rows)
	}
	// The same through the day view.
	var detail model.DayDetail
	lr.call(lr.user, http.MethodGet, "/v1/days/0001-01-15", nil, 200, &detail)
	if detail.Score.TrainingLoad == nil || detail.Score.TrainingLoad.Cardio.Acute7D != 12 {
		t.Errorf("year-1 day: %+v", detail.Score.TrainingLoad)
	}
}

// HeartRateCountsInWindows must count what scoring.WorkoutSamples keeps, on the same rows: several sources per hour,
// ties, workouts across hours, overlapping windows.
func TestHeartRateCountsMatchScoringWorkoutSamples(t *testing.T) {
	lr := newLoadRig(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(318))
	day := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sources := []string{"watch", "phone", "Zeta", "alpha"}
	var seeded []model.Sample
	for range 400 {
		at := day.Add(time.Duration(8*60+rng.Intn(5*60))*time.Minute + time.Duration(rng.Intn(60))*time.Second)
		seeded = append(seeded, model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: 150, Unit: "bpm", Source: sources[rng.Intn(len(sources))]})
	}
	if _, err := lr.st.UpsertSamples(ctx, lr.user, seeded); err != nil {
		t.Fatal(err)
	}
	var windows []store.HRWindow
	var want []int
	seen := time.Now().Add(time.Hour)
	for range 40 {
		start := day.Add(time.Duration(8*60+rng.Intn(4*60))*time.Minute + time.Duration(rng.Intn(60))*time.Second)
		w := model.Workout{Start: start, End: start.Add(time.Duration(1+rng.Intn(90)) * time.Minute)}
		end := scoring.WorkoutWindowEnd(w)
		from, to := scoring.SampleWindow(w.Start, end)
		around, err := lr.st.SamplesBetween(ctx, lr.user, model.SampleHeartRate, from, to)
		if err != nil {
			t.Fatal(err)
		}
		windows = append(windows, store.HRWindow{Start: w.Start, End: end, Seen: []store.HRSeen{{From: from, To: to, By: seen}}})
		want = append(want, len(scoring.WorkoutSamples(w, around)))
	}
	got, err := lr.st.HeartRateCountsInWindows(ctx, lr.user, windows)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("counts %v, want scoring's %v", got, want)
	}
}
