package scoring

import (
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
		// D334 step 3: a workout with neither samples nor avg_hr (a logged strength session) earns nothing.
		{name: "no samples and no average", workouts: []model.Workout{{Start: at(600), End: at(660), ID: uuid.New()}}},
		// maxHR ≤ rhr: no reserve, so neither the curve nor an average credits anything; the awake minutes count.
		{name: "no reserve with an average", points: points(720, 732, 12, 144.5), workouts: []model.Workout{workout}, maxHR: 60, awake: 5},
		// A workout of another date that ends at this midnight does not overlap the day.
		{name: "average ending at midnight", workouts: []model.Workout{{Start: at(-30), End: at(0), AvgHR: &vigorous}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maxHR := tc.maxHR
			if maxHR == 0 {
				maxHR = 190
			}
			zones, awake := heartZoneMinutes(tc.points, tc.workouts, 60, maxHR, day, at(1440), tc.sleep)
			if zones != tc.zones || awake != tc.awake {
				t.Errorf("got %d/%d, want %d/%d", zones, awake, tc.zones, tc.awake)
			}
		})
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
		got := heartZoneGrant(model.User{Consent: tc.consent, BirthYear: tc.birth}, day(tc.day))
		if (got != nil) != tc.want || (got != nil && got != tc.consent) {
			t.Errorf("consent %v, birth %v, day %s: got %v, want granted %v", tc.consent, tc.birth, tc.day, got, tc.want)
		}
	}
}

func TestHeartZoneDetailsFollowScoringGrant(t *testing.T) {
	p := dayScore{strain: strainDay{heartZone: 0, hrAwake: 114}}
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
