package scoring

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func hrAt(source string, at time.Time) model.Sample {
	return model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: 150, Unit: "count/min", Source: source}
}

// The workouts a date's curve covers (D321): two of the date's de-duplicated samples inside [Start, End + 1µs).
func TestHRCoveredWorkouts(t *testing.T) {
	z := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	workout := func(id string, from, to time.Time) model.Workout {
		return model.Workout{ID: uuid.MustParse(id), Start: from, End: to}
	}
	// Ids chosen so that the byte order differs from the order they are passed in.
	early := workout("ffffffff-0000-4000-8000-000000000001", z(10, 10, 0), z(10, 11, 0))
	late := workout("00000000-0000-4000-8000-000000000002", z(10, 14, 0), z(10, 14, 30))
	for _, c := range []struct {
		name     string
		day      []model.Sample
		workouts []model.Workout
		want     []uuid.UUID
	}{
		{"two samples inside", []model.Sample{hrAt("w", z(10, 10, 10)), hrAt("w", z(10, 10, 20))},
			[]model.Workout{early}, []uuid.UUID{early.ID}},
		// Strain has no pair inside the window: workoutLoad stores the average for the time the day's curve does not
		// credit (10:04–11:00, RFT-186 F3), so the training load adds it.
		{"one inside, one outside", []model.Sample{hrAt("w", z(10, 9, 59)), hrAt("w", z(10, 10, 30))},
			[]model.Workout{early}, []uuid.UUID{}},
		// The window is [Start, End + 1µs): a sample at the start and one exactly at the end both count.
		{"at the start and at the end", []model.Sample{hrAt("w", z(10, 10, 0)), hrAt("w", z(10, 11, 0))},
			[]model.Workout{early}, []uuid.UUID{early.ID}},
		{"a microsecond after the end", []model.Sample{hrAt("w", z(10, 10, 0)), hrAt("w", z(10, 11, 0).Add(time.Microsecond))},
			[]model.Workout{early}, []uuid.UUID{}},
		// Sorted byte-wise, as Postgres orders uuid; each workout once.
		{"sorted", []model.Sample{hrAt("w", z(10, 10, 5)), hrAt("w", z(10, 10, 6)), hrAt("w", z(10, 14, 5)), hrAt("w", z(10, 14, 6))},
			[]model.Workout{early, late, early}, []uuid.UUID{late.ID, early.ID}},
		{"no samples", nil, []model.Workout{early}, []uuid.UUID{}},
		{"no workouts", []model.Sample{hrAt("w", z(10, 10, 5))}, nil, []uuid.UUID{}},
	} {
		got := HRCoveredWorkouts(c.day, c.workouts)
		if got == nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v (never nil)", c.name, got, c.want)
		}
	}
}

// A workout across local midnight is covered by a date that holds two of its samples, judged on that date's own
// samples (the slice the date's Strain integrates), never by one sample on each side (finding 2 of the second
// review, D321).
func TestHRCoveredWorkoutsPerDate(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	// Kolkata is UTC+05:30: the midnight from Nov 10 to Nov 11 is 18:30Z, inside the UTC hour 18.
	z := func(h, m int) time.Time { return time.Date(2026, 11, 10, h, m, 0, 0, time.UTC) }
	midnight := time.Date(2026, 11, 11, 0, 0, 0, 0, kolkata)
	if !midnight.Equal(z(18, 30)) {
		t.Fatalf("midnight %v", midnight)
	}
	// (a) Source a has three samples just before midnight, b two inside a workout just after it.
	w := model.Workout{ID: uuid.New(), Start: z(18, 32), End: z(19, 2)}
	all := []model.Sample{hrAt("a", z(18, 20)), hrAt("a", z(18, 24)), hrAt("a", z(18, 28)), hrAt("b", z(18, 35)), hrAt("b", z(18, 45))}
	var before, after []model.Sample
	for _, s := range all {
		if s.Start.Before(midnight) {
			before = append(before, s)
		} else {
			after = append(after, s)
		}
	}
	// Nov 11's rollup de-duplicates its own samples: b alone in its part of hour 18, so its pair is integrated and the
	// workout is listed.
	if got := HRCoveredWorkouts(DedupSources(after), []model.Workout{w}); !slices.Equal(got, []uuid.UUID{w.ID}) {
		t.Errorf("Nov 11 lists %v, want the workout", got)
	}
	if got := HRCoveredWorkouts(DedupSources(before), []model.Workout{w}); len(got) != 0 {
		t.Errorf("Nov 10 lists %v, want none", got)
	}
	// One source per UTC hour across both dates (the old count) drops b: a has 3 of hour 18.
	if got := HRCoveredWorkouts(DedupSources(all), []model.Workout{w}); len(got) != 0 {
		t.Errorf("across both dates b loses the hour, got %v", got)
	}

	// (b) One sample on each side of midnight: neither date covers the workout, so its fallback counts.
	across := model.Workout{ID: uuid.New(), Start: z(18, 20), End: z(18, 40)}
	if got := HRCoveredWorkouts([]model.Sample{hrAt("b", z(18, 25))}, []model.Workout{across}); len(got) != 0 {
		t.Errorf("Nov 10 with one sample lists %v", got)
	}
	if got := HRCoveredWorkouts([]model.Sample{hrAt("b", z(18, 35))}, []model.Workout{across}); len(got) != 0 {
		t.Errorf("Nov 11 with one sample lists %v", got)
	}
}

// Covers: a listed workout, or a pre-0075 row (NULL list) with a positive trimp on a date the window touches.
func TestHRCoverageCovers(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// Berlin is UTC+1 in November: local midnight is 23:00Z.
	z := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	listed := model.Workout{ID: uuid.New(), Start: z(10, 10, 0), End: z(10, 11, 0)}
	onTen := model.Workout{ID: uuid.New(), Start: z(10, 12, 0), End: z(10, 13, 0)}
	across := model.Workout{ID: uuid.New(), Start: z(11, 22, 30), End: z(11, 23, 30)} // Nov 11 23:30 – Nov 12 00:30
	endsAtMidnight := model.Workout{ID: uuid.New(), Start: z(13, 22, 0), End: z(13, 23, 0)}
	for _, c := range []struct {
		name string
		days []HRCoverageDay
		w    model.Workout
		want bool
	}{
		{"listed by its own date", []HRCoverageDay{{Day: "2026-11-10", TRIMP: 40, Listed: true, Workouts: []uuid.UUID{listed.ID}}}, listed, true},
		{"listed by another date", []HRCoverageDay{{Day: "2026-11-11", Listed: true, Workouts: []uuid.UUID{listed.ID}}}, listed, true},
		{"a listed row without it", []HRCoverageDay{{Day: "2026-11-10", TRIMP: 40, Listed: true, Workouts: []uuid.UUID{listed.ID}}}, onTen, false},
		// NULL list (rolled up before 0075): a positive trimp may hold the curve, so no fallback on top of it.
		{"pre-0075 row with a curve", []HRCoverageDay{{Day: "2026-11-10", TRIMP: 40}}, onTen, true},
		{"pre-0075 row without a curve", []HRCoverageDay{{Day: "2026-11-10", TRIMP: 0}}, onTen, false},
		{"pre-0075 row on the next date", []HRCoverageDay{{Day: "2026-11-12", TRIMP: 40}}, across, true},
		{"pre-0075 row on the start date", []HRCoverageDay{{Day: "2026-11-11", TRIMP: 40}}, across, true},
		{"pre-0075 row two dates on", []HRCoverageDay{{Day: "2026-11-13", TRIMP: 40}}, across, false},
		// The window's last instant is End itself (00:00 Nov 14 local): that date is touched.
		{"ends at local midnight", []HRCoverageDay{{Day: "2026-11-14", TRIMP: 40}}, endsAtMidnight, true},
		{"no rows", nil, onTen, false},
	} {
		if got := NewHRCoverage(c.days).Covers(c.w, berlin); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The api reads the day after the last row for its hr_workouts; TrainingLoadOn must not sum that later date into the
// last row's windows (D321).
func TestTrainingLoadOnIgnoresLaterDates(t *testing.T) {
	days := map[string]TrainingLoadDay{
		"2026-11-10": {CardioTRIMP: 12, HasHR: true},
		"2026-11-11": {CardioTRIMP: 500, HasHR: true, RatedTRIMP: 100, HasRating: true, MuscularTRIMP: 50},
	}
	got := TrainingLoadOn("2026-11-10", days, "")
	if got.Cardio.Acute7D != 12 || got.Cardio.DaysWithData != 1 || got.Muscular.Acute7D != 0 {
		t.Errorf("load on Nov 10: %+v, want acute 12 over 1 data day, no muscular", got)
	}
}
