package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

// heartZoneStore wires the injected naming list the tests use and an account with a birth year.
func heartZoneStore(t *testing.T, birth *int) (*Store, *pgxpool.Pool, uuid.UUID, func(string) bool) {
	t.Helper()
	st, pool := testStore(t)
	st.ScoringNow = func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) }
	user := uuid.New()
	if _, err := st.EnsureUser(context.Background(), Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if birth != nil {
		if _, err := pool.Exec(context.Background(), `UPDATE users SET birth_year=$2 WHERE id=$1`, user, *birth); err != nil {
			t.Fatal(err)
		}
	}
	names, original := func(v string) bool { return v == "2026-11-28" }, namesRyftAge
	namesRyftAge = names
	t.Cleanup(func() { namesRyftAge = original })
	return st, pool, user, names
}

// dayKeys reads the two keys and the one key that is not consent-bound back from the stored row.
func dayKeys(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, day string) (zone, awake *int, all int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `SELECT (details->>'heart_zone_minutes')::int,
		(details->>'hr_minutes_awake')::int, (details->>'hr_minutes')::int
		FROM daily_scores WHERE user_id=$1 AND day=$2::date`, user, day).Scan(&zone, &awake, &all); err != nil {
		t.Fatal(err)
	}
	return zone, awake, all
}

func TestHeartZoneDetailsRequireTheSameNamingGrant(t *testing.T) {
	birth := 2000
	st, pool, user, names := heartZoneStore(t, &birth)
	ctx := context.Background()

	const day = "2026-11-29"
	row := ScoreRow{DailyScore: model.DailyScore{
		Day: day, Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500},
	}}
	write := func(want bool) {
		t.Helper()
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
		zone, awake, all := dayKeys(t, pool, user, day)
		if want && (zone == nil || *zone != 60 || awake == nil || *awake != 300) ||
			!want && (zone != nil || awake != nil) || all != 500 {
			t.Fatal("only the two consent-bound details should follow the grant")
		}
	}
	write(false)
	for _, version := range []string{"2026-11-26", "2026-11-28"} {
		if err := st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
		current, _, err := st.GetUser(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		row.HeartZoneGrant = current.Consent
		write(names(version))
	}
	// A later grant of the same version still cannot admit the older pass.
	for _, version := range []string{"2026-11-26", "2026-11-28"} {
		if err := st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
		write(false)
	}
}

// D336 (review S-B1): the keys are stored only for an adult by the day's own year, checked under the lock with the
// grant: year(day) − birth_year ≥ 19. Born 2007, 31 December 2025 is 18 (stripped) and 1 January 2026 is 19 (kept);
// born 2008, the whole of 2026 is 18; no birth year, nothing. Every other value of the row is stored as it is.
func TestHeartZoneDetailsRequireAnAdultByTheDaysYear(t *testing.T) {
	birth := 2007
	st, pool, user, _ := heartZoneStore(t, &birth)
	ctx := context.Background()
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	current, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	write := func(day string, want bool) {
		t.Helper()
		row := ScoreRow{HeartZoneGrant: current.Consent, DailyScore: model.DailyScore{
			Day: day, Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500},
		}}
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
		zone, awake, all := dayKeys(t, pool, user, day)
		if want != (zone != nil && *zone == 60 && awake != nil && *awake == 300) || (!want && (zone != nil || awake != nil)) || all != 500 {
			t.Fatalf("%s with birth year %d: keys kept = %v, want %v", day, birth, zone != nil, want)
		}
	}
	write("2025-12-31", false)
	write("2026-01-01", true)
	write("2026-11-29", true)
	// The birth year changes after the pass read it: the recheck under the lock reads the current one.
	if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=2008 WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	write("2026-11-29", false)
	write("2027-01-01", true) // 2027 − 2008 = 19
	if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=NULL WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	write("2027-01-01", false)
}

func TestHeartZoneWindowRecheckedAtLocalMidnight(t *testing.T) {
	birth := 1990
	st, pool, user, _ := heartZoneStore(t, &birth)
	ctx := t.Context()
	tz := "Europe/Berlin"
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: &tz}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 22, 59, 0, 0, time.UTC) // 23:59 local
	st.ScoringNow = func() time.Time { return now }
	day := now.AddDate(0, 0, -400).Format(time.DateOnly)
	version := ryftage.FirstZoneModel
	row := ScoreRow{HeartZoneGrant: u.Consent, LocalToday: "2026-12-09", DailyScore: model.DailyScore{
		Day: day, ModelVersion: &version, Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500},
	}}
	write := func(want bool) {
		t.Helper()
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
		z, a, all := dayKeys(t, pool, user, day)
		if want && (z == nil || *z != 60 || a == nil || *a != 300) ||
			!want && (z != nil || a != nil) || all != row.Details["hr_minutes"] {
			t.Fatal("rescore did not retain the permitted stored values and update ordinary minutes")
		}
	}
	write(true)
	now = now.Add(time.Minute)
	row.Details = map[string]any{"heart_zone_minutes": 5, "hr_minutes_awake": 10, "hr_minutes": 100}
	write(true) // midnight passed after computation: keep the original measurements
	row.HeartZoneKeep, row.HeartZoneGrant = u.Consent, nil
	row.Details = map[string]any{"hr_minutes": 101}
	write(true) // the whole pass ran on day 401
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	write(false)
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err = st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	row.HeartZoneKeep = u.Consent
	// A legacy withdrawal erased nothing. A rescore must not move these keys past the sweep's cutoff.
	seed := func(secondsAfterWithdrawal int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE daily_scores SET computed_at=(
			SELECT max(revoked_at) FROM consents WHERE user_id=$1 AND kind='health_processing'
			) + $3::int * interval '1 second',
			details=details || '{"heart_zone_minutes":60,"hr_minutes_awake":300}' WHERE user_id=$1 AND day=$2::date`,
			user, day, secondsAfterWithdrawal); err != nil {
			t.Fatal(err)
		}
	}
	seed(-1)
	write(false)
	seed(0)
	write(true) // equal to the cutoff passes the sweep's strict "before" comparison
	// Model an old row left behind with a birth year that no longer qualifies on its date.
	if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=2010 WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	write(false)
}

// Hold the conflict row so the scorer stops inside the upsert, after checking the current zone.
func TestHeartZoneTimezoneUpdateWaitsForScore(t *testing.T) {
	birth := 1990
	st, pool, user, _ := heartZoneStore(t, &birth)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	now := time.Date(2026, 12, 9, 23, 45, 0, 0, time.UTC)
	st.ScoringNow = func() time.Time { return now }
	tz := "UTC"
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: &tz}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	day := now.AddDate(0, 0, -400).Format(time.DateOnly)
	row := ScoreRow{HeartZoneGrant: u.Consent, DailyScore: model.DailyScore{
		Day: day, Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500},
	}}
	if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
		t.Fatal(err)
	}
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })
	if _, err := holder.Exec(ctx, `SELECT 1 FROM daily_scores WHERE user_id=$1 AND day=$2::date FOR UPDATE`, user, day); err != nil {
		t.Fatal(err)
	}
	row.Details["heart_zone_minutes"] = 61
	score := make(chan error, 1)
	go func() {
		_, err := st.UpsertDailyScore(ctx, user, row)
		score <- err
	}()
	waitForBlockedBackend(t, pool, "boundary score upsert", score)
	patcher := advisoryWaiterStore(t, pool)
	updated := make(chan error, 1)
	go func() {
		nextZone := "Europe/Berlin"
		_, err := patcher.UpdateUser(ctx, user, model.UserPatch{TZ: &nextZone}, nil)
		updated <- err
	}()
	waitForAdvisoryWaiter(t, ctx, pool, user, updated, "timezone patch returned without waiting for the scorer's lock")
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{score, updated} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	z, a, _ := dayKeys(t, pool, user, day)
	if z == nil || *z != 61 || a == nil || *a != 300 {
		t.Fatal("score did not commit under the original local date")
	}
}

func advisoryWaiterStore(t *testing.T, pool *pgxpool.Pool) *Store {
	t.Helper()
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["application_name"] = "consent-lock-waiter"
	worker, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(worker.Close)
	return New(worker)
}

// Each test has its own database. Only the worker pool has this application name.
func waitForAdvisoryWaiter(t *testing.T, ctx context.Context, pool *pgxpool.Pool, user uuid.UUID, done <-chan error, early string) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_stat_activity a USING (pid)
			WHERE a.datname=current_database() AND a.application_name='consent-lock-waiter'
			AND l.locktype='advisory' AND NOT l.granted AND l.classid=7419005
			AND l.objid=hashtext($1::text)::oid AND l.objsubid=2)`, user).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("%s: %v", early, err)
		case <-ctx.Done():
			t.Fatal("account advisory lock wait was not observed:", ctx.Err())
		case <-tick.C:
		}
	}
}

func TestHeartZoneRetentionModelFloor(t *testing.T) {
	birth := 1990
	st, pool, user, _ := heartZoneStore(t, &birth)
	ctx := t.Context()
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	day := st.ScoringNow().AddDate(0, 0, -401).Format(time.DateOnly)
	current := ryftage.FirstZoneModel
	row := ScoreRow{HeartZoneKeep: u.Consent, DailyScore: model.DailyScore{
		Day: day, ModelVersion: &current, Details: map[string]any{"hr_minutes": 100},
	}}
	for _, tc := range []struct {
		version string
		keep    bool
	}{{"2026.11.3", false}, {"2026.12.1", false}, {"2026.12.2", false}, {"2026.12.3", true}, {"2026.12.10", true}} {
		t.Run(tc.version, func(t *testing.T) {
			if _, err := pool.Exec(ctx, `INSERT INTO daily_scores(user_id,day,model_version,details)
				VALUES($1,$2::date,$3,'{"heart_zone_minutes":0,"hr_minutes_awake":30}')
				ON CONFLICT(user_id,day) DO UPDATE SET model_version=EXCLUDED.model_version, details=EXCLUDED.details`,
				user, day, tc.version); err != nil {
				t.Fatal(err)
			}
			if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
				t.Fatal(err)
			}
			z, a, all := dayKeys(t, pool, user, day)
			if tc.keep && (z == nil || *z != 0 || a == nil || *a != 30) || !tc.keep && (z != nil || a != nil) || all != 100 {
				t.Fatalf("incorrect retention for stored model %s", tc.version)
			}
		})
	}
}

func TestHeartZoneEmptyMeasurementAcrossMidnight(t *testing.T) {
	birth := 1990
	st, pool, user, _ := heartZoneStore(t, &birth)
	ctx := t.Context()
	tz := "Europe/Berlin"
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: &tz}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 12, 9, 22, 59, 0, 0, time.UTC)
	now := before
	st.ScoringNow = func() time.Time { return now }
	day := before.AddDate(0, 0, -400).Format(time.DateOnly)
	version := ryftage.FirstZoneModel
	row := ScoreRow{HeartZoneGrant: u.Consent, DailyScore: model.DailyScore{Day: day, ModelVersion: &version,
		Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500}}}
	if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
		t.Fatal(err)
	}
	row.Details = map[string]any{"hr_minutes": 25}
	for _, at := range []time.Time{before.Add(time.Minute), before} {
		now = at
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
		z, a, all := dayKeys(t, pool, user, day)
		if at.After(before) && (z == nil || *z != 60 || a == nil || *a != 300) {
			t.Fatal("empty day-400 computation erased the day-401 measurements")
		}
		if at.Equal(before) && (z != nil || a != nil) || all != 25 {
			t.Fatal("in-window empty computation should clear both keys and refresh ordinary minutes")
		}
	}
}
