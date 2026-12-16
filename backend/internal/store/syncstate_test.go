package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestImportCoverageDateRange(t *testing.T) {
	loc := time.FixedZone("UTC-05", -5*60*60)
	firstDay := time.Date(2024, time.October, 31, 0, 0, 0, 0, time.UTC)
	sleepDay := time.Date(2024, time.November, 1, 0, 0, 0, 0, time.UTC)
	firstWorkout := time.Date(2024, time.November, 2, 3, 0, 0, 0, time.UTC)
	lastWorkout := time.Date(2024, time.November, 3, 5, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		endpoints importCoverageEndpoints
		from, to  *string
	}{
		{name: "empty"},
		{name: "sleep dates are civil dates",
			endpoints: importCoverageEndpoints{firstSleep: &sleepDay, lastSleep: &sleepDay},
			from:      ptr("2024-11-01"), to: ptr("2024-11-01")},
		{name: "workouts use the local date of the instant",
			endpoints: importCoverageEndpoints{firstWorkout: &firstWorkout, lastWorkout: &lastWorkout},
			from:      ptr("2024-11-01"), to: ptr("2024-11-03")},
		{name: "heart rate uses one-based civil date offsets",
			endpoints: importCoverageEndpoints{firstHeartRate: ptr(1), lastHeartRate: ptr(3)},
			from:      ptr("2024-10-31"), to: ptr("2024-11-02")},
		{name: "take extremes across sources",
			endpoints: importCoverageEndpoints{
				firstSleep: &sleepDay, lastSleep: &sleepDay,
				firstWorkout: &firstWorkout, lastWorkout: &lastWorkout,
				firstHeartRate: ptr(1), lastHeartRate: ptr(3),
			},
			from: ptr("2024-10-31"), to: ptr("2024-11-03")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := tc.endpoints.dateRange(firstDay, loc)
			if !reflect.DeepEqual(from, tc.from) || !reflect.DeepEqual(to, tc.to) {
				day := func(p *string) string {
					if p == nil {
						return "null"
					}
					return *p
				}
				t.Fatalf("range = %s to %s, want %s to %s", day(from), day(to), day(tc.from), day(tc.to))
			}
		})
	}
}

func TestImportCoverageOfRepeatedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Havana")
	if err != nil {
		t.Fatal(err)
	}
	// At 05:00 UTC, the end of the first midnight hour falls back to 00:00.
	transition := time.Date(2024, time.November, 3, 5, 0, 0, 0, time.UTC)
	before, after := transition.Add(-time.Second).In(loc), transition.In(loc)
	_, beforeOffset := before.Zone()
	_, afterOffset := after.Zone()
	if before.Format(time.DateTime) != "2024-11-03 00:59:59" || beforeOffset != -4*60*60 ||
		after.Format(time.DateTime) != "2024-11-03 00:00:00" || afterOffset != -5*60*60 {
		t.Skip("loaded America/Havana tzdata disagrees with the repeated midnight on 2024-11-03")
	}

	st, pool := testStore(t)
	ctx := t.Context()
	u := newBareAccount(t, st)
	const today = "2024-11-04"
	firstDay := time.Date(2023, time.October, 2, 0, 0, 0, 0, loc) // today minus 399 civil days
	tomorrow := time.Date(2024, time.November, 5, 0, 0, 0, 0, loc)
	seed := func(at time.Time) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value)
			VALUES ($1, 'heart_rate', $2, $2, 70)`, u, at); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO workouts (id, user_id, start_at, end_at, activity, source)
			VALUES ($1, $2, $3, $4, 'running', 'test')`, uuid.New(), u, at, at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(wantDay string, wantWorkouts int) {
		t.Helper()
		got, err := st.ImportCoverageOf(ctx, u, loc, today)
		if err != nil {
			t.Fatal(err)
		}
		want := model.ImportCoverage{From: &wantDay, To: &wantDay, Workouts: wantWorkouts, HeartRateDays: 1}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("coverage = %+v, want %d workouts and one heart-rate day on %s", got, wantWorkouts, wantDay)
		}
	}
	seed(firstDay.Add(-time.Second))
	seed(tomorrow)
	firstMidnight := transition.Add(-30 * time.Minute)
	secondMidnight := transition.Add(30 * time.Minute)
	seed(firstMidnight)
	check(firstMidnight.In(loc).Format(time.DateOnly), 1)
	seed(secondMidnight)
	check(secondMidnight.In(loc).Format(time.DateOnly), 2)
}

func TestScoreQueueAndSyncState(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	if err := st.QueueDays(ctx, id, []string{"2026-10-20", "2026-10-21"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.PendingDays(ctx, id); len(p) != 2 || p[0] != "2026-10-20" {
		t.Fatalf("pending: %v", p)
	}
	// A computation that started before the queueing does not finish it.
	if _, ok, err := st.MarkScored(ctx, id, "2026-10-20", before); err != nil || ok {
		t.Fatalf("started before: %v %v", ok, err)
	}
	queued, ok, err := st.MarkScored(ctx, id, "2026-10-20", time.Now())
	if err != nil || !ok || queued.Before(before) {
		t.Fatalf("mark: %v %v %v", queued, ok, err)
	}
	if _, ok, _ := st.MarkScored(ctx, id, "2026-10-20", time.Now()); ok {
		t.Fatal("marked once")
	}
	if p, _ := st.PendingDays(ctx, id); len(p) != 1 || p[0] != "2026-10-21" {
		t.Fatalf("pending after: %v", p)
	}
	if err := st.QueueDays(ctx, id, []string{"2026-10-20"}); err != nil { // a new sync touches it again
		t.Fatal(err)
	}
	if p, _ := st.PendingDays(ctx, id); len(p) != 2 {
		t.Fatalf("pending again: %v", p)
	}
	if sec, err := st.ExpectedScoreSec(ctx); err != nil || sec != DefaultExpectedSec {
		t.Fatalf("too few to know: %d %v", sec, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO score_queue (user_id, day, queued_at, scored_at)
		SELECT $1, d::date, now() - interval '30 seconds', now() - interval '30 seconds' + (n || ' seconds')::interval
		FROM generate_series(1, 10) n, LATERAL (SELECT '2026-09-' || lpad(n::text, 2, '0') AS d) x`, id); err != nil {
		t.Fatal(err)
	}
	if sec, err := st.ExpectedScoreSec(ctx); err != nil || sec != 10 {
		t.Fatalf("p95 of 1..10 s: %d %v", sec, err)
	}

	// The sync state: last device, newest records, pending, the resync request.
	dev := uuid.New()
	if err := st.TouchDevice(ctx, id, dev, "iPhone", nil, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertSources(ctx, id, []SourceSeen{{Name: "Watch", Kind: model.KindHR, LastSeen: now}}); err != nil {
		t.Fatal(err)
	}
	if err := st.RequestResync(ctx, id); err != nil {
		t.Fatal(err)
	}
	s, err := st.SyncStateOf(ctx, id, "2026-10-21")
	if err != nil || s.LastSyncAt == nil || s.LastSyncDevice == nil || *s.LastSyncDevice != "iPhone" ||
		!s.Latest[model.KindHR].Equal(now) || len(s.Pending) != 2 || s.ResyncAt == nil || s.TodayScoredAt != nil {
		t.Fatalf("sync state: %+v %v", s, err)
	}
	if has, _ := st.HasData(ctx, id); !has {
		t.Fatal("has data")
	}

	// Another account on the same device: the hint's source.
	other := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: other, Provider: "apple"}); err != nil {
		t.Fatal(err)
	}
	if has, _ := st.HasData(ctx, other); has {
		t.Fatal("a new account has no data")
	}
	if p, last, found, err := st.OtherAccountOnDevice(ctx, other, dev); err != nil || !found || p != nil || last.IsZero() {
		t.Fatalf("the other account on the device: %v %v %v %v", p, last, found, err)
	}
	if _, _, found, _ := st.OtherAccountOnDevice(ctx, other, uuid.New()); found {
		t.Fatal("an unknown device")
	}
	if err := st.PruneScoreQueue(ctx); err != nil {
		t.Fatal(err)
	}
}

// Identical re-sends are neither rewritten nor counted (ignored.duplicate).
func TestUpsertCountsOnlyChanges(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	s := model.Sample{Type: model.SampleSteps, Start: now, End: now, Value: 10, Source: "iPhone"}
	for k, c := range []struct {
		sample model.Sample
		want   int
	}{{s, 1}, {s, 0}, {model.Sample{Type: s.Type, Start: now, End: now, Value: 11, Source: "iPhone"}, 1}} {
		if n, err := st.UpsertSamples(ctx, id, []model.Sample{c.sample}); err != nil || n != c.want {
			t.Errorf("sample %d: %d %v, want %d", k, n, err, c.want)
		}
	}
	w := model.Workout{ID: uuid.New(), Activity: "running", Start: now.Add(-time.Hour), End: now, Source: "Watch"}
	for k, want := range []int{1, 0} {
		if n, err := st.UpsertWorkouts(ctx, id, []model.Workout{w}); err != nil || n != want {
			t.Errorf("workout %d: %d %v, want %d", k, n, err, want)
		}
	}
	kcal := 300.0
	w.EnergyKcal = &kcal
	if n, _ := st.UpsertWorkouts(ctx, id, []model.Workout{w}); n != 1 {
		t.Errorf("a changed workout counts: %d", n)
	}
}
