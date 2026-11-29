package store

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestTrainingLoadReadsAreUserScoped(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, trimp, hr_min, muscular_trimp) VALUES
		($1, '2026-11-01', 11.25, 15, 23.75), ($1, '2026-11-02', NULL, NULL, NULL),
		($1, '2026-11-03', 200, 200, 200), ($2, '2026-11-01', 900, 900, 900)`, a, b); err != nil {
		t.Fatal(err)
	}
	rows, err := st.TrainingLoadDays(ctx, a, "2026-11-01", "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]TrainingLoadDay)
	for _, row := range rows {
		// computed_at defaults to now(): every row carries the rollup's "last written" stamp.
		if time.Since(row.ComputedAt) > time.Minute || row.ComputedAt.After(time.Now().Add(time.Minute)) {
			t.Errorf("%s: computed_at %v, want about now", row.Day, row.ComputedAt)
		}
		row.ComputedAt = time.Time{}
		got[row.Day] = row
	}
	want := map[string]TrainingLoadDay{
		"2026-11-01": {Day: "2026-11-01", TRIMP: 11.25, HRMin: 15, MuscularTRIMP: 23.75},
		"2026-11-02": {Day: "2026-11-02"},
	}
	if len(rows) != len(want) || !maps.Equal(got, want) {
		t.Fatalf("load rows: %+v, want %+v", rows, want)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO sessions (user_id, id, status, started_at) VALUES
		($1, $3, 'discarded', '2026-10-15T00:00:00Z'),
		($1, $4, 'in_progress', '2026-10-20T00:00:00Z'),
		($2, $5, 'completed', '2026-10-01T00:00:00Z')`, a, b, uuid.New(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	first, err := st.FirstCompletedSessionStart(ctx, a)
	if err != nil || first != nil {
		t.Fatalf("without a completed session: %v, %v", first, err)
	}
	start := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (user_id, id, status, started_at) VALUES
		($1, $2, 'completed', $3), ($1, $4, 'completed', $5)`,
		a, uuid.New(), start.AddDate(0, 0, 1), uuid.New(), start); err != nil {
		t.Fatal(err)
	}
	first, err = st.FirstCompletedSessionStart(ctx, a)
	if err != nil || first == nil || !first.Equal(start) {
		t.Fatalf("first completed session: %v, %v, want %v", first, err, start)
	}
}

// TrainingLoadWorkouts is the rated read plus the stored trimp: nil until scored, the user's own, hidden duplicates out.
func TestTrainingLoadWorkoutsCarryStoredTRIMP(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	avg := 140.0
	scored := model.Workout{ID: uuid.New(), Activity: "running", Start: t0, End: t0.Add(time.Hour), Source: "watch", AvgHR: &avg}
	unscored := model.Workout{ID: uuid.New(), Activity: "running", Start: t0.Add(2 * time.Hour), End: t0.Add(3 * time.Hour), Source: "watch", AvgHR: &avg}
	other := model.Workout{ID: uuid.New(), Activity: "running", Start: t0, End: t0.Add(time.Hour), Source: "watch", AvgHR: &avg}
	if _, err := st.UpsertWorkouts(ctx, a, []model.Workout{scored, unscored}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertWorkouts(ctx, b, []model.Workout{other}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workouts SET trimp=87.5 WHERE user_id=$1 AND id=$2`, a, scored.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workouts SET trimp=999 WHERE user_id=$1 AND id=$2`, b, other.ID); err != nil {
		t.Fatal(err)
	}
	got, err := st.TrainingLoadWorkouts(ctx, a, t0.Add(-time.Hour), t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != scored.ID || got[1].ID != unscored.ID {
		t.Fatalf("workouts: %+v", got)
	}
	if got[0].TRIMP == nil || *got[0].TRIMP != 87.5 || got[1].TRIMP != nil {
		t.Errorf("stored trimp: %v, %v, want 87.5, nil", got[0].TRIMP, got[1].TRIMP)
	}
}

// HeartRateCountsInWindows must answer exactly len(scoring.WorkoutSamples) per window (the api test checks it against
// scoring on the same rows; scoring imports this package, so this one is hand-computed): per UTC hour the source with
// the most samples in the whole-hour window (ties to the byte-wise smallest name), then the workout's [Start, End).
func TestHeartRateCountsInWindowsMatchSourceSelection(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	var seeded []model.Sample
	add := func(typ, source string, times ...time.Time) {
		for _, x := range times {
			seeded = append(seeded, model.Sample{Type: typ, Start: x, End: x, Value: 120, Unit: "bpm", Source: source})
		}
	}
	hr := model.SampleHeartRate
	// 1. Two sources in one hour: the watch has 3, the phone 2.
	add(hr, "watch", at(10, 5), at(10, 15), at(10, 25))
	add(hr, "phone", at(10, 10), at(10, 20))
	// 2. A tie, 4:4 over the hour: byte-wise "Zeta" < "alpha" wins (a locale collation would pick alpha); the
	// workout ends 12:12, so Zeta keeps 12:05 and 12:06 where alpha would keep 3.
	add(hr, "Zeta", at(12, 5), at(12, 6), at(12, 15), at(12, 16))
	add(hr, "alpha", at(12, 7), at(12, 8), at(12, 9), at(12, 20))
	// 3. A sample exactly at the workout's end counts (End is the end plus a microsecond), one a microsecond later
	// does not.
	add(hr, "watch", at(13, 0), at(13, 10), at(13, 30), at(13, 30).Add(time.Microsecond))
	// 4. A workout across the hour: the phone wins 14:xx with samples before the start (so none are kept), the
	// watch wins 15:xx.
	add(hr, "phone", at(14, 30), at(14, 35), at(14, 39), at(15, 15))
	add(hr, "watch", at(14, 41), at(14, 50), at(15, 5), at(15, 10))
	// 5. Overlapping windows over the same samples; another user's samples and another type are not counted.
	add(hr, "watch", at(16, 5), at(16, 25), at(16, 35), at(16, 45))
	add(model.SampleSteps, "watch", at(16, 10), at(16, 15))
	// 6. created_at: 17:25 arrives after SeenBy, 17:35 exactly at it.
	add(hr, "watch", at(17, 5), at(17, 15), at(17, 25), at(17, 35))
	// 7. The phone's two samples were seen; the watch's three (which would win the hour) were not.
	add(hr, "phone", at(18, 5), at(18, 15))
	add(hr, "watch", at(18, 10), at(18, 20), at(18, 30))
	if _, err := st.UpsertSamples(ctx, a, seeded); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, b, []model.Sample{
		{Type: hr, Start: at(16, 6), End: at(16, 6), Value: 120, Unit: "bpm", Source: "watch"},
		{Type: hr, Start: at(16, 7), End: at(16, 7), Value: 120, Unit: "bpm", Source: "watch"},
		{Type: hr, Start: at(10, 6), End: at(10, 6), Value: 120, Unit: "bpm", Source: "phone"},
		{Type: hr, Start: at(10, 7), End: at(10, 7), Value: 120, Unit: "bpm", Source: "phone"},
		{Type: hr, Start: at(10, 8), End: at(10, 8), Value: 120, Unit: "bpm", Source: "phone"},
		{Type: hr, Start: at(10, 9), End: at(10, 9), Value: 120, Unit: "bpm", Source: "phone"},
	}); err != nil {
		t.Fatal(err)
	}
	seen := time.Now().Add(time.Minute).Truncate(time.Microsecond)
	for _, late := range []struct {
		source   string
		from, to time.Time
		at       time.Time
	}{
		{"watch", at(17, 25), at(17, 26), seen.Add(time.Hour)},
		{"watch", at(17, 35), at(17, 36), seen},
		{"watch", at(18, 0), at(19, 0), seen.Add(time.Hour)},
	} {
		if _, err := pool.Exec(ctx, `UPDATE samples SET created_at=$5 WHERE user_id=$1 AND type='heart_rate' AND source=$2
			AND start_at >= $3 AND start_at < $4`, a, late.source, late.from, late.to, late.at); err != nil {
			t.Fatal(err)
		}
	}
	// A window as the handler builds it: the workout's whole hours, its own [start, end + 1µs).
	window := func(start, end time.Time, seenBy time.Time) HRWindow {
		to := end.Add(time.Microsecond)
		wholeTo := to.Truncate(time.Hour)
		if wholeTo.Before(to) {
			wholeTo = wholeTo.Add(time.Hour)
		}
		return HRWindow{From: start.Truncate(time.Hour), To: wholeTo, Start: start, End: to, SeenBy: seenBy}
	}
	// In the order of the cases above (5 twice), then an hour without samples, then case 1 as seen before anything
	// existed.
	long := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	windows := []HRWindow{
		window(at(10, 0), at(10, 50), seen),
		window(at(12, 0), at(12, 12), seen),
		window(at(13, 0), at(13, 30), seen),
		window(at(14, 40), at(15, 20), seen),
		window(at(16, 0), at(16, 30), seen),
		window(at(16, 20), at(16, 50), seen),
		window(at(17, 0), at(17, 40), seen),
		window(at(18, 0), at(18, 40), seen),
		window(at(20, 0), at(20, 30), seen),
		window(at(10, 0), at(10, 50), long),
	}
	want := []int{3, 2, 3, 2, 2, 3, 3, 2, 0, 0}
	got, err := st.HeartRateCountsInWindows(ctx, a, windows)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("counts: %v, want %v (one per window, in order)", got, want)
	}
	if none, err := st.HeartRateCountsInWindows(ctx, a, nil); err != nil || len(none) != 0 {
		t.Errorf("no windows: %v, %v", none, err)
	}
	// The other user sees only their own rows: 4 phone samples in hour 10 and 2 in hour 16.
	gotB, err := st.HeartRateCountsInWindows(ctx, b, []HRWindow{windows[0], windows[4]})
	if err != nil || !slices.Equal(gotB, []int{4, 2}) {
		t.Errorf("other user's counts: %v, %v, want [4 2]", gotB, err)
	}
}
