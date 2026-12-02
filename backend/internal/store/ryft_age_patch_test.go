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

// D348 (the architect's review of #303, item 1): a weight PATCH erases the weeks exactly when the weight they use
// changes to the tenth: the current reading (scoring.CurrentWeighIn of the manual entry and, with sync.fitness_types on,
// the newest Apple Health weigh-in). A set, a re-send or a replacement that leaves that weight as it was keeps them; a
// clear of a manual entry always erases (the weeks may hold values derived from it). An erase advances age_rev. Each
// case is a fresh account; its steps run before the weeks are seeded, its PATCH after.
func TestUpdateUserWeightErasesAgeWeeksOnlyWhenTheUsedWeightChanges(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	start := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	maxHR := 190
	type step struct {
		at       time.Duration
		manual   string  // a PATCH body, or "" for an Apple Health weigh-in
		healthKG float64 // the weigh-in's value
	}
	set := func(at time.Duration, body string) step { return step{at: at, manual: body} }
	health := func(at time.Duration, kg float64) step { return step{at: at, healthKG: kg} }
	for _, tc := range []struct {
		name    string
		flagOff bool
		steps   []step
		patch   step
		erased  bool
	}{
		// The review's case: no manual weight, Apple Health 70.0; 70.04 is stored as 70.0.
		{"a first manual weight equal to the Health one", false,
			[]step{health(time.Hour, 70)}, set(2*time.Hour, `{"weight_kg":70.04}`), false},
		// A clear always erases (the architect's narrow review of #303): weeks saved with the manual 80 hold values
		// derived from it, though the newer Health 70 leaves the used weight as it was.
		{"a manual weight cleared under a newer Health weight", false,
			[]step{set(time.Hour, `{"weight_kg":80}`), health(2*time.Hour, 70)}, set(3*time.Hour, `{"weight_kg":null}`), true},
		{"a manual weight cleared over the same Health weight", false,
			[]step{health(time.Hour, 70), set(2*time.Hour, `{"weight_kg":70}`)}, set(3*time.Hour, `{"weight_kg":null}`), true},
		{"a manual weight sent again", false,
			[]step{health(time.Hour, 70), set(2*time.Hour, `{"weight_kg":72}`)}, set(3*time.Hour, `{"weight_kg":72}`), false},
		{"a weight cleared with no manual entry", false,
			[]step{health(time.Hour, 70)}, set(2*time.Hour, `{"weight_kg":null}`), false},
		{"a manual weight replaced by the Health one's value", false,
			[]step{set(time.Hour, `{"weight_kg":72}`), health(2*time.Hour, 70)}, set(3*time.Hour, `{"weight_kg":70}`), false},
		{"a manual weight replaced under a newer Health weight", false,
			[]step{set(time.Hour, `{"weight_kg":72}`), health(3*time.Hour, 70)}, set(2*time.Hour, `{"weight_kg":74}`), false},
		{"a first manual weight of another value", false,
			[]step{health(time.Hour, 70)}, set(2*time.Hour, `{"weight_kg":72}`), true},
		{"a manual weight cleared over another Health weight", false,
			[]step{health(time.Hour, 70), set(2*time.Hour, `{"weight_kg":72}`)}, set(3*time.Hour, `{"weight_kg":null}`), true},
		{"a manual weight replaced by another value", false,
			[]step{health(time.Hour, 70), set(2*time.Hour, `{"weight_kg":72}`)}, set(3*time.Hour, `{"weight_kg":74}`), true},
		{"a manual weight overtaking another Health weight", false,
			[]step{set(time.Hour, `{"weight_kg":72}`), health(2*time.Hour, 70)}, set(3*time.Hour, `{"weight_kg":74}`), true},
		{"a first manual weight, sync.fitness_types off", true,
			[]step{health(time.Hour, 70)}, set(2*time.Hour, `{"weight_kg":70}`), true},
		{"a manual weight cleared, sync.fitness_types off", true,
			[]step{health(time.Hour, 70), set(2*time.Hour, `{"weight_kg":70}`)}, set(3*time.Hour, `{"weight_kg":null}`), true},
	} {
		user := uuid.New()
		if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
			t.Fatal(err)
		}
		if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
			t.Fatal(err)
		}
		allow := []uuid.UUID{user}
		if tc.flagOff {
			allow = nil
		}
		if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: allow}); err != nil {
			t.Fatal(err)
		}
		run := func(s step) {
			t.Helper()
			if s.manual != "" {
				if _, err := st.UpdateUserAt(ctx, user, patchOf(t, s.manual), &maxHR, start.Add(s.at), model.NamesProfileBody); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				return
			}
			id, when := uuid.New(), start.Add(s.at)
			if _, err := st.UpsertSamples(ctx, user, []model.Sample{{ID: &id, Type: model.SampleBodyMass,
				Start: when, End: when, Value: s.healthKG, Unit: "kg", Source: "Scale"}}); err != nil {
				t.Fatal(err)
			}
		}
		run(set(0, `{"birth_year":2000,"sex":"female"}`))
		for _, s := range tc.steps {
			run(s)
		}
		seedAgeWeek(t, pool, user, "2026-11-29")
		seedAgeWeek(t, pool, user, "2026-11-22")
		rev := func() int64 {
			t.Helper()
			var r int64
			if err := pool.QueryRow(ctx, `SELECT age_rev FROM users WHERE id=$1`, user).Scan(&r); err != nil {
				t.Fatal(err)
			}
			return r
		}
		revBefore := rev()
		run(tc.patch)
		want, wantRev := 2, revBefore
		if tc.erased {
			want, wantRev = 0, revBefore+1
		}
		var got int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %d weeks left, want %d", tc.name, got, want)
		}
		if r := rev(); r != wantRev {
			t.Errorf("%s: age_rev %d, want %d", tc.name, r, wantRev)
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

func TestWeightPatchUsesWeighInEligibleAfterApplyLock(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	seedAgeWeek(t, pool, user, "2026-11-29")
	before, err := ageProfileOf(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	holder := holdApplyLock(t, pool, user)
	at := time.Now().Add(-time.Hour)
	p := patchOf(t, `{"weight_kg":70}`)
	done := make(chan error, 1)
	go func() {
		_, err := st.UpdateUserAt(ctx, user, p, nil, at, model.NamesProfileBody)
		done <- err
	}()
	waitForApplyLockWaiter(t, pool, done)
	// The PATCH has started its transaction. Store a weigh-in that is still in the future, then
	// hold the lock until the database clock passes it.
	var eligible time.Time
	if err := holder.QueryRow(ctx, `SELECT clock_timestamp() + interval '200 milliseconds'`).Scan(&eligible); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{{
		Type: model.SampleBodyMass, Start: eligible, End: eligible, Value: 70, Unit: "kg", Source: "scale",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_sleep(GREATEST(0, EXTRACT(EPOCH FROM $1::timestamptz - clock_timestamp())))`, eligible); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after, err := ageProfileOf(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	n := countRows(t, pool, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user)
	if n != 1 || after.rev != before.rev {
		t.Fatalf("kept %d weeks, age revision delta=%d; want 1 week and delta=0", n, after.rev-before.rev)
	}
}
