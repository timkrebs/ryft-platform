package scoring

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

func fitnessTileTime(t *testing.T, loc *time.Location, wall string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", wall, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestVO2MaxOn(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	reading := func(wall string, value float64) model.Sample {
		return model.Sample{Start: fitnessTileTime(t, loc, wall).UTC(), Value: value}
	}
	sourced := func(s model.Sample, source string) model.Sample {
		s.Source = source
		return s
	}
	for _, tc := range []struct {
		name       string
		readings   []model.Sample
		vo2, delta *float64
	}{
		{"newest wins, larger value breaks ties", []model.Sample{
			reading("2026-11-26 17:00", 48.04), reading("2026-11-25 17:00", 51), reading("2026-11-26 17:00", 47),
		}, ptrTo(48.0), nil},
		{"only a ten-day-old reading", []model.Sample{reading("2026-11-17 12:00", 45.46)}, ptrTo(45.5), nil},
		// Day − 7 showed 46.5 (46.46 at 23:59), today 48.0 (48.04): the change is 1.5 as shown, not round(1.58).
		{"day minus six is recent, the change is between the shown values", []model.Sample{
			reading("2026-11-18 17:00", 45.46), reading("2026-11-21 00:00", 48.04), reading("2026-11-20 23:59", 46.46),
		}, ptrTo(48.0), ptrTo(1.5)},
		{"day minus seven is outside the recent window", []model.Sample{
			reading("2026-11-18 12:00", 45), reading("2026-11-20 23:59", 47),
		}, ptrTo(47.0), nil},
		{"day minus 29 is the current lower bound", []model.Sample{reading("2026-10-29 00:00", 45)}, ptrTo(45.0), nil},
		{"day minus 30 is outside the current window", []model.Sample{reading("2026-10-28 23:59", 45)}, nil, nil},
		{"only a 31-day-old reading", []model.Sample{reading("2026-10-27 12:00", 45)}, nil, nil},
		{"day minus 36 is the comparison lower bound", []model.Sample{
			reading("2026-10-22 00:00", 49), reading("2026-11-27 23:30", 46),
		}, ptrTo(46.0), ptrTo(-3.0)},
		{"a reading before the comparison lower bound is too old", []model.Sample{
			reading("2026-10-21 23:59", 49), reading("2026-11-27 23:30", 46),
		}, ptrTo(46.0), nil},
		{"local midnight excludes the next day", []model.Sample{
			reading("2026-11-27 23:30", 47), reading("2026-11-28 00:00", 55),
		}, ptrTo(47.0), nil},
		{"no readings", nil, nil, nil},
		{"implausible readings are ignored, the bounds are inclusive", []model.Sample{
			reading("2026-11-10 12:00", 10), reading("2026-11-26 12:00", 100), reading("2026-11-27 08:00", 0),
			reading("2026-11-27 09:00", -3), reading("2026-11-27 10:00", 9.9), reading("2026-11-27 11:00", 100.1),
			reading("2026-11-27 12:00", math.NaN()),
		}, ptrTo(100.0), ptrTo(90.0)},
		{"only implausible readings", []model.Sample{reading("2026-11-27 12:00", 0)}, nil, nil},
		// Day − 7 showed the ring's 52 (newer than the watch's 45): the change is from 52, whatever the source
		// (Codex round 1 on #271, finding 10; before, the same-source rule answered +1.0).
		{"the change is from the value shown seven days earlier, whatever its source", []model.Sample{
			sourced(reading("2026-11-15 12:00", 45), "Watch"), sourced(reading("2026-11-18 12:00", 52), "Ring"),
			sourced(reading("2026-11-27 12:00", 46), "Watch"),
		}, ptrTo(46.0), ptrTo(-6.0)},
		{"a source switch is a change", []model.Sample{
			sourced(reading("2026-11-18 12:00", 52), "Ring"), sourced(reading("2026-11-27 12:00", 46), "Watch"),
		}, ptrTo(46.0), ptrTo(-6.0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vo2, delta := VO2MaxOn("2026-11-27", loc, tc.readings, true)
			checkFitnessTile(t, "vo2max", vo2, tc.vo2)
			checkFitnessTile(t, "vo2max_delta_7d", delta, tc.delta)
		})
	}
}

// The change is against a value the user was shown: a day − 7 without a stored score published nothing, whatever
// readings lie in its window (Codex round 2 on #271, finding 2). The tile itself does not depend on it.
func TestVO2MaxDeltaNeedsAScoredWeekAgo(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	reading := func(wall string, value float64) model.Sample {
		return model.Sample{Start: fitnessTileTime(t, loc, wall).UTC(), Value: value}
	}
	// 2026-11-20, day − 7, has a 46.0 reading; today shows 48.0.
	readings := []model.Sample{reading("2026-11-19 12:00", 46), reading("2026-11-26 12:00", 48)}
	for _, tc := range []struct {
		name          string
		weekAgoScored bool
		delta         *float64
	}{
		{"day minus seven was scored", true, ptrTo(2.0)},
		{"day minus seven has no stored score", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vo2, delta := VO2MaxOn("2026-11-27", loc, readings, tc.weekAgoScored)
			checkFitnessTile(t, "vo2max", vo2, ptrTo(48.0))
			checkFitnessTile(t, "vo2max_delta_7d", delta, tc.delta)
		})
	}
	// Nothing shown on day − 7 stays null when it was scored.
	_, delta := VO2MaxOn("2026-11-27", loc, []model.Sample{reading("2026-11-26 12:00", 48)}, true)
	checkFitnessTile(t, "vo2max_delta_7d", delta, nil)
}

// The 7-day change is the published value minus the value the route served for day − 7 (Codex round 1 on
// #271, finding 10; API.md → vo2max_delta_7d): what the user saw then, from whichever source it came, rounded
// as shown. Day 2026-11-27, so day − 7 is 2026-11-20 and its window runs to 2026-11-21 00:00 local.
func TestVO2MaxDeltaAgainstPublishedValue(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	reading := func(wall string, value float64, source string) model.Sample {
		return model.Sample{Start: fitnessTileTime(t, loc, wall).UTC(), Value: value, Source: source}
	}
	for _, tc := range []struct {
		name       string
		readings   []model.Sample
		vo2, delta *float64
	}{
		// The user switched devices: day − 7 showed the watch's 45.0, today shows the ring's 50.0.
		// The user saw +5.0; the same-source rule answered null.
		{"a source switch is a change from what was shown", []model.Sample{
			reading("2026-11-17 12:00", 45, "Watch"), reading("2026-11-25 12:00", 50, "Ring"),
		}, ptrTo(50.0), ptrTo(5.0)},
		// Day − 7 showed the ring's 47.0 (newer than the watch's 45.0); today the watch's 48.0: +1.0, not the
		// watch's own +3.0.
		{"the earlier value is the one shown then, not the same source's", []model.Sample{
			reading("2026-11-07 12:00", 45, "Watch"), reading("2026-11-19 12:00", 47, "Ring"),
			reading("2026-11-26 12:00", 48, "Watch"),
		}, ptrTo(48.0), ptrTo(1.0)},
		// Shown values 45.0 (45.04) and 48.1 (48.06): the change the user can check is 3.1, not round(3.02).
		{"the change is the difference of the shown values", []model.Sample{
			reading("2026-11-18 12:00", 45.04, "Watch"), reading("2026-11-26 12:00", 48.06, "Watch"),
		}, ptrTo(48.1), ptrTo(3.1)},
		// Nothing was shown on day − 7 (its newest reading is 31 days before it): no change.
		{"nothing shown on day minus seven", []model.Sample{
			reading("2026-10-20 23:00", 45, "Watch"), reading("2026-11-26 12:00", 48, "Ring"),
		}, ptrTo(48.0), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vo2, delta := VO2MaxOn("2026-11-27", loc, tc.readings, true)
			checkFitnessTile(t, "vo2max", vo2, tc.vo2)
			checkFitnessTile(t, "vo2max_delta_7d", delta, tc.delta)
		})
	}
}

// A 0 bpm recovery is a stored, plausible reading (ingest keeps 0–120, API.md → POST /v1/sync) and counts in the
// mean (Codex round 1 on #271, finding 11). NaN and negative values stay out.
func TestHRRMeanCountsZero(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	reading := func(wall string, value float64) model.Sample {
		return model.Sample{Start: fitnessTileTime(t, loc, wall).UTC(), Value: value}
	}
	readings := []model.Sample{
		reading("2026-11-27 09:00", 0), reading("2026-11-27 18:00", 30),
		reading("2026-11-27 19:00", math.NaN()), reading("2026-11-27 20:00", -1),
		reading("2026-11-28 09:00", 0),
	}
	checkFitnessTile(t, "hrr_bpm", HRRMean("2026-11-27", loc, readings), ptrTo(15.0))
	checkFitnessTile(t, "hrr_bpm", HRRMean("2026-11-28", loc, readings), ptrTo(0.0))
}

func TestHRRMean(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	reading := func(wall string, value float64) model.Sample {
		return model.Sample{Start: fitnessTileTime(t, loc, wall).UTC(), Value: value}
	}
	readings := []model.Sample{
		reading("2026-11-26 23:59", 80), reading("2026-11-27 00:00", 30), reading("2026-11-27 23:59", 37.16),
		reading("2026-11-28 00:00", 42), reading("2026-11-27 13:00", -25), reading("2026-11-27 14:00", 0),
		reading("2026-11-27 15:00", math.NaN()), reading("2026-11-27 16:00", math.Inf(1)),
		reading("2026-11-27 17:00", math.Inf(-1)), reading("2026-11-29 18:00", 0),
		// The bounds are inclusive, 0 to 120 bpm as ingest stores them; 121 and more are dropped (D311, D312).
		reading("2026-12-01 12:00", 1), reading("2026-12-01 13:00", 120), reading("2026-12-01 14:00", 0.9),
		reading("2026-12-01 15:00", 121), reading("2026-12-02 12:00", 900), reading("2026-12-02 13:00", math.MaxFloat64),
	}
	for _, tc := range []struct {
		day  string
		want *float64
	}{
		// 2026-11-27: 30, 37.16 and the 0 bpm reading; 2026-12-01: 1, 120 and 0.9.
		{"2026-11-26", ptrTo(80.0)}, {"2026-11-27", ptrTo(22.4)}, {"2026-11-28", ptrTo(42.0)},
		{"2026-11-29", ptrTo(0.0)}, {"2026-11-30", nil}, {"2026-12-01", ptrTo(40.6)}, {"2026-12-02", nil},
	} {
		t.Run(tc.day, func(t *testing.T) {
			checkFitnessTile(t, "hrr_bpm", HRRMean(tc.day, loc, readings), tc.want)
		})
	}
}

// TestHRRMeanSumsThenRounds pins audit B-16: an incremental mean of 11 and nineteen 10s gave 10.04999… → 10.0;
// the sum divided by the count is 10.05, half away from zero 10.1.
func TestHRRMeanSumsThenRounds(t *testing.T) {
	const day = "2026-11-27"
	start := fitnessTileTime(t, time.UTC, day+" 12:00")
	readings := []model.Sample{{Start: start, Value: 11}}
	for minute := 1; minute < 20; minute++ {
		readings = append(readings, model.Sample{Start: start.Add(time.Duration(minute) * time.Minute), Value: 10})
	}
	checkFitnessTile(t, "hrr_bpm", HRRMean(day, time.UTC, readings), ptrTo(10.1))
}

// TestHRRMeanSkippedMidnight pins the architect's review of #305, finding 2: America/Santiago springs forward at
// 00:00 on 2026-09-06, and the day ran 23:00 on 09-05 to 23:00 on 09-06 (ParseInLocation and AddDate). It runs
// from the transition (01:00 on 09-06) to midnight: the 60 bpm at 23:30 on 09-06, not the 20 bpm at 23:30 on 09-05.
func TestHRRMeanSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	readings := []model.Sample{
		{Start: fitnessTileTime(t, loc, "2026-09-05 23:30").UTC(), Value: 20},
		{Start: fitnessTileTime(t, loc, "2026-09-06 23:30").UTC(), Value: 60},
	}
	checkFitnessTile(t, "hrr_bpm 2026-09-05", HRRMean("2026-09-05", loc, readings), ptrTo(20.0))
	checkFitnessTile(t, "hrr_bpm 2026-09-06", HRRMean("2026-09-06", loc, readings), ptrTo(60.0))

	start, end, err := DayBoundsIn("2026-09-06", loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := start.Format("2006-01-02 15:04 -07"); got != "2026-09-06 01:00 -03" {
		t.Errorf("start %s, want 2026-09-06 01:00 -03 (the transition)", got)
	}
	if got := end.Format("2006-01-02 15:04 -07"); got != "2026-09-07 00:00 -03" {
		t.Errorf("end %s, want 2026-09-07 00:00 -03", got)
	}
	if _, _, err := DayBoundsIn("2026-13-01", loc); err == nil {
		t.Error("DayBoundsIn accepted month 13")
	}
}

func TestActiveMinutes(t *testing.T) {
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	at := func(minute int) time.Time { return day.Add(time.Duration(minute) * time.Minute) }
	point := func(minute int, bpm float64) HRPoint { return HRPoint{T: at(minute), BPM: bpm} }
	workout := func(from, to int) [2]time.Time { return [2]time.Time{at(from), at(to)} }
	for _, tc := range []struct {
		name     string
		points   []HRPoint
		maxHR    float64
		workouts [][2]time.Time
		want     *int
	}{
		{"below zone 1", []HRPoint{point(60, 119), point(63, 130)}, 180, nil, ptrTo(0)},
		{"zone 1 starts at half reserve, unsorted points", []HRPoint{point(63, 100), point(60, 120)}, 180, nil, ptrTo(3)},
		{"long sample gap credits five minutes", []HRPoint{point(60, 135), point(75, 100)}, 180, nil, ptrTo(5)},
		{"repeated timestamps credit no minutes", []HRPoint{point(60, 135), point(60, 135)}, 180, nil, ptrTo(0)},
		{"invalid reserve", []HRPoint{point(60, 135), point(63, 135)}, 60, nil, ptrTo(0)},
		{"workout only", nil, 180, [][2]time.Time{workout(60, 90)}, ptrTo(30)},
		{"heart rate inside workout counts once", []HRPoint{point(65, 160), point(69, 100)}, 180, [][2]time.Time{workout(60, 90)}, ptrTo(30)},
		{"overlapping workouts and separate heart rate", []HRPoint{point(50, 160), point(54, 100)}, 180,
			[][2]time.Time{workout(70, 95), workout(60, 90)}, ptrTo(39)},
		{"workouts clip at both midnights", nil, 180, [][2]time.Time{workout(-30, 15), workout(1430, 1460)}, ptrTo(25)},
		{"heart rate clips at both midnights", []HRPoint{point(-2, 160), point(2, 100), point(1438, 160), point(1442, 100)},
			180, nil, ptrTo(4)},
		{"round the union once", nil, 180, [][2]time.Time{{at(60), at(60).Add(35 * time.Second)}, {at(80), at(80).Add(35 * time.Second)}}, ptrTo(1)},
		{"one point", []HRPoint{point(60, 160)}, 180, nil, nil},
		{"nothing", nil, 180, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.points)
			checkFitnessTile(t, "active_min", ActiveMinutes(tc.points, 60, tc.maxHR, tc.workouts, day, at(1440)), tc.want)
			if !slices.Equal(tc.points, before) {
				t.Error("ActiveMinutes reordered the caller's points")
			}
		})
	}
}

// active_min is served from rows of ActiveMinModel or later (Codex round 1 on #271, finding 9); the parts compare
// as numbers, and a version that does not parse never qualifies.
func TestModelAtLeast(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{ActiveMinModel, true}, {ModelVersion, true}, {"2026.11.1", false}, {"2026.10.3", false},
		{"2026.11.10", true}, {"2026.12.1", true}, {"2027.1.1", true},
		{"", false}, {"2026.11", false}, {"2026.11.2.1", false}, {"2026.11.02", false}, {"2026.11.x", false}, {"v2026.11.2", false},
	} {
		if got := ModelAtLeast(c.version, ActiveMinModel); got != c.want {
			t.Errorf("ModelAtLeast(%q, %q) = %v, want %v", c.version, ActiveMinModel, got, c.want)
		}
	}
}

func checkFitnessTile[T comparable](t *testing.T, field string, got, want *T) {
	t.Helper()
	switch {
	case got == nil && want != nil:
		t.Errorf("%s = nil, want %v", field, *want)
	case got != nil && want == nil:
		t.Errorf("%s = %v, want nil", field, *got)
	case got != nil && *got != *want:
		t.Errorf("%s = %v, want %v", field, *got, *want)
	}
}
