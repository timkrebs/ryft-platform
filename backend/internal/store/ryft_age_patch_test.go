package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func patchOf(t *testing.T, body string) model.UserPatch {
	t.Helper()
	var p model.UserPatch
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// D336 (review S-S1): a PATCH that changes sex, weight_kg or birth_year (a clear included) deletes all of the
// account's weekly rows in its transaction; one that changes none of them leaves the rows alone.
func TestUpdateUserErasesAgeWeeksOnlyOnAChange(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	// The consent that names the profile body lets sex and weight be set (D306).
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	maxHR := 190
	if _, err := st.UpdateUser(ctx, user, patchOf(t, `{"birth_year":2000,"sex":"female","weight_kg":70}`), &maxHR); err != nil {
		t.Fatal(err)
	}
	weeks := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, tc := range []struct {
		name, body string
		erased     bool
	}{
		{"timezone only", `{"tz":"UTC"}`, false},
		{"goal only", `{"goal":"endurance"}`, false},
		{"the same sex", `{"sex":"female"}`, false},
		{"another sex", `{"sex":"male"}`, true},
		{"sex cleared", `{"sex":null}`, true},
		{"sex cleared again", `{"sex":null}`, false},
		{"sex set", `{"sex":"female"}`, true},
		{"the same weight", `{"weight_kg":70}`, false},
		{"another weight", `{"weight_kg":71}`, true},
		{"weight cleared", `{"weight_kg":null}`, true},
		{"weight cleared again", `{"weight_kg":null}`, false},
		{"the same birth year", `{"birth_year":2000}`, false},
		{"another birth year", `{"birth_year":1999}`, true},
	} {
		seedAgeWeek(t, pool, user, "2026-11-29")
		seedAgeWeek(t, pool, user, "2026-11-22")
		if _, err := st.UpdateUser(ctx, user, patchOf(t, tc.body), &maxHR); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		want := 2
		if tc.erased {
			want = 0
		}
		if got := weeks(); got != want {
			t.Fatalf("%s: %d weeks left, want %d", tc.name, got, want)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM ryft_age_weeks WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
	}
}

// D336: the same manual weight entered again only moves its time, so the weeks stay, unless the re-entry overtakes a
// newer HealthKit weigh-in of another value (sync.fitness_types on): the weight the weeks use then changes. The request
// times are fixed: TestUpdateUserErasesAgeWeeksOnlyOnAChange raced the clock there (its first PATCH and "the same
// weight" a second apart erased the weeks), and this fails on every run without the rule.
func TestUpdateUserSameWeightLaterKeepsAgeWeeks(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	maxHR := 190
	patch := func(at time.Duration, body string) {
		t.Helper()
		if _, err := st.UpdateUserAt(ctx, user, patchOf(t, body), &maxHR, start.Add(at), model.NamesProfileBody); err != nil {
			t.Fatal(err)
		}
	}
	healthKit := func(at time.Duration, kg float64) {
		t.Helper()
		id, when := uuid.New(), start.Add(at)
		if _, err := st.UpsertSamples(ctx, user, []model.Sample{{ID: &id, Type: model.SampleBodyMass,
			Start: when, End: when, Value: kg, Unit: "kg", Source: "Scale"}}); err != nil {
			t.Fatal(err)
		}
	}
	fitnessTypes := func() {
		t.Helper()
		if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	patch(0, `{"birth_year":2000,"sex":"female","weight_kg":70}`)
	for _, tc := range []struct {
		name   string
		before func()
		at     time.Duration
		erased bool
	}{
		{"an hour later", func() {}, time.Hour, false},
		{"over a newer HealthKit weight, sync.fitness_types off", func() { healthKit(2*time.Hour, 72) }, 3 * time.Hour, false},
		{"over a newer HealthKit weight of another value", func() { fitnessTypes(); healthKit(4*time.Hour, 72) }, 5 * time.Hour, true},
		{"over a newer HealthKit weight of the same tenth", func() { healthKit(6*time.Hour, 70.04) }, 7 * time.Hour, false},
		{"under a HealthKit weight that stays newer", func() { healthKit(9*time.Hour, 72) }, 8 * time.Hour, false},
		// A tie goes to the manual entry (scoring.CurrentWeighIn), so it overtakes the HealthKit 72 of the case above.
		{"at the same second as the HealthKit weight", func() {}, 9 * time.Hour, true},
	} {
		seedAgeWeek(t, pool, user, "2026-11-29")
		seedAgeWeek(t, pool, user, "2026-11-22")
		tc.before()
		patch(tc.at, `{"weight_kg":70}`)
		want := 2
		if tc.erased {
			want = 0
		}
		var got int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: %d weeks left, want %d", tc.name, got, want)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM ryft_age_weeks WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
	}
}

// D336: a birth year change also strips the two day keys of every day the new year fails, and nothing else. 2007
// is 19 in 2026 and 18 in 2025; 2008 is 18 in 2026.
func TestUpdateUserBirthYearStripsDayKeysItFails(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{user, other} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=1990 WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		for _, day := range []string{"2024-06-01", "2025-12-31", "2026-01-01", "2026-06-01"} {
			seedHeartZoneDay(t, pool, id, day)
		}
	}
	maxHR := 190
	days := func() []string { return heartZoneDays(t, pool)[user] }
	step := func(birth int, want ...string) {
		t.Helper()
		if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &birth}, &maxHR); err != nil {
			t.Fatal(err)
		}
		got := days()
		if len(got) != len(want) {
			t.Fatalf("birth year %d: day keys on %v, want %v", birth, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("birth year %d: day keys on %v, want %v", birth, got, want)
			}
		}
		if n := len(heartZoneDays(t, pool)[other]); n != 4 {
			t.Fatalf("another account's day keys were touched: %d", n)
		}
	}
	step(1990, "2024-06-01", "2025-12-31", "2026-01-01", "2026-06-01")
	step(2007, "2026-01-01", "2026-06-01") // 2025: 18, 2026: 19
	step(2007, "2026-01-01", "2026-06-01") // the same year: untouched
	step(2008)                             // 2026: 18
	var rest int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details->>'hr_minutes'='700'`, user).
		Scan(&rest); err != nil || rest != 4 {
		t.Fatalf("the strip leaves the day rows and their other values: %d %v", rest, err)
	}
	// Going back to an older year never puts a key back.
	step(1990)
}
