package scoring

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestHeartZoneMinutes(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return day.Add(time.Duration(min) * time.Minute) }
	points := func(first, last, step int, bpm float64) []HRPoint {
		var out []HRPoint
		for i := first; i <= last; i += step {
			out = append(out, HRPoint{T: at(i), BPM: bpm})
		}
		return out
	}
	mixed := points(0, 60, 1, 118.5)
	for i := 30; i < len(mixed); i++ {
		mixed[i].BPM = 144.5
	}
	sparse := points(420, 1320, 15, 86)
	sparse[20].BPM, sparse[21].BPM = 118.5, 118.5
	night := SleepTotals{Start: at(-60), End: at(420)}
	nightOnly := append(points(0, 420, 5, 60), points(1380, 1435, 5, 60)...)
	avg, vigorous := 125.0, 144.5
	workout := model.Workout{Start: at(600), End: at(630), AvgHR: &avg, ID: uuid.New()}
	cross := model.Workout{Start: at(-40), End: at(40), AvgHR: &vigorous}
	crossLater := model.Workout{Start: at(1400), End: at(1480), AvgHR: &vigorous}
	overlap := model.Workout{Start: at(620), End: at(640), AvgHR: &vigorous, ID: uuid.New()}
	for _, tc := range []struct {
		name         string
		points       []HRPoint
		sleep        SleepTotals
		workouts     []model.Workout
		maxHR        float64
		zones, awake int
		noHeartRate  bool
	}{
		{name: "45%", points: points(0, 60, 1, 118.5), zones: 60, awake: 60},
		{name: "55%", points: points(0, 60, 1, 131.5), zones: 60, awake: 60},
		{name: "65%", points: points(0, 60, 1, 144.5), zones: 120, awake: 60},
		{name: "mixed", points: mixed, zones: 90, awake: 60},
		{name: "40%", points: points(0, 1, 1, 112), zones: 1, awake: 1},
		{name: "60%", points: points(0, 1, 1, 138), zones: 2, awake: 1},
		{name: "39.2%", points: points(0, 1, 1, 111), awake: 1},
		{name: "30 seconds", points: []HRPoint{{day, 118.5}, {day.Add(30 * time.Second), 118.5}}, zones: 1, awake: 1},
		{name: "20 seconds", points: []HRPoint{{day, 118.5}, {day.Add(20 * time.Second), 118.5}}},
		{name: "gap cap", points: points(720, 732, 12, 144.5), zones: 10, awake: 5},
		{name: "no reserve", points: points(720, 732, 12, 144.5), maxHR: 60, awake: 5},
		{name: "sparse", points: sparse, sleep: night, zones: 10, awake: 300},
		{name: "sparser", points: sparse[1:], sleep: night, zones: 10, awake: 295},
		{name: "night only", points: nightOnly, sleep: night, awake: 60},
		{name: "sampled before midnight", points: points(1400, 1439, 1, 151), zones: 78, awake: 39},
		{name: "sampled after midnight", points: points(0, 40, 1, 151), zones: 80, awake: 40},
		{name: "average before midnight", workouts: []model.Workout{crossLater}, zones: 80},
		{name: "average after midnight", workouts: []model.Workout{cross}, zones: 80},
		{name: "average replaces curve", points: append(points(610, 610, 1, 151), points(660, 660, 1, 151)...), workouts: []model.Workout{workout}, zones: 30, awake: 5},
		{name: "covered workout", points: points(600, 630, 1, 151), workouts: []model.Workout{workout}, zones: 60, awake: 30},
		{name: "overlap uses higher weight", workouts: []model.Workout{workout, overlap}, zones: 60},
		{name: "no samples or workouts", noHeartRate: true},
		{name: "one sample", points: points(0, 0, 1, 150), noHeartRate: true},
		{name: "zero duration", points: []HRPoint{{day, 150}, {day, 150}}, noHeartRate: true},
		{name: "zero weight average", workouts: []model.Workout{{Start: at(10), End: at(15), AvgHR: ptrTo(90.0)}}},
		{name: "average without reserve", workouts: []model.Workout{workout}, maxHR: 60, noHeartRate: true},
		// D334 step 3: a workout with neither samples nor avg_hr (a logged strength session) earns nothing.
		{name: "no samples and no average", workouts: []model.Workout{{Start: at(600), End: at(660), ID: uuid.New()}}, noHeartRate: true},
		// maxHR ≤ rhr: no reserve, so neither the curve nor an average credits anything; the awake minutes count.
		{name: "no reserve with an average", points: points(720, 732, 12, 144.5), workouts: []model.Workout{workout}, maxHR: 60, awake: 5},
		// A workout of another date that ends at this midnight does not overlap the day.
		{name: "average ending at midnight", workouts: []model.Workout{{Start: at(-30), End: at(0), AvgHR: &vigorous}}, noHeartRate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maxHR := tc.maxHR
			if maxHR == 0 {
				maxHR = 190
			}
			zones, awake, hasHeartRate := heartZoneMinutes(tc.points, tc.workouts, 60, maxHR, day, at(1440), tc.sleep)
			if zones != tc.zones || awake != tc.awake || hasHeartRate == tc.noHeartRate {
				t.Errorf("got %d/%d, heart rate %t; want %d/%d, heart rate %t",
					zones, awake, hasHeartRate, tc.zones, tc.awake, !tc.noHeartRate)
			}
		})
	}
}

// TestHeartZoneMissingIsNotMeasured pins D339's choke point in heartZoneMinutes (review A1, A4): a sample interval
// counts (zones, awake time, hasHeartRate) only when its first point has BPM > 0 and the next point is later; a
// workout average only when AvgHR > 0. A 0 is a missing reading (an omitted value decodes as 0), not a measured low
// heart rate: stored as heart_zone_minutes 0 it would halve RYFT Age's weekly mean (six real 60-minute days and six
// such days give 210 min/week instead of 420). Valid readings below the 40 % threshold are a measured 0 and keep
// hasHeartRate. Rest 60, max 190 (reserve 130); 144.5 bpm is 65 % (weight 2), 80 bpm is 15 % (weight 0).
func TestHeartZoneMissingIsNotMeasured(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return day.Add(time.Duration(min) * time.Minute) }
	points := func(first, last int, bpm float64) []HRPoint {
		var out []HRPoint
		for i := first; i <= last; i++ {
			out = append(out, HRPoint{T: at(i), BPM: bpm})
		}
		return out
	}
	zero, vigorous := 0.0, 144.5
	noAverage := model.Workout{ID: uuid.New(), Start: at(600), End: at(660), AvgHR: &zero}
	// A4: 30 vigorous minutes 10:00–10:30 count twice, 60.
	run := model.Workout{ID: uuid.New(), Start: at(600), End: at(630), AvgHR: &vigorous}
	gap := points(0, 60, 144.5)
	gap[30].BPM = 0 // the interval 00:30–00:31 is missing: 59 minutes at weight 2
	for _, tc := range []struct {
		name         string
		points       []HRPoint
		workouts     []model.Workout
		zones, awake int
		heartRate    bool
	}{
		{name: "zero samples", points: points(0, 60, 0)},
		{name: "zero average", workouts: []model.Workout{noAverage}},
		{name: "zero samples and a zero average", points: points(600, 660, 0), workouts: []model.Workout{noAverage}},
		// Missing ≠ measured low: an hour at 15 % HRR is a measured 0.
		{name: "valid readings below the zones", points: points(0, 60, 80), awake: 60, heartRate: true},
		{name: "valid average below the zones", workouts: []model.Workout{{Start: at(600), End: at(660), AvgHR: ptrTo(80.0)}}, heartRate: true},
		{name: "a missing interval in a sampled hour", points: gap, zones: 118, awake: 59, heartRate: true},
		// Zero samples inside a workout are no coverage: its average counts.
		{name: "zero samples do not hide the average", points: points(600, 630, 0), workouts: []model.Workout{run}, zones: 60, heartRate: true},
		// A4: two samples at one instant are no interval, so they do not hide the average either.
		{name: "equal-timestamp samples keep the average", points: []HRPoint{{at(610), 150}, {at(610), 150}}, workouts: []model.Workout{run}, zones: 60, heartRate: true},
		// A valid interval later in the workout is coverage even after a zero-length pair at its start.
		{name: "a later valid interval covers the workout", points: []HRPoint{{at(605), 150}, {at(605), 150}, {at(610), 150}, {at(611), 150}},
			workouts: []model.Workout{run}, zones: 12, awake: 6, heartRate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zones, awake, hasHeartRate := heartZoneMinutes(tc.points, tc.workouts, 60, 190, day, at(1440), SleepTotals{})
			if zones != tc.zones || awake != tc.awake || hasHeartRate != tc.heartRate {
				t.Errorf("got %d/%d, heart rate %t; want %d/%d, heart rate %t", zones, awake, hasHeartRate, tc.zones, tc.awake, tc.heartRate)
			}
		})
	}
}

func TestHeartZoneWorkoutEdges(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return day.Add(time.Duration(min) * time.Minute) }
	high, low := 150.0, 100.0
	for _, tc := range []struct {
		name         string
		points       []HRPoint
		workouts     []model.Workout
		zones, awake int
	}{
		{
			"nearly full day", []HRPoint{{at(0), high}, {at(10), high}},
			[]model.Workout{{Start: at(1), End: at(1439), AvgHR: &high}}, 2878, 5,
		},
		{
			"sample begins inside the workout", []HRPoint{{at(0), high}, {at(10), high}},
			[]model.Workout{{Start: at(0), End: at(2), AvgHR: &low}}, 6, 5,
		},
		{
			"sample spans overlapping workouts", []HRPoint{{at(0), high}, {at(5), high}},
			[]model.Workout{{Start: at(1), End: at(3), AvgHR: &low}, {Start: at(2), End: at(4), AvgHR: &high}}, 8, 5,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zones, awake, _ := heartZoneMinutes(tc.points, tc.workouts, 60, 190, day, at(1440), SleepTotals{})
			if zones != tc.zones || awake != tc.awake {
				t.Errorf("got %d zones and %d awake minutes, want %d and %d", zones, awake, tc.zones, tc.awake)
			}
		})
	}
}

func TestHeartZoneBoundedByDay(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(173, 339))
	for _, day := range []time.Time{
		time.Date(2026, 3, 29, 0, 0, 0, 0, loc),
		time.Date(2026, 10, 25, 0, 0, 0, 0, loc),
		time.Date(2026, 12, 1, 0, 0, 0, 0, loc),
	} {
		end := day.AddDate(0, 0, 1)
		minutes := int(end.Sub(day).Minutes())
		at := func(min int) time.Time { return day.Add(time.Duration(min) * time.Minute) }
		for trial := range 200 {
			var points []HRPoint
			for i := rng.IntN(2); i < minutes && len(points) < trial%100; i += 1 + rng.IntN(15) {
				points = append(points, HRPoint{at(i), 145 + rng.Float64()*45})
			}
			var workouts []model.Workout
			avg := 145 + rng.Float64()*45
			if trial%5 == 2 {
				workouts = append(workouts, model.Workout{Start: at(2), End: at(minutes - 1), AvgHR: &avg})
			}
			for range trial % 7 {
				start := rng.IntN(minutes+60) - 30
				avg := 65 + rng.Float64()*125
				workouts = append(workouts, model.Workout{Start: at(start), End: at(start + 1 + rng.IntN(200)), AvgHR: &avg})
			}
			if zones, _, _ := heartZoneMinutes(points, workouts, 60, 190, day, end, SleepTotals{}); zones > 2*minutes {
				t.Fatalf("%s (%d minutes), trial %d: %d zone minutes exceed %d", day.Format(time.DateOnly), minutes, trial, zones, 2*minutes)
			}
		}
	}
}

func TestHeartZoneIgnoresHiddenWorkout(t *testing.T) {
	id := uuid.New()
	d := strainDay{workouts: []model.Workout{{ID: id}}, dups: map[uuid.UUID]uuid.UUID{id: uuid.New()}}
	if len(visibleDayWorkouts(d)) != 0 {
		t.Fatal("hidden workout was included")
	}
}

// TestHeartZoneGrantAdultRule pins D336's storage gate in the scoring pass (review S-B1): the keys are computed only
// under a grant that names RYFT Age and for a birth year with year(day) − birth_year ≥ 19 (model.RyftAgeAdult), the
// day's local calendar year. Born 2008: possibly 17 on any day of 2026, so no key through 2026-12-31 and keys from
// 2027-01-01; born 2007: keys in 2026. No birth year or a consent that does not name RYFT Age: no keys.
func TestHeartZoneGrantAdultRule(t *testing.T) {
	saved := namesRyftAge
	t.Cleanup(func() { namesRyftAge = saved })
	namesRyftAge = func(v string) bool { return v == "2027-01-01" }
	naming := &model.Consent{ID: 8, PolicyVersion: "2027-01-01"}
	other := &model.Consent{ID: 9, PolicyVersion: "2026-11-28"}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	day := func(s string) time.Time {
		d, err := time.ParseInLocation(dayLayout, s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tc := range []struct {
		consent *model.Consent
		birth   *int
		day     string
		want    bool
	}{
		{naming, ptrTo(2008), "2026-11-29", false},
		{naming, ptrTo(2008), "2026-12-31", false},
		{naming, ptrTo(2008), "2027-01-01", true},
		{naming, ptrTo(2007), "2026-01-01", true},
		{naming, ptrTo(2007), "2025-12-31", false},
		{naming, ptrTo(1990), "2026-11-29", true},
		{naming, nil, "2026-11-29", false},
		{other, ptrTo(1990), "2026-11-29", false},
		{nil, ptrTo(1990), "2026-11-29", false},
	} {
		got, keep := heartZoneGrants(model.User{Consent: tc.consent, BirthYear: tc.birth}, day(tc.day), day(tc.day))
		if keep != nil || (got != nil) != tc.want || (got != nil && got != tc.consent) {
			t.Errorf("consent %v, birth %v, day %s: got %v, want granted %v", tc.consent, tc.birth, tc.day, got, tc.want)
		}
	}
}

func TestHeartZoneDetailsFollowScoringGrant(t *testing.T) {
	p := dayScore{strain: strainDay{heartZone: 0, hrAwake: 114, hasHeartRate: true}}
	for _, allowed := range []bool{false, true} {
		if allowed {
			p.heartZoneGrant = &model.Consent{ID: 8, PolicyVersion: "2026-11-28"}
		}
		row := scoreRow(p)
		zone, hasZone := row.Details["heart_zone_minutes"]
		awake, hasAwake := row.Details["hr_minutes_awake"]
		if row.HeartZoneGrant != p.heartZoneGrant || hasZone != allowed || hasAwake != allowed ||
			(allowed && (zone != 0 || awake != 114)) {
			t.Fatal("scoring did not carry the keys with the admitting grant")
		}
	}
}

func TestHeartZoneDetailsOmitUnknown(t *testing.T) {
	p := dayScore{steps: ptrTo(8000), heartZoneGrant: &model.Consent{ID: 8, PolicyVersion: "test-ryft-age"}}
	row := scoreRow(p)
	for _, key := range []string{"heart_zone_minutes", "hr_minutes_awake"} {
		if got, ok := row.Details[key]; ok {
			t.Errorf("%s = %v, want the key absent on a granted day without heart rate", key, got)
		}
	}
	if row.Steps == nil || *row.Steps != 8000 {
		t.Fatal("steps were lost")
	}
}

func TestHeartZoneGrantLocalWindow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// Still the previous UTC date. Compare civil dates across DST, including the whole boundary day.
	now := time.Date(2026, 12, 9, 23, 45, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 0, 0, 0, 0, loc)
	u := model.User{Consent: &model.Consent{ID: 1, PolicyVersion: "2026-12-01"}, BirthYear: ptrTo(1990)}
	for _, tc := range []struct {
		offset int
		want   bool
	}{{-401, false}, {-400, true}, {-399, true}, {0, true}, {1, false}} {
		d := today.AddDate(0, 0, tc.offset)
		got, keep := heartZoneGrants(u, d, now.In(loc))
		if (got != nil) != tc.want || (!tc.want && keep != u.Consent) || (tc.want && keep != nil) {
			t.Errorf("offset %d: compute %t, retain %t; want compute %t, retain %t", tc.offset, got != nil, keep != nil, tc.want, !tc.want)
		}
	}
}
