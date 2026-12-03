package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

func TestDaysServeTrainingLoad(t *testing.T) {
	rr := newRecoveryRig(t)
	ctx := context.Background()
	a, b := rr.user(), rr.user()
	if _, err := rr.pool.Exec(ctx, `UPDATE users SET tz='Europe/Berlin', sex='male' WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, trimp, hr_min, muscular_trimp, hr_workouts) VALUES
		($1, '2026-09-27', 800, 60, NULL, '{}'), ($1, '2026-09-28', 16.21, NULL, NULL, '{}'),
		($1, '2026-10-24', 10.04, 60, 6.15, '{}'), ($1, '2026-10-25', 33.37, 0, 7.28, '{}'),
		($1, '2026-10-26', NULL, NULL, NULL, '{}'), ($2, '2026-10-25', 900, 900, 900, '{}'),
		($2, '2026-10-27', 900, 900, 900, '{}')`, a, b); err != nil {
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
	curve := addWorkout(a, curveWorkout, "watch", nil, 10)
	dupe := addWorkout(a, midnightWorkout, "second watch", nil, 10)
	if _, err := rr.pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$2 WHERE user_id=$1 AND id=$3`, a, noHR, dupe); err != nil {
		t.Fatal(err)
	}
	// What the rollups integrated (D321): Oct 25's curve covers the 11:00 workout (its rating adds nothing), not the
	// one after midnight (its rating counts).
	if _, err := rr.pool.Exec(ctx, `UPDATE daily_scores SET hr_workouts=ARRAY[$2::uuid] WHERE user_id=$1 AND day='2026-10-25'`, a, curve); err != nil {
		t.Fatal(err)
	}
	// A phone-only workout on a local date without a score row (Oct 23, 00:30
	// Berlin): it still counts, 60 min at RPE 10 → 270.876 (midpoint), and as a data day.
	addWorkout(a, midnightWorkout.AddDate(0, 0, -2), "phone", nil, 10)
	addWorkout(a, curveWorkout.Add(12*time.Hour+30*time.Minute), "phone", nil, 2.5)
	// A rated Train session's workout without heart rate (Oct 25, 17:00 Berlin):
	// its sets are the muscular part, so the rating adds no cardio TRIMP (D308).
	lift := addWorkout(a, curveWorkout.Add(5*time.Hour), "phone", nil, 10)
	if _, err := rr.pool.Exec(ctx, `UPDATE workouts SET session_id=$2 WHERE user_id=$1 AND id=$3`, a, sessionA, lift); err != nil {
		t.Fatal(err)
	}
	// Sept 27, 23:30 Berlin: inside the padded workout read, before the lookback
	// of the first row (Sept 28): dropped, else 270.9 would move its chronic load.
	addWorkout(a, time.Date(2026, 9, 27, 21, 30, 0, 0, time.UTC), "phone", nil, 10)
	addWorkout(b, midnightWorkout, "watch", nil, 10)

	// recovery.checkin off (the seeded default): ratings count nowhere (D298,
	// D299), so cardio is the stored heart-rate TRIMP alone (10.04 + 33.37). Oct 24
	// (hr_min 60) is a data day, and so is Oct 25: its watch workout has an avg_hr
	// and no curve, a heart-rate data day whatever the flag says (stored trimp
	// still null, so no load: D324).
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
	// Cardio acute is 270.876 (Oct 23, unscored, RPE 10) + 10.04 + 33.37 + 123.08 (RPE 8) =
	// 437.37, the ratings at the midpoint coefficients 0.75/1.795 that every account uses
	// while no policy version names sex for Strain (D343; the male curve gave 261.925 +
	// … + 115.112 = 420.447). Sept 28 (16.21) contributes only to the first row's
	// chronic window. Data days: Oct 23 (rating), 24 (heart rate), 25 (ratings), and on
	// the second row Oct 26 (the 2.5 rating: no load, but data).
	for i, want := range []model.TrainingLoad{
		{Cardio: part(437.4, 113.4, 3), Muscular: part(13.4, 3.4, 1)},
		{Cardio: part(437.4, 109.3, 4), Muscular: part(13.4, 3.4, 2)},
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

// loadRig seeds workouts, samples and score rows for the training-load tests below, and scores days with the real
// engine, so each row's trimp and hr_workouts are what scoring writes.
type loadRig struct {
	*recoveryRig
	user   uuid.UUID
	engine *scoring.Engine
}

func newLoadRig(t *testing.T) loadRig {
	rr := newRecoveryRig(t)
	return loadRig{recoveryRig: rr, user: rr.user(), engine: scoring.NewEngine(rr.st, slog.New(slog.NewTextHandler(io.Discard, nil)))}
}

// other is a second account on the same rig.
func (lr loadRig) other() loadRig {
	return loadRig{recoveryRig: lr.recoveryRig, user: lr.recoveryRig.user(), engine: lr.engine}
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

// everyMinute is one time a minute in [from, to).
func everyMinute(from, to time.Time) []time.Time {
	var out []time.Time
	for at := from; at.Before(to); at = at.Add(time.Minute) {
		out = append(out, at)
	}
	return out
}

func (lr loadRig) exec(sql string, args ...any) {
	lr.t.Helper()
	if _, err := lr.pool.Exec(context.Background(), sql, args...); err != nil {
		lr.t.Fatal(err)
	}
}

// score runs the scoring engine on the days, in order, as ingest's events would.
func (lr loadRig) score(days ...string) {
	lr.t.Helper()
	for _, d := range days {
		if err := lr.engine.ComputeDay(context.Background(), lr.user, d); err != nil {
			lr.t.Fatal(err)
		}
	}
}

// dayTRIMP is the stored daily_scores.trimp of the day (0 when null).
func (lr loadRig) dayTRIMP(day string) float64 {
	lr.t.Helper()
	var x float64
	if err := lr.pool.QueryRow(context.Background(), `SELECT coalesce(trimp, 0) FROM daily_scores WHERE user_id=$1 AND day=$2::date`,
		lr.user, day).Scan(&x); err != nil {
		lr.t.Fatal(err)
	}
	return x
}

// workoutTRIMP is the stored workouts.trimp (0 when null).
func (lr loadRig) workoutTRIMP(id uuid.UUID) float64 {
	lr.t.Helper()
	var x float64
	if err := lr.pool.QueryRow(context.Background(), `SELECT coalesce(trimp, 0) FROM workouts WHERE user_id=$1 AND id=$2`,
		lr.user, id).Scan(&x); err != nil {
		lr.t.Fatal(err)
	}
	return x
}

// listed is the day's stored hr_workouts.
func (lr loadRig) listed(day string) []uuid.UUID {
	lr.t.Helper()
	var ids []uuid.UUID
	if err := lr.pool.QueryRow(context.Background(), `SELECT coalesce(hr_workouts, '{}') FROM daily_scores WHERE user_id=$1 AND day=$2::date`,
		lr.user, day).Scan(&ids); err != nil {
		lr.t.Fatal(err)
	}
	return ids
}

// cardio reads the cardio part of the day's training load from GET /v1/days.
func (lr loadRig) cardio(day string) model.LoadPart {
	lr.t.Helper()
	return lr.cardioThrough(day, day)
}

// cardioThrough reads day's cardio part from GET /v1/days?from=day&to=to.
func (lr loadRig) cardioThrough(day, to string) model.LoadPart {
	lr.t.Helper()
	var rows []model.DailyScore
	lr.call(lr.user, http.MethodGet, "/v1/days?from="+day+"&to="+to, nil, 200, &rows)
	if len(rows) == 0 || rows[0].Day != day || rows[0].TrainingLoad == nil {
		lr.t.Fatalf("score rows from %s to %s: %+v", day, to, rows)
	}
	return rows[0].TrainingLoad.Cardio
}

// detailCardio reads day's cardio part from GET /v1/days/{day}.
func (lr loadRig) detailCardio(day string) model.LoadPart {
	lr.t.Helper()
	var detail model.DayDetail
	lr.call(lr.user, http.MethodGet, "/v1/days/"+day, nil, 200, &detail)
	if detail.Score.TrainingLoad == nil {
		lr.t.Fatalf("day %s: no training load", day)
	}
	return detail.Score.TrainingLoad.Cardio
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// A workout with an average heart rate whose curve no rollup integrated has its load from scoring's
// average-heart-rate path (stored in workouts.trimp), which daily_scores.trimp (raw samples only) does not hold: the
// API adds it and counts the date as a heart-rate data day, with the ratings flag off or on, and a rating never adds
// on top (D324). Whether a rollup integrated it is the row's hr_workouts (D321).
func TestDaysCountAverageHeartRateWorkouts(t *testing.T) {
	lr := newLoadRig(t)
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	avg, scored, big, small := 140.0, 50.0, 999.0, 20.0
	// Not listed: counts with its stored 50. Rated 8 as well, which adds nothing.
	lr.workout(t0, 60, "watch", &avg, &scored, 8)
	// Listed: the day's rollup integrated its samples, its stored trimp must not count twice.
	curve := lr.workout(t0.Add(2*time.Hour), 60, "watch", &avg, &big, 0)
	// Not listed (one sample: no curve), so the average-heart-rate load (20) counts.
	lr.workout(t0.Add(4*time.Hour), 60, "watch", &avg, &small, 0)
	// A Train session's workout and a workout not scored yet: no cardio from the first, zero from the second.
	lr.workout(t0.Add(6*time.Hour), 60, model.SessionSource, &avg, &big, 0)
	lr.workout(t0.Add(8*time.Hour), 60, "watch", &avg, nil, 0)
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min, hr_workouts) VALUES ($1, '2026-11-10', 0, 0, ARRAY[$2::uuid])`, lr.user, curve)

	for _, ratings := range []bool{false, true} {
		if ratings {
			lr.flags(nil, []uuid.UUID{lr.user})
		}
		c := lr.cardio("2026-11-10")
		if c.Acute7D != 70 || c.DaysWithData != 1 {
			t.Errorf("ratings %v: cardio %+v, want acute 70 (50 + 20) over 1 heart-rate data day", ratings, c)
		}
	}

	// Nov 11 has no score row of its own: its workout still counts, from its stored load. Nov 12 is read; it was
	// rolled up before 0075 (NULL) without a curve, so it covers nothing.
	lr.workout(t0.AddDate(0, 0, 1), 60, "watch", &avg, &scored, 0)
	lr.exec(`INSERT INTO daily_scores (user_id, day) VALUES ($1, '2026-11-12')`, lr.user)
	if c := lr.cardio("2026-11-12"); c.Acute7D != 120 || c.DaysWithData != 2 {
		t.Errorf("a date without a score row: cardio %+v, want acute 120 over 2 data days", c)
	}
}

// Finding 1 of the second review (D321): a workout on D across midnight. The list read ending on D, the one through
// D+1 and the day view must agree on D's load, because each reads the score rows through the day after its last row.
func TestDaysAgreeOnAWorkoutAcrossMidnightWhateverTheEnd(t *testing.T) {
	lr := newLoadRig(t) // UTC
	plain := lr.other()
	lr.flags(nil, []uuid.UUID{lr.user, plain.user})
	start := time.Date(2026, 11, 10, 23, 30, 0, 0, time.UTC) // to 00:30 on Nov 11
	for _, c := range []struct {
		name string
		rig  loadRig
		hr   bool
		want float64
	}{
		// The samples after midnight are in Nov 11's trimp and Nov 11 lists the workout: no rating on top, so D's
		// load is D's trimp (none) alone. Read through D alone, the old count never saw Nov 11 and added 115.1.
		{"two samples after midnight", lr, true, 0},
		// No samples anywhere: no row lists it, so the rating counts on D, in every read.
		{"no samples", plain, false, round1(scoring.RatedWorkoutTRIMP(60, 8, nil))},
	} {
		c.rig.workout(start, 60, "phone", nil, nil, 8)
		if c.hr {
			c.rig.heartRate("watch", everyMinute(start.Add(30*time.Minute), start.Add(time.Hour))...)
		}
		c.rig.score("2026-11-10", "2026-11-11")
		if c.hr && len(c.rig.listed("2026-11-11")) != 1 {
			t.Fatalf("%s: Nov 11 lists %v, want the workout", c.name, c.rig.listed("2026-11-11"))
		}
		toD, toNext, detail := c.rig.cardio("2026-11-10"), c.rig.cardioThrough("2026-11-10", "2026-11-11"), c.rig.detailCardio("2026-11-10")
		if toD != toNext || toD != detail {
			t.Errorf("%s: to=D %+v, to=D+1 %+v, day view %+v: want one answer", c.name, toD, toNext, detail)
		}
		if toD.Acute7D != c.want || toD.DaysWithData != 1 {
			t.Errorf("%s: cardio %+v, want acute %v over 1 data day (the rating)", c.name, toD, c.want)
		}
	}
}

// Finding 2a of the second review (D321): in Asia/Kolkata (+05:30) local midnight is inside a UTC hour. Source a has
// three samples just before it, source b two inside a workout just after it. Nov 11's rollup de-duplicates its own
// samples, integrates b's pair and lists the workout; the old count picked one source per UTC hour across both dates
// (a) and added the rating on top. The load is counted once: the two dates' trimp, no rating.
func TestDaysCompetingSourcesAcrossMidnightCountOnce(t *testing.T) {
	lr := newLoadRig(t)
	lr.exec(`UPDATE users SET tz='Asia/Kolkata' WHERE id=$1`, lr.user)
	lr.flags(nil, []uuid.UUID{lr.user})
	z := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, time.UTC) }
	// 18:32Z–19:02Z is 00:02–00:32 on Nov 11 local.
	id := lr.workout(z(18, 32), 30, "phone", nil, nil, 8)
	lr.heartRate("a", z(18, 20), z(18, 24), z(18, 28))
	lr.heartRate("b", z(18, 35), z(18, 45))
	lr.score("2026-11-10", "2026-11-11")
	if got := lr.listed("2026-11-11"); !slices.Equal(got, []uuid.UUID{id}) {
		t.Fatalf("Nov 11 lists %v, want the workout", got)
	}
	before, after := lr.dayTRIMP("2026-11-10"), lr.dayTRIMP("2026-11-11")
	if before <= 0 || after <= 0 {
		t.Fatalf("trimp %v and %v, want both positive (a's curve on Nov 10, b's pair on Nov 11)", before, after)
	}
	want := round1(before + after)
	if c := lr.cardio("2026-11-11"); c.Acute7D != want || c.DaysWithData != 2 {
		t.Errorf("cardio %+v, want acute %v over 2 data days (not %v more from the rating)", c, want, round1(scoring.RatedWorkoutTRIMP(30, 8, nil)))
	}
}

// Finding 2b of the second review (D321): one sample on each side of midnight and no other heart rate. Neither
// date's curve has a pair, so neither lists the workout and its rating counts, once. The old count saw 2 samples and
// dropped the load.
func TestDaysOneSampleEachSideOfMidnightKeepsTheFallback(t *testing.T) {
	lr := newLoadRig(t) // UTC
	lr.flags(nil, []uuid.UUID{lr.user})
	start := time.Date(2026, 11, 10, 23, 50, 0, 0, time.UTC) // to 00:10 on Nov 11
	lr.workout(start, 20, "phone", nil, nil, 8)
	lr.heartRate("watch", start.Add(5*time.Minute), start.Add(15*time.Minute))
	lr.score("2026-11-10", "2026-11-11")
	if a, b := lr.listed("2026-11-10"), lr.listed("2026-11-11"); len(a)+len(b) != 0 {
		t.Fatalf("lists %v and %v, want none", a, b)
	}
	if a, b := lr.dayTRIMP("2026-11-10"), lr.dayTRIMP("2026-11-11"); a != 0 || b != 0 {
		t.Fatalf("trimp %v and %v, want none (one sample a date)", a, b)
	}
	want := round1(scoring.RatedWorkoutTRIMP(20, 8, nil))
	for _, day := range []string{"2026-11-10", "2026-11-11"} {
		if c := lr.cardio(day); c.Acute7D != want {
			t.Errorf("%s: cardio %+v, want acute %v (the rating, once)", day, c, want)
		}
	}
}

// Finding 3 of the second review (D321): a sample deleted from a two-sample workout. Until the rescore the row keeps
// both the curve in its trimp and the workout in its list, so the stored average-heart-rate load is not added on top
// (the old live count dropped to 1 at once and doubled the load). The rescore moves the load from the curve to the
// average, once.
func TestDaysSampleDeletionNeverDoublesTheLoad(t *testing.T) {
	lr := newLoadRig(t) // UTC
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	avg := 150.0
	id := lr.workout(t0, 60, "watch", &avg, nil, 0)
	lr.heartRate("watch", t0.Add(10*time.Minute), t0.Add(14*time.Minute))
	lr.score("2026-11-10")
	curve := lr.dayTRIMP("2026-11-10")
	if curve <= 0 || !slices.Equal(lr.listed("2026-11-10"), []uuid.UUID{id}) {
		t.Fatalf("scored: trimp %v, list %v, want a curve that lists the workout", curve, lr.listed("2026-11-10"))
	}
	if c := lr.cardio("2026-11-10"); c.Acute7D != round1(curve) {
		t.Errorf("scored: cardio %+v, want acute %v (the curve)", c, round1(curve))
	}

	lr.exec(`DELETE FROM samples WHERE user_id=$1 AND type='heart_rate' AND start_at=$2`, lr.user, t0.Add(14*time.Minute))
	if c := lr.cardio("2026-11-10"); c.Acute7D != round1(curve) {
		t.Errorf("before the rescore: cardio %+v, want acute %v (the curve, not %v)", c, round1(curve), round1(curve+lr.workoutTRIMP(id)))
	}

	lr.score("2026-11-10")
	average := lr.workoutTRIMP(id)
	if lr.dayTRIMP("2026-11-10") != 0 || len(lr.listed("2026-11-10")) != 0 || average <= 0 {
		t.Fatalf("rescored: trimp %v, list %v, average load %v, want no curve and a positive average", lr.dayTRIMP("2026-11-10"), lr.listed("2026-11-10"), average)
	}
	if c := lr.cardio("2026-11-10"); c.Acute7D != round1(average) || c.DaysWithData != 1 {
		t.Errorf("after the rescore: cardio %+v, want acute %v (the average, once) over 1 data day", c, round1(average))
	}
}

// Samples that arrive after a day was scored are not in its stored trimp until the rescore: the row does not list the
// workout yet, so its rating keeps counting, and the rescore swaps it for the curve. The load never dips (D324, D321).
func TestDaysLateSamplesReplaceTheFallbackAtTheRescore(t *testing.T) {
	lr := newLoadRig(t) // UTC
	lr.flags(nil, []uuid.UUID{lr.user})
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	id := lr.workout(t0, 60, "phone", nil, nil, 8)
	lr.score("2026-11-10")
	rated := round1(scoring.RatedWorkoutTRIMP(60, 8, nil))
	if c := lr.cardio("2026-11-10"); c.Acute7D != rated {
		t.Errorf("scored without heart rate: cardio %+v, want acute %v (the rating)", c, rated)
	}
	lr.heartRate("watch", everyMinute(t0, t0.Add(time.Hour))...)
	if c := lr.cardio("2026-11-10"); c.Acute7D != rated {
		t.Errorf("before the rescore: cardio %+v, want acute %v (still the rating)", c, rated)
	}
	lr.score("2026-11-10")
	curve := lr.dayTRIMP("2026-11-10")
	if curve <= 0 || !slices.Equal(lr.listed("2026-11-10"), []uuid.UUID{id}) {
		t.Fatalf("rescored: trimp %v, list %v", curve, lr.listed("2026-11-10"))
	}
	if c := lr.cardio("2026-11-10"); c.Acute7D != round1(curve) {
		t.Errorf("after the rescore: cardio %+v, want acute %v (the curve, no rating)", c, round1(curve))
	}
}

// A row rolled up before 0075 has hr_workouts NULL and says nothing about which curves its trimp holds (D321). With a
// positive trimp it is taken to cover every workout whose window touches its date (no fallback: the load may be short
// until the rescore, never doubled); without one it covers nothing, so a phone-only date keeps its ratings.
func TestDaysRowsBeforeTheListWithholdTheFallbackOnlyOverACurve(t *testing.T) {
	lr := newLoadRig(t) // UTC
	lr.flags(nil, []uuid.UUID{lr.user})
	lr.exec(`INSERT INTO daily_scores (user_id, day, trimp, hr_min) VALUES
		($1, '2026-11-10', 40, 30), ($1, '2026-11-12', NULL, NULL)`, lr.user)
	avg, stored := 150.0, 20.0
	// Nov 10 has a curve: neither the rating nor the average adds.
	lr.workout(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC), 60, "phone", nil, nil, 8)
	lr.workout(time.Date(2026, 11, 10, 15, 0, 0, 0, time.UTC), 60, "watch", &avg, &stored, 0)
	// Nov 12 has none: both add.
	lr.workout(time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC), 60, "phone", nil, nil, 8)
	lr.workout(time.Date(2026, 11, 12, 15, 0, 0, 0, time.UTC), 60, "watch", &avg, &stored, 0)
	want := round1(40 + scoring.RatedWorkoutTRIMP(60, 8, nil) + stored)
	if c := lr.cardio("2026-11-12"); c.Acute7D != want || c.DaysWithData != 2 {
		t.Errorf("cardio %+v, want acute %v (Nov 10's trimp, Nov 12's rating and average) over 2 data days", c, want)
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

// The profile sex is stored but not read for the rated-workout load while no published privacy text names it as a
// Strain input (model.NamesSexInStrain, D310): every sex scores the midpoint under every published consent.
func TestDaysFitnessRPEIgnoresProfileSex(t *testing.T) {
	lr := newLoadRig(t)
	lr.flags(nil, []uuid.UUID{lr.user})
	const day = "2026-11-12"
	lr.exec(`INSERT INTO daily_scores (user_id, day, hr_workouts) VALUES ($1, $2::date, '{}')`, lr.user, day)
	lr.workout(time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC), 60, "phone", nil, nil, 8)
	check := func(consent string) {
		t.Helper()
		for _, sex := range []*string{nil, ptr("male"), ptr("female"), ptr("unspecified")} {
			lr.exec(`UPDATE users SET sex=$2 WHERE id=$1`, lr.user, sex)
			name := "unset"
			if sex != nil {
				name = *sex
			}
			if got := lr.cardio(day).Acute7D; got != 123.1 {
				t.Errorf("%s, sex %s: Fitness rating load = %.1f, want the midpoint 123.1", consent, name, got)
			}
		}
	}
	// The rig's consent (the nutrition policy) and the published versions before and after profile body data:
	// the sex is not read (D310).
	check("rig consent")
	for _, version := range []string{"2026-10-26", "2026-11-28", "2026-12-01"} {
		if err := lr.st.GrantConsent(context.Background(), lr.user, version, nil); err != nil {
			t.Fatal(err)
		}
		check("consent " + version)
	}
}
