package scoring

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The D334 wiring in the strain step (compute_steps.go: the night from loadNight, the workouts from
// visibleOverlappingWorkouts with its 48-h lookback and this pass's hidden duplicates, the resting HR and max HR
// computeDay hands Strain), pinned on one day, review I-A2. 2026-11-29 in UTC, resting HR 52, max HR 190 (reserve 138):
//
//   - a measured night 01:30–08:00, one 55-bpm sample a minute (reserve 2 %): no zone credit, and not awake;
//   - an awake hour 09:00–10:00 at 70 bpm (13 %): the last sample ends the curve, so 59 awake minutes, none in a zone;
//   - a run from the day before, 23:20–00:40, average 160 (reserve 78 %, weight 2) and no samples of its own on
//     this date: its 40 minutes after midnight count twice, 80;
//   - a run 18:00–19:00, average 130 (57 %, weight 1): 60;
//   - its copy from another source, "other", 18:00–19:10, average 160: hidden behind the run (a specific activity
//     outranks "other", workoutdup.CrossSourceDuplicates), so it adds nothing. Counted, it would add 120 + 20.
//
// heart_zone_minutes = 80 + 60 = 140, hr_minutes_awake = 59.
const (
	wiringZones = 140
	wiringAwake = 59
)

// TestHeartZoneOverlappingWorkouts is the wiring above without the store: overlappingWorkouts (the day's visible
// workouts and the earlier ones that end after midnight) into heartZoneMinutes with the night, and what each part
// moves when it is left out.
func TestHeartZoneOverlappingWorkouts(t *testing.T) {
	dayStart := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	at := func(h, m int) time.Time {
		return dayStart.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
	}
	avg := func(v float64) *float64 { return &v }
	run := model.Workout{ID: uuid.New(), Activity: "running", Start: at(18, 0), End: at(19, 0), AvgHR: avg(130), Source: "watch"}
	copyOf := model.Workout{ID: uuid.New(), Activity: "other", Start: at(18, 0), End: at(19, 10), AvgHR: avg(160), Source: "strap"}
	crossing := model.Workout{ID: uuid.New(), Activity: "running", Start: at(0, -40), End: at(0, 40), AvgHR: avg(160), Source: "watch"}
	evening := model.Workout{ID: uuid.New(), Activity: "running", Start: at(-4, 0), End: at(-3, 0), AvgHR: avg(160), Source: "watch"}
	toMidnight := model.Workout{ID: uuid.New(), Activity: "running", Start: at(-1, 0), End: dayStart, AvgHR: avg(160), Source: "watch"}
	day := strainDay{workouts: []model.Workout{run, copyOf}, dups: map[uuid.UUID]uuid.UUID{copyOf.ID: run.ID}}

	workouts := overlappingWorkouts(day, []model.Workout{evening, toMidnight, crossing}, dayStart)
	if len(workouts) != 2 || workouts[0].ID != run.ID || workouts[1].ID != crossing.ID {
		t.Fatalf("want the visible run and the crossing run only, got %+v", workouts)
	}

	var points []HRPoint
	for m := at(1, 30); m.Before(at(8, 0)); m = m.Add(time.Minute) {
		points = append(points, HRPoint{T: m, BPM: 55})
	}
	for m := at(9, 0); m.Before(at(10, 0)); m = m.Add(time.Minute) {
		points = append(points, HRPoint{T: m, BPM: 70})
	}
	night := SleepTotals{Start: at(1, 30), End: at(8, 0)}
	for _, tc := range []struct {
		name         string
		workouts     []model.Workout
		sleep        SleepTotals
		zones, awake int
	}{
		{"as wired", workouts, night, wiringZones, wiringAwake},
		// The hidden copy counted: its weight 2 over 18:00–19:10 replaces the run's weight 1, 140 + 60 + 20.
		{"hidden copy counted", []model.Workout{run, copyOf, crossing}, night, 220, wiringAwake},
		// Without the lookback the run from the day before is lost: the run alone.
		{"no lookback", visibleDayWorkouts(day), night, 60, wiringAwake},
		// Without the night: 389 one-minute steps, the 07:59 step capped at 5 (maxSampleGap), and the 59.
		{"no night", workouts, SleepTotals{}, wiringZones, 453},
	} {
		zones, awake := heartZoneMinutes(points, tc.workouts, 52, 190, dayStart, dayEnd, tc.sleep)
		if zones != tc.zones || awake != tc.awake {
			t.Errorf("%s: got %d/%d, want %d/%d", tc.name, zones, awake, tc.zones, tc.awake)
		}
	}
}

// TestEngineHeartZoneWiring stores the day above and scores it under a grant that names RYFT Age (scoring's
// namesRyftAge injected) for an account born in 1990. The row scoring hands the store carries the two keys with the
// grant; the stored row does not, because the store checks the version against its own list (store.namesRyftAge,
// which a scoring test cannot inject and which names no version yet; its admission is pinned by
// store.TestHeartZoneDetailsRequireTheSameNamingGrant). Opt-in like every engine test (RYFT_TEST_POSTGRES_URL).
func TestEngineHeartZoneWiring(t *testing.T) {
	const version = "test-ryft-age" // never a published policy version
	saved := namesRyftAge
	t.Cleanup(func() { namesRyftAge = saved })
	namesRyftAge = func(v string) bool { return v == version }

	st, engine, user := engineStore(t)
	ctx := context.Background()
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{MaxHR: ptrTo(190), BirthYear: ptrTo(1990)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, version, nil); err != nil {
		t.Fatal(err)
	}
	s := &stepSeed{t: t, st: st, user: user, loc: time.UTC}
	s.sleep("2026-11-29 01:30", "2026-11-29 08:00")
	s.heartRate(55, "2026-11-29 01:30", "2026-11-29 08:00")
	s.heartRate(70, "2026-11-29 09:00", "2026-11-29 10:00")
	s.samples(model.SampleRestingHR, "count/min", 52, "2026-11-29 09:00")
	s.workoutAvg("running", 160, "2026-11-28 23:20", "2026-11-29 00:40")
	s.workoutAvg("running", 130, "2026-11-29 18:00", "2026-11-29 19:00")
	run := s.workout
	copyAvg := 160.0
	copyOf := model.Workout{ID: uuid.New(), Activity: "other", Start: s.at("2026-11-29 18:00"), End: s.at("2026-11-29 19:10"),
		AvgHR: &copyAvg, Source: "strap"}
	if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{copyOf}); err != nil {
		t.Fatal(err)
	}

	const day = "2026-11-29"
	p, err := engine.scoreSteps(ctx, user, day)
	if err != nil {
		t.Fatal(err)
	}
	if p.strain.dups[copyOf.ID] != run || p.night.rhr == nil || *p.night.rhr != 52 || !p.night.sleep.Start.Equal(s.at(day+" 01:30")) {
		t.Fatalf("inputs: dups %v, resting HR %v, night from %v", p.strain.dups, p.night.rhr, p.night.sleep.Start)
	}
	row := scoreRow(p)
	if row.HeartZoneGrant == nil || row.HeartZoneGrant.PolicyVersion != version {
		t.Fatalf("the row carries grant %+v, want the %s consent", row.HeartZoneGrant, version)
	}
	if z, a := row.Details["heart_zone_minutes"], row.Details["hr_minutes_awake"]; z != wiringZones || a != wiringAwake {
		t.Errorf("details heart_zone_minutes %v, hr_minutes_awake %v; want %d, %d", z, a, wiringZones, wiringAwake)
	}
	if n := row.Details["workouts"]; n != 1 {
		t.Errorf("details workouts %v, want 1 (the copy hidden)", n)
	}

	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	stored := scoresByDay(t, st, user, day, day)[day]
	_, zone := stored.Details["heart_zone_minutes"]
	_, awake := stored.Details["hr_minutes_awake"]
	if zone || awake || workoutsDetail(t, stored) != 1 || stored.Details["hr_minutes"] == nil {
		t.Fatalf("stored details %v: want both keys dropped by the store's own list, the rest kept", stored.Details)
	}
}
