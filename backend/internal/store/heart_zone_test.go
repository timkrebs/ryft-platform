package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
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
	row := ScoreRow{HeartZoneGrant: u.Consent, LocalToday: "2026-12-09", DailyScore: model.DailyScore{
		Day: day, Details: map[string]any{"heart_zone_minutes": 60, "hr_minutes_awake": 300, "hr_minutes": 500},
	}}
	for _, want := range []bool{true, false} {
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
		z, a, all := dayKeys(t, pool, user, day)
		if (z != nil) != want || (a != nil) != want || all != 500 {
			t.Fatalf("local window: want both keys present %t and ordinary minutes preserved", want)
		}
		now = now.Add(time.Minute) // same pass and same UTC date; local today advanced
	}
}
