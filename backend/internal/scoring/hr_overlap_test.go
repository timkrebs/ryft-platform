package scoring

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// RFT-186 F3: each minute of a workout counts once in the training load, from the date's curve where it credits the
// minute, else from the workout's average heart rate. The curve credits each usable interval (heartRateInterval) from
// its point for at most maxSampleGap (curveSpans, as Strain integrates), also across a workout's start or end. A
// workout with its own curve (a usable interval with both points inside its window, ownCurve) stores that curve and is
// listed (HRCoveredWorkouts), so the api does not add it: the day's trimp holds it. Every other workout stores its
// average over only the part of its window no span credits and is not listed, so the api adds it (cmd/api/days.go,
// unchanged). Before the fix such a workout stored its average over the whole duration, which repeated the part a
// span crossing its boundary had put into the day's trimp.
//
// Rest 60, max 190 (reserve 130). 150 bpm: reserve 69.2 %, 1.17110 TRIMP a minute, weight 2; 130 bpm: 53.8 %, 0.51512
// a minute, weight 1.

const (
	overlapRHR   = 60.0
	overlapMaxHR = 190.0
)

func bpmAt(at time.Time, bpm float64) model.Sample {
	return model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: bpm, Unit: "count/min", Source: "watch"}
}

func perMinute(bpm float64) float64 {
	return trimpPerMinute(clamp((bpm-overlapRHR)/(overlapMaxHR-overlapRHR), 0, 1))
}

func overlapAt(h, m int) time.Time { return time.Date(2026, 10, 14, h, m, 0, 0, time.UTC) }

// The review's samples: a workout 18:00–18:10 with an average of 130, heart rate at 18:00 (0, a missing reading),
// 18:07 (150) and 18:12 (140, the date's last point).
func reviewCase() (model.Workout, []model.Sample) {
	avg := 130.0
	w := model.Workout{ID: uuid.New(), Activity: "running", Start: overlapAt(18, 0), End: overlapAt(18, 10), AvgHR: &avg, Source: "watch"}
	return w, []model.Sample{bpmAt(overlapAt(18, 0), 0), bpmAt(overlapAt(18, 7), 150), bpmAt(overlapAt(18, 12), 140)}
}

// dateCardio is one date's cardio TRIMP as the api's withTrainingLoad composes it (cmd/api/days.go): the row's trimp
// (the date's Strain), plus the stored load of each workout no row lists (HRCoverage.Covers), from what the scoring
// pass stores (HRCoveredWorkouts, workoutLoad).
func dateCardio(samples []model.Sample, workouts []model.Workout) (cardio float64, listed []uuid.UUID, rows []StrainResult) {
	hr := collapseHeartRate(DedupSources(samples))
	day := Strain(hrPoints(hr), overlapRHR, overlapMaxHR)
	listed = HRCoveredWorkouts(hr, workouts)
	cov := NewHRCoverage([]HRCoverageDay{{Day: "2026-10-14", TRIMP: day.TRIMP, Listed: true, Workouts: listed}})
	cardio = day.TRIMP
	for _, w := range workouts {
		row := workoutLoad(w, samples, overlapRHR, overlapMaxHR, time.UTC)
		rows = append(rows, row)
		if !cov.Covers(w, time.UTC) {
			cardio += row.TRIMP
		}
	}
	return cardio, listed, rows
}

// TestTrainingLoadCountsTheReviewCaseOnce: the review's day.
//
//   - 18:00–18:07, the zero reading: the day's trimp holds nothing for it (no usable interval); the workout's average
//     stands in for it: 7 × 0.51512 = 3.606, the workout row's whole load (trimp 3.606, strain 0.9).
//   - 18:07–18:10: once, as the first 3 of the 5 minutes the day's trimp credits from the 18:07 point (18:07–18:12 at
//     150 bpm, 5 × 1.17110 = 5.856).
//
// The workout is not listed (no curve of its own), so the api adds its row: 5.856 + 3.606 = 9.461, acute 9.5. Before
// the fix the row was the average over all 10 minutes (5.151): 11.007, acute 11.0, 18:07–18:10 counted twice.
func TestTrainingLoadCountsTheReviewCaseOnce(t *testing.T) {
	w, samples := reviewCase()
	cardio, listed, rows := dateCardio(samples, []model.Workout{w})
	if len(listed) != 0 {
		t.Errorf("listed %v: the workout has no curve of its own", listed)
	}
	if want := 5*perMinute(150) + 7*perMinute(130); math.Abs(cardio-want) > 1e-9 {
		t.Errorf("cardio trimp %v, want %v: 18:07–18:12 from the curve, 18:00–18:07 from the average", cardio, want)
	}
	load := TrainingLoadOn("2026-10-14", map[string]TrainingLoadDay{"2026-10-14": {CardioTRIMP: cardio, HasHR: true}}, "")
	if load.Cardio.Acute7D != 9.5 {
		t.Errorf("acute load %v, want 9.5", load.Cardio.Acute7D)
	}
	if want := 7 * perMinute(130); math.Abs(rows[0].TRIMP-want) > 1e-9 || rows[0].Minutes != 7 || rows[0].Score != 0.9 {
		t.Errorf("workout row: trimp %v over %v min, strain %v; want %v over 7, 0.9", rows[0].TRIMP, rows[0].Minutes, rows[0].Score, want)
	}
}

// TestTrainingLoadCountsEachMinuteOnce: the date's cardio TRIMP, the list and the workout row, case by case.
func TestTrainingLoadCountsEachMinuteOnce(t *testing.T) {
	avg := 130.0
	short, _ := reviewCase()
	half := model.Workout{ID: uuid.New(), Start: overlapAt(18, 0), End: overlapAt(18, 30), AvgHR: &avg}
	hour := model.Workout{ID: uuid.New(), Start: overlapAt(18, 0), End: overlapAt(19, 0), AvgHR: &avg}
	noAvg := half
	noAvg.AvgHR = nil
	for _, c := range []struct {
		name        string
		w           model.Workout
		samples     []model.Sample
		listed      bool
		cardio, row float64
		before      float64 // the date's cardio before the fix
	}{
		// 17:58 credits 17:58–18:03 into the day: the row is the average for 18:03–18:30.
		{"a span crossing the start", half, []model.Sample{bpmAt(overlapAt(17, 58), 150), bpmAt(overlapAt(18, 40), 150)}, false,
			5*perMinute(150) + 27*perMinute(130), 27 * perMinute(130), 5*perMinute(150) + 30*perMinute(130)},
		// One sample inside, the date's next hours later: the day credits 18:30–18:35, the row the other 55 minutes.
		{"a point inside, its next far after the end", hour, []model.Sample{bpmAt(overlapAt(18, 30), 150), bpmAt(overlapAt(23, 30), 90)}, false,
			5*perMinute(150) + 55*perMinute(130), 55 * perMinute(130), 5*perMinute(150) + 60*perMinute(130)},
		// Zero readings are no curve: the average for the whole duration, as before.
		{"zero readings", half, []model.Sample{bpmAt(overlapAt(18, 0), 0), bpmAt(overlapAt(18, 12), 0), bpmAt(overlapAt(18, 31), 0)}, false,
			30 * perMinute(130), 30 * perMinute(130), 30 * perMinute(130)},
		// A zero, then the date's last point after the end: nothing credited inside, the whole average.
		{"a zero, then a point after the end", short, []model.Sample{bpmAt(overlapAt(18, 0), 0), bpmAt(overlapAt(18, 12), 150)}, false,
			10 * perMinute(130), 10 * perMinute(130), 10 * perMinute(130)},
		// Its own curve after an uncovered head (18:00–18:05): listed, the row is the curve, the head is not filled
		// (D9, unchanged).
		{"its own curve after an uncovered head", half, []model.Sample{bpmAt(overlapAt(18, 5), 150), bpmAt(overlapAt(18, 6), 150)}, true,
			perMinute(150), perMinute(150), perMinute(150)},
		// Without an average the row stays zero; the day's span is the only load, as before.
		{"a span crossing the start, no average", noAvg, []model.Sample{bpmAt(overlapAt(17, 58), 150), bpmAt(overlapAt(18, 40), 150)}, false,
			5 * perMinute(150), 0, 5 * perMinute(150)},
	} {
		cardio, listed, rows := dateCardio(c.samples, []model.Workout{c.w})
		if len(listed) == 1 != c.listed || math.Abs(cardio-c.cardio) > 1e-9 || math.Abs(rows[0].TRIMP-c.row) > 1e-9 {
			t.Errorf("%s: listed %t, cardio %v, row %v; want %t, %v, %v (before the fix: cardio %v)",
				c.name, len(listed) == 1, cardio, rows[0].TRIMP, c.listed, c.cardio, c.row, c.before)
		}
	}
}

// TestHRCoveredWorkoutsOwnCurveOnly: only a workout whose own curve the date holds is listed; one the curve reaches
// across its boundary is not (its row is the average for the rest, which the training load must add).
func TestHRCoveredWorkoutsOwnCurveOnly(t *testing.T) {
	w, review := reviewCase()
	for _, c := range []struct {
		name    string
		samples []model.Sample
		listed  bool
	}{
		{"the review's: a span crossing the end", review, false},
		{"a span crossing the start", []model.Sample{bpmAt(overlapAt(17, 58), 150), bpmAt(overlapAt(18, 30), 150)}, false},
		{"zero readings", []model.Sample{bpmAt(overlapAt(18, 0), 0), bpmAt(overlapAt(18, 5), 0), bpmAt(overlapAt(18, 10), 0)}, false},
		{"its own interval after an uncovered head", []model.Sample{bpmAt(overlapAt(18, 5), 150), bpmAt(overlapAt(18, 6), 150)}, true},
		{"two points at one instant", []model.Sample{bpmAt(overlapAt(18, 5), 150), bpmAt(overlapAt(18, 5), 150)}, false},
	} {
		got := HRCoveredWorkouts(collapseHeartRate(c.samples), []model.Workout{w})
		if want := []uuid.UUID{}; c.listed && !slices.Equal(got, []uuid.UUID{w.ID}) || !c.listed && !slices.Equal(got, want) {
			t.Errorf("%s: %v, want listed %t", c.name, got, c.listed)
		}
	}
}

// TestCurveSpansPerDate: an interval from one local date to the next is in neither date's trimp, so it does not
// reduce a workout's average. A run 23:58–00:30 (Berlin) without its own curve: 23:55 has no later point on its
// date, 00:10's next is 03:00: only 00:10–00:15 is credited, the row is the average for 27 minutes.
func TestCurveSpansPerDate(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, berlin) }
	avg := 130.0
	w := model.Workout{ID: uuid.New(), Start: at(10, 23, 58), End: at(11, 0, 30), AvgHR: &avg}
	samples := []model.Sample{bpmAt(at(10, 23, 55), 150), bpmAt(at(11, 0, 10), 150), bpmAt(at(11, 3, 0), 90)}
	got := workoutLoad(w, samples, overlapRHR, overlapMaxHR, berlin)
	if want := 27 * perMinute(130); math.Abs(got.TRIMP-want) > 1e-9 {
		t.Errorf("row %v over %v min, want %v over 27", got.TRIMP, got.Minutes, want)
	}
}

// TestHeartZoneAverageForUncoveredTime: the heart-zone minutes split the same way. The review's day: the curve
// 18:07–18:12 at weight 2 (10) and the average (weight 1) for 18:00–18:07, the part of the window the curve does not
// credit (7): 17. Before the fix the average took the whole window (10) and the curve only 18:10–18:12 (4): 14.
func TestHeartZoneAverageForUncoveredTime(t *testing.T) {
	w, samples := reviewCase()
	day := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	zones, awake, measured := heartZoneMinutes(hrPoints(collapseHeartRate(samples)), []model.Workout{w}, overlapRHR, overlapMaxHR,
		day, day.AddDate(0, 0, 1), SleepTotals{})
	if zones != 17 || awake != 5 || !measured {
		t.Errorf("zones %d, awake %d, measured %t; want 17, 5, true", zones, awake, measured)
	}
}

// TestEngineWorkoutAverageForUncoveredTime stores the "point inside, its next far after the end" case through the
// Engine: a run 18:00–19:00 (UTC) with an average of 150, heart rate at 18:30 and 23:30 only, resting HR 55. The
// date's trimp credits 18:30–18:35; the run is not listed and stores its average for the other 55 minutes, which
// needs the 23:30 point beyond its sample window (workoutSamples). Opt-in like every engine test
// (RYFT_TEST_POSTGRES_URL).
func TestEngineWorkoutAverageForUncoveredTime(t *testing.T) {
	st, engine, user := engineStore(t) // UTC
	ctx := context.Background()
	z := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, time.UTC) }
	avg := 150.0
	w := model.Workout{ID: uuid.New(), Activity: "running", Start: z(18, 0), End: z(19, 0), Source: "watch", AvgHR: &avg}
	if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{w}); err != nil {
		t.Fatal(err)
	}
	rest := model.Sample{Type: model.SampleRestingHR, Start: z(8, 0), End: z(8, 0), Value: 55, Unit: "count/min", Source: "watch"}
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{hrAt("watch", z(18, 30)), hrAt("watch", z(23, 30)), rest}); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, "2026-11-10"); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	want := math.Round(LoadFromAverage(avg, 55, float64(u.MaxHR), 55*time.Minute).TRIMP*10) / 10 // as SetWorkoutLoad stores it
	got, err := st.Workout(ctx, user, w.ID)
	if err != nil || got.TRIMP == nil || *got.TRIMP != want {
		t.Errorf("stored trimp %v (%v), want %v: the average for the 55 minutes the day's curve does not credit", got.TRIMP, err, want)
	}
	rows, err := st.TrainingLoadDays(ctx, user, "2026-11-10", "2026-11-10")
	if err != nil || len(rows) != 1 || len(rows[0].HRWorkouts) != 0 {
		t.Fatalf("rows %+v (%v): want one row that lists nothing", rows, err)
	}
	if day := Strain([]HRPoint{{z(18, 30), 150}, {z(23, 30), 150}}, 55, float64(u.MaxHR)).TRIMP; math.Abs(rows[0].TRIMP-day) > 1e-6 {
		t.Errorf("day trimp %v, want %v (18:30–18:35)", rows[0].TRIMP, day)
	}
}
