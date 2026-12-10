package scoring

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/store"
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
		zones, awake, _ := heartZoneMinutes(points, tc.workouts, 52, 190, dayStart, dayEnd, tc.sleep)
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
	st.ScoringNow = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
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

	// On the still-unpopulated day 401 the same inputs may only retain an existing measurement.
	inWindow := st.ScoringNow
	st.ScoringNow = func() time.Time { return s.at(day+" 12:00").AddDate(0, 0, 401) }
	old, err := engine.scoreSteps(ctx, user, day)
	if err != nil {
		t.Fatal(err)
	}
	oldRow := scoreRow(old)
	_, zonesComputed := oldRow.Details["heart_zone_minutes"]
	_, awakeComputed := oldRow.Details["hr_minutes_awake"]
	if oldRow.HeartZoneKeep == nil || oldRow.HeartZoneKeep.ID != row.HeartZoneGrant.ID ||
		oldRow.HeartZoneGrant != nil || old.strain.hasHeartRate || zonesComputed || awakeComputed {
		t.Fatal("day 401 should carry only the retention grant")
	}
	st.ScoringNow = inWindow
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

func TestEngineAgeInputDetails(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := t.Context()
	policy := "2026-12-01"
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{MaxHR: ptrTo(190), BirthYear: ptrTo(1990)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	s := &stepSeed{t: t, st: st, user: user, loc: time.UTC}
	s.samples(model.SampleSteps, "count", 8000, "2026-11-29 12:00")
	s.samples(model.SampleRestingHR, "count/min", 70, "2026-11-28 09:00")
	s.samples(model.SampleRestingHR, "count/min", 62, "2026-11-30 09:00")
	seg := model.SleepSegment{Start: s.at("2026-11-29 00:30"), End: s.at("2026-11-29 07:00"), Stage: model.SleepInBed, Source: "watch"}
	if _, err := st.UpsertSleep(ctx, user, []model.SleepSegment{seg}); err != nil {
		t.Fatal(err)
	}
	s.sleep("2026-11-30 00:30", "2026-11-30 07:00")

	for _, day := range []string{"2026-11-29", "2026-11-30"} {
		if err := engine.ComputeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
	}
	rows := scoresByDay(t, st, user, "2026-11-29", "2026-11-30")
	carry, own := rows["2026-11-29"], rows["2026-11-30"]
	if carry.Steps == nil || *carry.Steps != 8000 {
		t.Fatal("steps were lost")
	}
	for _, key := range []string{"heart_zone_minutes", "hr_minutes_awake"} {
		if _, ok := carry.Details[key]; ok {
			t.Errorf("%s present on a granted day without heart rate", key)
		}
	}
	if carry.RHR == nil || *carry.RHR != 70 || carry.Details["rhr_carried"] != true {
		t.Error("did not preserve and mark the previous day's resting heart rate")
	}
	if carry.SleepActualMin == nil || *carry.SleepActualMin != 351 || carry.Details["sleep_in_bed_only"] != true {
		t.Error("did not preserve and mark the in-bed-only sleep estimate")
	}
	if own.RHR == nil || *own.RHR != 62 || own.SleepActualMin == nil || *own.SleepActualMin != 390 {
		t.Fatal("the day's own readings were lost")
	}
	for _, key := range []string{"rhr_carried", "sleep_in_bed_only", "sleep_in_bed_union_min"} {
		if _, ok := own.Details[key]; ok {
			t.Errorf("%s present on a day with its own resting heart rate and measured sleep", key)
		}
	}
	if got := carry.Details["sleep_in_bed_union_min"]; got != float64(390) {
		t.Errorf("sleep_in_bed_union_min = %v, want 390 for one in-bed record", got)
	}
}

// TestEngineAgeInBedUnion scores an in-bed-only night of two overlapping records from one source, 23:00–05:00 and
// 00:00–06:00 (review A2), and reads it back the way GET /v1/age does. The sleep columns keep the sum (in_bed_min 720,
// asleep 0.9 × 720 = 648: the other scores stay the same); details carry the union, 23:00–06:00 = 420, and RYFT Age's
// night is those 420 minutes, not 720. The last check needs the store to read sleep_in_bed_union_min (D339).
func TestEngineAgeInBedUnion(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := t.Context()
	const policy = "test-ryft-age"
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{MaxHR: ptrTo(190), BirthYear: ptrTo(1990)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	s := &stepSeed{t: t, st: st, user: user, loc: time.UTC}
	s.samples(model.SampleSteps, "count", 8000, "2026-11-29 12:00")
	if _, err := st.UpsertSleep(ctx, user, []model.SleepSegment{
		{Start: s.at("2026-11-28 23:00"), End: s.at("2026-11-29 05:00"), Stage: model.SleepInBed, Source: "watch"},
		{Start: s.at("2026-11-29 00:00"), End: s.at("2026-11-29 06:00"), Stage: model.SleepInBed, Source: "watch"},
	}); err != nil {
		t.Fatal(err)
	}
	const day = "2026-11-29" // a Sunday: the week it closes is the read's last
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	row := scoresByDay(t, st, user, day, day)[day]
	stages, _ := row.Details["sleep_stages"].(map[string]any)
	if stages["inbed"] != float64(720) || row.SleepActualMin == nil || *row.SleepActualMin != 648 {
		t.Fatalf("in bed %v, asleep %v; want the sums 720 and 648 unchanged", stages["inbed"], row.SleepActualMin)
	}
	if row.Details["sleep_in_bed_only"] != true || row.Details["sleep_in_bed_union_min"] != float64(420) {
		t.Fatalf("details in-bed-only %v, union %v; want true and 420", row.Details["sleep_in_bed_only"], row.Details["sleep_in_bed_union_min"])
	}

	always := func(string) bool { return true }
	snapshot, err := st.ReadRyftAge(ctx, store.AgeRead{
		User: user, BirthYear: 1990, End: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), Location: time.UTC,
		NamesAge: always, NamesProfileBody: always,
		HasZoneModel: func(version string) bool { return ModelAtLeast(version, ryftage.FirstZoneModel) },
	})
	if err != nil {
		t.Fatal(err)
	}
	night := snapshot.Days[day].Night
	if night == nil || !night.InBedOnly || night.Minutes != 420 {
		t.Fatalf("RYFT Age night %+v, want 420 in-bed-only minutes (the union, not the 720-minute sum)", night)
	}
}
