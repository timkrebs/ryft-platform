package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

func seedAgeWeek(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, day string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO ryft_age_weeks
		(user_id, week_end, window_from, status, chronological_age, age, delta, confidence, valid_weeks, components, model_version, inputs_digest)
		VALUES ($1,$2::date,$2::date-90,'ok',30,29,-1,'high',5,'[]','2026.11.3',decode('00','hex'))`, user, day); err != nil {
		t.Fatal(err)
	}
}

func TestRyftAgeWeekLifecycle(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()
	birth, maxHR := 1996, 190
	for _, id := range []uuid.UUID{user, other} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateUser(ctx, id, model.UserPatch{BirthYear: &birth}, &maxHR); err != nil {
			t.Fatal(err)
		}
		if err := st.GrantConsent(ctx, id, "2026-11-28", nil); err != nil {
			t.Fatal(err)
		}
	}
	remaining := func(id uuid.UUID, want int) {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, id).Scan(&n); err != nil || n != want {
			t.Fatalf("got %d weeks, want %d: %v", n, want, err)
		}
	}
	const sunday = "2026-11-29"
	seedAgeWeek(t, pool, user, "2025-11-30")
	seedAgeWeek(t, pool, user, sunday)
	newBirth := 2008
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &newBirth}, &maxHR); err != nil {
		t.Fatal(err)
	}
	remaining(user, 0) // D336: a birth year change deletes every row, not only the weeks it fails
	seedAgeWeek(t, pool, user, sunday)
	seedAgeWeek(t, pool, other, sunday)
	for _, dry := range []bool{true, false} {
		merged, err := st.MergeUsers(ctx, other, user, dry)
		if err != nil {
			t.Fatal(err)
		}
		var counted bool
		for _, row := range merged.Tables {
			if row.Table == "ryft_age_weeks" {
				counted = row.Dropped == 1 && row.Moved == 0 && row.Rule == "derived"
			}
		}
		if !counted {
			t.Fatal("merge did not count the dropped derived week")
		}
		if dry {
			remaining(other, 1)
		} else {
			remaining(other, 0)
		}
		remaining(user, 1)
	}
	seedHeartZoneDay(t, pool, user, "2026-11-28")
	seedHeartZoneDay(t, pool, user, "2026-11-29")
	bystander := uuid.New() // `other` is gone: the merge erased it
	if _, err := st.EnsureUser(ctx, Identity{ID: bystander}); err != nil {
		t.Fatal(err)
	}
	seedHeartZoneDay(t, pool, bystander, "2026-11-29")
	// D336: a withdrawal erases the weeks and strips both day keys, in its transaction, and nobody else's.
	for range 2 { // idempotent
		if err := st.RevokeConsent(ctx, user); err != nil {
			t.Fatal(err)
		}
		remaining(user, 0)
		if got := heartZoneDays(t, pool); len(got) != 1 || len(got[bystander]) != 1 {
			t.Fatalf("a withdrawal strips only the day keys of its account: %v", got)
		}
		var rest int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details->>'hr_minutes'='700'`, user).
			Scan(&rest); err != nil || rest != 2 {
			t.Fatalf("a withdrawal leaves the rest of the day rows: %d %v", rest, err)
		}
	}
	seedAgeWeek(t, pool, user, sunday)
	for range 2 {
		if err := st.SweepRyftAgeWeeks(ctx); err != nil {
			t.Fatal(err)
		}
		remaining(user, 0)
	}
}

func TestRyftAgeSweepKeepsOnlyEligibleWeeks(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	adult, missing, oldPolicy := uuid.New(), uuid.New(), uuid.New()
	for _, user := range []uuid.UUID{adult, missing, oldPolicy} {
		if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
			t.Fatal(err)
		}
		policy := "2026-11-28"
		if user == oldPolicy {
			policy = "2026-11-26"
		}
		if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
			t.Fatal(err)
		}
		if user != missing {
			// 2007: 19 in 2026, 18 in 2025 (D336: the rule is year − birth year ≥ 19, by the row's own year).
			if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=2007 WHERE id=$1`, user); err != nil {
				t.Fatal(err)
			}
		}
		seedAgeWeek(t, pool, user, "2026-11-29")
		seedAgeWeek(t, pool, user, "2025-11-30")
		seedHeartZoneDay(t, pool, user, "2025-12-31")
		seedHeartZoneDay(t, pool, user, "2026-01-01")
	}
	// An adult born in 2008 is 18 for the whole of 2026: nothing of 2026 is admitted.
	young := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: young}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, young, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=2008 WHERE id=$1`, young); err != nil {
		t.Fatal(err)
	}
	seedAgeWeek(t, pool, young, "2026-11-29")
	seedHeartZoneDay(t, pool, young, "2026-01-01")
	for range 2 {
		if err := st.sweepRyftAgeWeeks(ctx, []string{"2026-11-28"}, ageSweepBatch); err != nil {
			t.Fatal(err)
		}
		var user uuid.UUID
		var week string
		var count int
		if err := pool.QueryRow(ctx, `SELECT user_id, week_end::text, count(*) OVER () FROM ryft_age_weeks`).
			Scan(&user, &week, &count); err != nil || user != adult || week != "2026-11-29" || count != 1 {
			t.Fatalf("sweep dropped an eligible week or retained an ineligible week: %v", err)
		}
		// The day keys follow the same rule by the day's year; the rest of details stays.
		if got := heartZoneDays(t, pool); len(got) != 1 || got[adult] == nil || len(got[adult]) != 1 || got[adult][0] != "2026-01-01" {
			t.Fatalf("sweep must keep only the adult's 2026 day keys: %v", got)
		}
		var kept int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE details->>'hr_minutes' = '700'`).Scan(&kept); err != nil || kept != 7 {
			t.Fatalf("the strip must leave the other details (got %d): %v", kept, err)
		}
	}
}

// seedHeartZoneDay stores a day row with both D334 keys and one other details key.
func seedHeartZoneDay(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, day string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO daily_scores (user_id, day, details)
		VALUES ($1,$2::date,'{"heart_zone_minutes":40,"hr_minutes_awake":300,"hr_minutes":700}')
		ON CONFLICT (user_id, day) DO UPDATE SET details=EXCLUDED.details`, user, day); err != nil {
		t.Fatal(err)
	}
}

// heartZoneDays lists, per account, the days that still hold either key (oldest first).
func heartZoneDays(t *testing.T, pool *pgxpool.Pool) map[uuid.UUID][]string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT user_id, day::text FROM daily_scores
		WHERE details ?| array['heart_zone_minutes','hr_minutes_awake'] ORDER BY day`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var user uuid.UUID
		var day string
		if err := rows.Scan(&user, &day); err != nil {
			t.Fatal(err)
		}
		out[user] = append(out[user], day)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRyftAgeWriteRechecksAndUpsertsOnlyChangedWeeks(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	birth, maxHR := 1996, 190
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &birth}, &maxHR); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	current, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	const day = "2026-11-29"
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	row := AgeWeekRow{RyftAgeWeek: model.RyftAgeWeek{
		WeekEnd: day, WindowFrom: "2026-08-31", Status: "ok", ChronologicalAge: 30, Age: 29, Delta: -1,
		Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.11.3", ComputedAt: now,
	}, Digest: []byte{1}}
	basis, err := ageProfileOf(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	in := AgeWrite{User: user, Grant: current.Consent, BirthYear: birth, Basis: basis, NamesAge: model.NamesProfileBody, Weeks: []AgeWeekRow{row}, KeepFrom: day}
	for _, change := range []bool{false, false, true} {
		in.Weeks[0].ComputedAt = in.Weeks[0].ComputedAt.Add(time.Minute)
		want := now.Add(time.Minute)
		if change {
			in.Weeks[0].Digest = []byte{2}
			want = in.Weeks[0].ComputedAt
		}
		if err := st.SaveRyftAgeWeeks(ctx, in); err != nil {
			t.Fatal(err)
		}
		var at time.Time
		if err := pool.QueryRow(ctx, `SELECT computed_at FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&at); err != nil || !at.Equal(want) {
			t.Fatalf("unexpected computed_at: %v", err)
		}
	}
	// I-B1: only the components differ (the fitness part followed a changed profile; the digest and the model are the
	// same): the row is rewritten, and a repeat of the same save is a no-op again.
	componentYears := func() (years string, at time.Time) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT components->0->>'years', computed_at FROM ryft_age_weeks WHERE user_id=$1`, user).
			Scan(&years, &at); err != nil {
			t.Fatal(err)
		}
		return years, at
	}
	in.Weeks[0].Components[0].Years = 0.25
	in.Weeks[0].ComputedAt = in.Weeks[0].ComputedAt.Add(time.Minute)
	if err := st.SaveRyftAgeWeeks(ctx, in); err != nil {
		t.Fatal(err)
	}
	years, at := componentYears()
	if years != "0.25" || !at.Equal(in.Weeks[0].ComputedAt) {
		t.Fatalf("a fitness-only change must rewrite the row: years %s, computed_at %v", years, at)
	}
	stored := at
	in.Weeks[0].ComputedAt = in.Weeks[0].ComputedAt.Add(time.Minute)
	if err := st.SaveRyftAgeWeeks(ctx, in); err != nil {
		t.Fatal(err)
	}
	if years, at = componentYears(); years != "0.25" || !at.Equal(stored) {
		t.Fatalf("the same components must leave the row alone: years %s, computed_at %v", years, at)
	}
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	if _, err := lock.Exec(ctx, lockApply, user); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRyftAgeWeeks(ctx, in); !errors.Is(err, ErrAgeBusy) {
		t.Fatalf("held apply lock: %v", err)
	}
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	in.BirthYear--
	if err := st.SaveRyftAgeWeeks(ctx, in); !errors.Is(err, ErrAgeBirthYearChanged) {
		t.Fatalf("wrong birth year: %v", err)
	}
	in.BirthYear++
	in.Weeks[0].Age = 17.12345
	in.Weeks[0].Digest = []byte{3}
	if err := st.SaveRyftAgeWeeks(ctx, in); err == nil || strings.Contains(err.Error(), "17.12345") {
		t.Fatalf("expected a value-free store error: %v", err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRyftAgeWeeks(ctx, in); !errors.Is(err, ErrAgeConsentChanged) {
		t.Fatalf("withdrawn grant: %v", err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRyftAgeWeeks(ctx, in); !errors.Is(err, ErrAgeConsentChanged) {
		t.Fatalf("the old grant must stay refused after re-grant: %v", err)
	}
}

// I-B2 (S-S1): a PATCH of sex or weight between the snapshot and the save erased the weeks; the save, computed from
// the snapshot, is refused under lockApply and does not write them back.
func TestRyftAgeSaveRechecksSexAndWeight(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	maxHR := 190
	if _, err := st.UpdateUser(ctx, user, patchOf(t, `{"birth_year":1996,"sex":"female","weight_kg":70}`), &maxHR); err != nil {
		t.Fatal(err)
	}
	const day = "2026-11-29"
	// snapshot is what the route holds after its read: the grant and the profile as they were.
	snapshot := func() AgeWrite {
		t.Helper()
		current, _, err := st.GetUser(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		basis, err := ageProfileOf(ctx, pool, user)
		if err != nil {
			t.Fatal(err)
		}
		row := AgeWeekRow{RyftAgeWeek: model.RyftAgeWeek{
			WeekEnd: day, WindowFrom: "2026-08-31", Status: "ok", ChronologicalAge: 30, Age: 29, Delta: -1,
			Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.11.3",
			ComputedAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
		}, Digest: []byte{1}}
		return AgeWrite{User: user, Grant: current.Consent, BirthYear: 1996, Basis: basis, NamesAge: model.NamesProfileBody,
			Weeks: []AgeWeekRow{row}, KeepFrom: day}
	}
	weeks := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, tc := range []struct{ name, patch string }{
		{"weight cleared", `{"weight_kg":null}`},
		{"weight set", `{"weight_kg":72}`},
		{"sex cleared", `{"sex":null}`},
		{"sex set", `{"sex":"male"}`},
	} {
		held := snapshot()
		if _, err := st.UpdateUser(ctx, user, patchOf(t, tc.patch), &maxHR); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := st.SaveRyftAgeWeeks(ctx, held); !errors.Is(err, ErrAgeProfileChanged) || weeks() != 0 {
			t.Fatalf("%s: the save of an older snapshot must be refused and write nothing: %v, %d weeks", tc.name, err, weeks())
		}
		if err := st.SaveRyftAgeWeeks(ctx, snapshot()); err != nil || weeks() != 1 {
			t.Fatalf("%s: a snapshot read after the PATCH saves: %v, %d weeks", tc.name, err, weeks())
		}
		if _, err := pool.Exec(ctx, `DELETE FROM ryft_age_weeks WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveRyftAgeWeeks(ctx, AgeWrite{User: user, Grant: snapshot().Grant, BirthYear: 1996, NamesAge: model.NamesProfileBody,
		Weeks: snapshot().Weeks, KeepFrom: day}); !errors.Is(err, ErrAgeProfileChanged) {
		t.Fatalf("a save without its snapshot's profile must be refused: %v", err)
	}
}

// I-B3: a tick sweeps at most its limit of accounts, each one fully; a swept account no longer matches, so the next
// tick takes the rest, and a tick that finds nothing writes nothing.
func TestRyftAgeSweepIsBoundedPerTick(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	var users []uuid.UUID
	for range 5 {
		user := uuid.New()
		users = append(users, user)
		if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
			t.Fatal(err)
		}
		seedAgeWeek(t, pool, user, "2026-11-29") // no birth year, no consent: nothing may stay
		seedHeartZoneDay(t, pool, user, "2026-11-28")
	}
	left := func() (weeks, days int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id = ANY($1)`, users).Scan(&weeks); err != nil {
			t.Fatal(err)
		}
		for user, got := range heartZoneDays(t, pool) {
			if slices.Contains(users, user) {
				days += len(got)
			}
		}
		return weeks, days
	}
	for _, want := range []int{3, 1, 0, 0} {
		if err := st.sweepRyftAgeWeeks(ctx, []string{"2026-11-28"}, 2); err != nil {
			t.Fatal(err)
		}
		if weeks, days := left(); weeks != want || days != want {
			t.Fatalf("%d weeks and %d day keys left, want %d of each", weeks, days, want)
		}
	}
}

// I-B3: a sweep that is out of time says so, without a value, and the next tick goes on.
func TestRyftAgeSweepReportsItsDeadline(t *testing.T) {
	st, _ := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := st.sweepRyftAgeWeeks(ctx, nil, ageSweepBatch)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "ran out of time") {
		t.Fatalf("got %v", err)
	}
}

// I-B8: the sweep puts the account into currentConsentSQL by replacing its one `$1`; a second one (or none) would
// leave the replacement half done.
func TestCurrentConsentSQLHoldsItsUserParameterOnce(t *testing.T) {
	if n := strings.Count(currentConsentSQL, "$1"); n != 1 {
		t.Fatalf("currentConsentSQL holds $1 %d times; the sweep's replacement needs exactly one", n)
	}
	cutoff := ageCutoffSQL("$2", "$3")
	if strings.Contains(cutoff, "$1") || strings.Count(cutoff, "user_id=u.id") != 1 {
		t.Fatalf("the cutoff must take the account from the enclosing users row only: %s", cutoff)
	}
}
