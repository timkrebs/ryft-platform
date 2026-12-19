package store

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

func seedAgeWeek(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, day string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO ryft_age_weeks
		(user_id, week_end, window_from, status, chronological_age, age, delta, confidence, valid_weeks, components, model_version, inputs_digest)
		VALUES ($1,$2::date,$2::date-90,'ok',30,29,-1,'high',5,'[]','2026.11.3',decode('00','hex'))`, user, day); err != nil {
		t.Fatal(err)
	}
}

// saveAge saves with the window of these tests unless the write names one: End 2026-11-30, Through KeepFrom.
func saveAge(t *testing.T, st *Store, in AgeWrite) error {
	t.Helper()
	if in.End.IsZero() {
		in.End = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	}
	if in.Through == "" {
		in.Through = in.KeepFrom
	}
	_, err := st.SaveRyftAgeWeeks(context.Background(), in)
	return err
}

// Codex round 1 (#293): the save runs on every answer, also with no week due. Under lockApply it refuses a grant
// withdrawn after the read, a birth year that now fails the adult rule and one corrected since the read, and it
// answers with the weeks committed in its own transaction.
func TestRyftAgeSaveRechecksWithoutDueWeeksAndReturnsCommittedHistory(t *testing.T) {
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
	write := func() AgeWrite {
		t.Helper()
		current, _, err := st.GetUser(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		basis, err := ageProfileOf(ctx, pool, user)
		if err != nil {
			t.Fatal(err)
		}
		return AgeWrite{User: user, Grant: current.Consent, BirthYear: birth, Basis: basis, NamesAge: model.NamesProfileBody,
			KeepFrom: "2025-12-07", Through: "2026-11-29", End: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)}
	}
	due := write()
	due.Weeks = []AgeWeekRow{{RyftAgeWeek: model.RyftAgeWeek{
		WeekEnd: "2026-11-29", WindowFrom: "2026-08-31", Status: "ok", ChronologicalAge: 30, Age: 29.04, Delta: -0.96,
		Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.11.3",
		ComputedAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
	}, Digest: []byte{1}}}
	history, err := st.SaveRyftAgeWeeks(ctx, due)
	if err != nil || len(history) != 1 || history[0].WeekEnd != "2026-11-29" || history[0].Age != 29.04 {
		t.Fatalf("a save answers with its committed week: %v %+v", err, history)
	}
	// Nothing due: no write, the same committed history, read under the lock.
	if history, err = st.SaveRyftAgeWeeks(ctx, write()); err != nil || len(history) != 1 {
		t.Fatalf("a read with no week due answers with the stored week: %v %d", err, len(history))
	}
	held := write()
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if history, err = st.SaveRyftAgeWeeks(ctx, held); !errors.Is(err, ErrAgeConsentChanged) || history != nil {
		t.Fatalf("a withdrawal after the read, no week due: %v %d", err, len(history))
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	held = write()
	minor := 2010
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &minor}, &maxHR); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveRyftAgeWeeks(ctx, held); !errors.Is(err, ErrAgeNotAdult) {
		t.Fatalf("a birth year that fails the rule after the read: %v", err)
	}
	older := 1990
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &older}, &maxHR); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveRyftAgeWeeks(ctx, held); !errors.Is(err, ErrAgeBirthYearChanged) {
		t.Fatalf("a birth year corrected after the read: %v", err)
	}
}

// 2026-12-17: a read during a history sync lost the lock wait to the sync's apply and answered 503. The save now
// tries once more after a pause: a lock released in the pause is saved; a withdrawal that commits in the pause refuses
// the second try (it rechecks the grant under the lock, class 1); a newer read saved in the pause is never overwritten
// or deleted by the older second try, and an older one is (both orders, class 2); a deadline with no room for a second
// wait answers busy at once, never a timeout; and a lock timeout after the apply lock (a table lock) is a store error,
// not busy. A lock held through both waits stays ErrAgeBusy (TestRyftAgeWriteRechecksAndUpsertsOnlyChangedWeeks).
func TestRyftAgeSaveTriesOnceMoreAfterLosingTheLockWait(t *testing.T) {
	st, pool := testStore(t)
	st.agePause = func() time.Duration { return 2 * ageLockWait } // the test acts inside the pause, not against a clock
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	birth, maxHR := 1996, 190
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &birth}, &maxHR); err != nil {
		t.Fatal(err)
	}
	grant := func() {
		t.Helper()
		if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	const week = "2026-11-29"
	at := func(minute int) time.Time { return time.Date(2026, 11, 30, 12, minute, 0, 0, time.UTC) }
	write := func(readAt time.Time, digest byte) AgeWrite {
		t.Helper()
		current, _, err := st.GetUser(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		basis, err := ageProfileOf(ctx, pool, user)
		if err != nil {
			t.Fatal(err)
		}
		return AgeWrite{User: user, Grant: current.Consent, BirthYear: birth, Basis: basis, NamesAge: model.NamesProfileBody,
			KeepFrom: "2025-12-07", Through: week, End: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), ReadAt: readAt,
			Weeks: []AgeWeekRow{{RyftAgeWeek: model.RyftAgeWeek{
				WeekEnd: week, WindowFrom: "2026-08-31", Status: "ok", ChronologicalAge: 30, Age: 29.04, Delta: -0.96,
				Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.11.3",
				ComputedAt: readAt,
			}, Digest: []byte{digest}}}}
	}
	// deletion is a read that found no age for the week any more: it deletes it.
	deletion := func(readAt time.Time) AgeWrite {
		in := write(readAt, 0)
		in.Weeks, in.Delete = nil, []string{week}
		return in
	}
	stored := func() []byte {
		t.Helper()
		var digest []byte
		err := pool.QueryRow(ctx, `SELECT inputs_digest FROM ryft_age_weeks WHERE user_id=$1 AND week_end=$2::date`, user, week).Scan(&digest)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	hold := func() pgx.Tx {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(ctx) })
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	waiting := func() bool {
		t.Helper()
		var w bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory' AND NOT granted
			AND classid=7419005 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`).Scan(&w); err != nil {
			t.Fatal(err)
		}
		return w
	}
	type result struct {
		err     error
		history []AgeWeekRow
	}
	// save starts the save against a held lock. It returns once the first lock wait has begun and, with pause, once
	// it has ended again: the save is then in its pause (or returned without one).
	save := func(sctx context.Context, in AgeWrite, pause bool) <-chan result {
		t.Helper()
		done := make(chan result, 1)
		go func() {
			history, err := st.SaveRyftAgeWeeks(sctx, in)
			done <- result{err, history}
		}()
		for _, want := range []bool{true, false} {
			if !want && !pause {
				break
			}
			for deadline := time.Now().Add(5 * time.Second); waiting() != want; time.Sleep(2 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("the save's lock wait never reached %t", want)
				}
			}
		}
		return done
	}
	release := func(held pgx.Tx) {
		t.Helper()
		if err := held.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// A lock released in the pause: the second try saves.
	held := hold()
	done := save(ctx, write(at(0), 1), true)
	release(held)
	if r := <-done; r.err != nil || len(r.history) != 1 || !bytes.Equal(stored(), []byte{1}) {
		t.Fatalf("a lock released in the pause: %v, %d weeks answered, stored %v", r.err, len(r.history), stored())
	}

	// Class 2, both orders. An older read whose second try follows a newer read's save keeps the newer row, and
	// answers it; a newer read's second try replaces an older read's save.
	for _, tc := range []struct {
		name          string
		retry, inside AgeWrite
		want          []byte
	}{
		{"older retry after a newer save", write(at(1), 2), write(at(2), 3), []byte{3}},
		{"newer retry after an older save", write(at(4), 4), write(at(3), 5), []byte{4}},
		{"older delete after a newer save", deletion(at(5)), write(at(6), 6), []byte{6}},
		{"newer delete after an older save", deletion(at(8)), write(at(7), 7), nil},
	} {
		held := hold()
		done := save(ctx, tc.retry, true)
		release(held)
		if _, err := st.SaveRyftAgeWeeks(ctx, tc.inside); err != nil {
			t.Fatalf("%s: the save inside the pause: %v", tc.name, err)
		}
		r := <-done
		if r.err != nil || !bytes.Equal(stored(), tc.want) {
			t.Fatalf("%s: %v, stored %v, want %v", tc.name, r.err, stored(), tc.want)
		}
		if tc.want != nil && (len(r.history) != 1 || !bytes.Equal(r.history[0].Digest, tc.want)) {
			t.Fatalf("%s: the answer must be the committed row: %+v", tc.name, r.history)
		}
	}

	// Class 1: the second try rechecks the grant under the lock.
	held = hold()
	done = save(ctx, write(at(9), 8), true)
	if err := revokeConsent(ctx, held, user, false); err != nil {
		t.Fatal(err)
	}
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; !errors.Is(r.err, ErrAgeConsentChanged) || stored() != nil {
		t.Fatalf("a withdrawal in the pause: %v, stored %v", r.err, stored())
	}
	grant()

	// No room in the deadline for the pause and a second wait: busy at once, not a timeout.
	held = hold()
	sctx, cancel := context.WithTimeout(ctx, ageLockWait+ageLockWait/2)
	defer cancel()
	if r := <-save(sctx, write(at(10), 9), false); !errors.Is(r.err, ErrAgeBusy) || stored() != nil {
		t.Fatalf("a deadline with no room for a second wait: %v, stored %v", r.err, stored())
	}
	release(held)

	// A lock timeout after the apply lock is not busy: a table lock that blocks the week's insert is a store error.
	table, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = table.Rollback(ctx) }()
	if _, err := table.Exec(ctx, `LOCK TABLE ryft_age_weeks IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveRyftAgeWeeks(ctx, write(at(11), 10)); err == nil || errors.Is(err, ErrAgeBusy) {
		t.Fatalf("a lock timeout on the week's insert: %v, want a store error", err)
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

// Codex round 2 (#293): during a rollback to a revision before #293 a withdrawal revokes the grant and erases
// nothing. A re-grant after the roll-forward, before the tick, makes the account eligible again; the sweep must
// still erase every week and day key computed before that withdrawal and keep what was computed after the re-grant.
func TestRyftAgeSweepErasesWhatALegacyWithdrawalLeft(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET birth_year=1990 WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	seedAgeWeek(t, pool, user, "2026-11-15")
	seedHeartZoneDay(t, pool, user, "2026-11-10")
	// The legacy RevokeConsent: the revocation and the revision, no erase.
	if _, err := pool.Exec(ctx, `UPDATE consents SET revoked_at = (`+consentEventAtSQL+`)
		WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, bumpConsentRev, user); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	seedAgeWeek(t, pool, user, "2026-11-29")
	seedHeartZoneDay(t, pool, user, "2026-11-25")
	for range 2 {
		if err := st.sweepRyftAgeWeeks(ctx, []string{"2026-11-28"}, ageSweepBatch); err != nil {
			t.Fatal(err)
		}
		var weeks []string
		rows, err := pool.Query(ctx, `SELECT week_end::text FROM ryft_age_weeks WHERE user_id=$1 ORDER BY week_end`, user)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var w string
			if err := rows.Scan(&w); err != nil {
				t.Fatal(err)
			}
			weeks = append(weeks, w)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(weeks, []string{"2026-11-29"}) {
			t.Fatalf("the sweep must erase the week computed before the withdrawal and keep the later one: %v", weeks)
		}
		if got := heartZoneDays(t, pool)[user]; !slices.Equal(got, []string{"2026-11-25"}) {
			t.Fatalf("the sweep must strip the day keys stored before the withdrawal and keep the later ones: %v", got)
		}
		var kept int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details->>'hr_minutes' = '700'`,
			user).Scan(&kept); err != nil || kept != 2 {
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
		if err := saveAge(t, st, in); err != nil {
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
	if err := saveAge(t, st, in); err != nil {
		t.Fatal(err)
	}
	years, at := componentYears()
	if years != "0.25" || !at.Equal(in.Weeks[0].ComputedAt) {
		t.Fatalf("a fitness-only change must rewrite the row: years %s, computed_at %v", years, at)
	}
	stored := at
	in.Weeks[0].ComputedAt = in.Weeks[0].ComputedAt.Add(time.Minute)
	if err := saveAge(t, st, in); err != nil {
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
	if err := saveAge(t, st, in); !errors.Is(err, ErrAgeBusy) {
		t.Fatalf("held apply lock: %v", err)
	}
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	in.BirthYear--
	if err := saveAge(t, st, in); !errors.Is(err, ErrAgeBirthYearChanged) {
		t.Fatalf("wrong birth year: %v", err)
	}
	in.BirthYear++
	in.Weeks[0].Age = 17.12345
	in.Weeks[0].Digest = []byte{3}
	if err := saveAge(t, st, in); err == nil || strings.Contains(err.Error(), "17.12345") {
		t.Fatalf("expected a value-free store error: %v", err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := saveAge(t, st, in); !errors.Is(err, ErrAgeConsentChanged) {
		t.Fatalf("withdrawn grant: %v", err)
	}
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if err := saveAge(t, st, in); !errors.Is(err, ErrAgeConsentChanged) {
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
		if err := saveAge(t, st, held); !errors.Is(err, ErrAgeProfileChanged) || weeks() != 0 {
			t.Fatalf("%s: the save of an older snapshot must be refused and write nothing: %v, %d weeks", tc.name, err, weeks())
		}
		if err := saveAge(t, st, snapshot()); err != nil || weeks() != 1 {
			t.Fatalf("%s: a snapshot read after the PATCH saves: %v, %d weeks", tc.name, err, weeks())
		}
		if _, err := pool.Exec(ctx, `DELETE FROM ryft_age_weeks WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
	}
	// Codex round 1 (#293): a manual weight of the same value with a later measured_at can overtake a HealthKit weight
	// of another value, so it changes the weight the weeks use: it erases them, and the older snapshot's save is refused.
	// Without that HealthKit weight the re-entry changes nothing (TestUpdateUserSameWeightLaterKeepsAgeWeeks).
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.UpdateUserAt(ctx, user, patchOf(t, `{"weight_kg":72}`), &maxHR, now.Add(-2*time.Hour),
		model.NamesProfileBody); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	hkID, hkAt := uuid.New(), now.Add(-time.Hour)
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{{ID: &hkID, Type: model.SampleBodyMass,
		Start: hkAt, End: hkAt, Value: 75, Unit: "kg", Source: "Scale"}}); err != nil {
		t.Fatal(err)
	}
	if err := saveAge(t, st, snapshot()); err != nil || weeks() != 1 {
		t.Fatalf("seed: %v %d", err, weeks())
	}
	held := snapshot()
	if _, err := st.UpdateUserAt(ctx, user, patchOf(t, `{"weight_kg":72}`), &maxHR, now.Add(time.Hour),
		model.NamesProfileBody); err != nil {
		t.Fatal(err)
	}
	if weeks() != 0 {
		t.Fatal("a re-entered manual weight must erase the weeks")
	}
	if err := saveAge(t, st, held); !errors.Is(err, ErrAgeProfileChanged) || weeks() != 0 {
		t.Fatalf("a save from before the re-entry must be refused: %v, %d weeks", err, weeks())
	}
	if err := saveAge(t, st, AgeWrite{User: user, Grant: snapshot().Grant, BirthYear: 1996, NamesAge: model.NamesProfileBody,
		Weeks: snapshot().Weeks, KeepFrom: day}); !errors.Is(err, ErrAgeProfileChanged) {
		t.Fatalf("a save without its snapshot's profile must be refused: %v", err)
	}
}

// D348 (the architect's review of #303, item 2): two erasing PATCHes that end on the profile a read saw must still
// refuse that read's save. The read computes from the Apple Health weight; a manual weight is set (erase), sync deletes
// the Health sample, the manual weight is cleared (erase): sex, weight, its time and the birth year are as the read
// saw them, but its weeks hold a weight that is gone. Every erasing PATCH advances users.age_rev, which the save checks.
func TestRyftAgeSaveRefusedAfterErasesThatRestoreTheProfile(t *testing.T) {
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
	if _, err := st.UpdateUser(ctx, user, patchOf(t, `{"birth_year":1996,"sex":"female"}`), &maxHR); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	hkID, hkAt := uuid.New(), now.Add(-2*time.Hour)
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{{ID: &hkID, Type: model.SampleBodyMass,
		Start: hkAt, End: hkAt, Value: 70, Unit: "kg", Source: "Scale"}}); err != nil {
		t.Fatal(err)
	}
	const day = "2026-11-29"
	current, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	basis, err := ageProfileOf(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	held := AgeWrite{User: user, Grant: current.Consent, BirthYear: 1996, Basis: basis, NamesAge: model.NamesProfileBody,
		Weeks: []AgeWeekRow{{RyftAgeWeek: model.RyftAgeWeek{
			WeekEnd: day, WindowFrom: "2026-08-31", Status: "ok", ChronologicalAge: 30, Age: 29, Delta: -1,
			Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.11.3",
			ComputedAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
		}, Digest: []byte{1}}}, KeepFrom: day}
	if _, err := st.UpdateUserAt(ctx, user, patchOf(t, `{"weight_kg":75}`), &maxHR, now.Add(-time.Hour), model.NamesProfileBody); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM samples WHERE user_id=$1 AND hk_id=$2`, user, hkID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUserAt(ctx, user, patchOf(t, `{"weight_kg":null}`), &maxHR, now, model.NamesProfileBody); err != nil {
		t.Fatal(err)
	}
	after, err := ageProfileOf(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	if after.sex != basis.sex || after.has != basis.has || after.weight != basis.weight || after.weightAt != basis.weightAt ||
		after.birth != basis.birth {
		t.Fatalf("the PATCHes must end on the profile the read saw: %+v, read %+v", after, basis)
	}
	err = saveAge(t, st, held)
	var n int
	if qerr := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&n); qerr != nil {
		t.Fatal(qerr)
	}
	if !errors.Is(err, ErrAgeProfileChanged) || n != 0 {
		t.Fatalf("a save from before two erasing PATCHes must be refused and write nothing: %v, %d weeks", err, n)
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

// An account whose statements fail does not keep the others past their cutoff: the sweep goes through all of them,
// returns the first error (the tick step fails) and the next tick finds only the broken account again.
func TestRyftAgeSweepGoesPastAFailingAccount(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	var users []uuid.UUID
	for range 4 {
		user := uuid.New()
		users = append(users, user)
		if _, err := st.EnsureUser(ctx, Identity{ID: user}); err != nil {
			t.Fatal(err)
		}
		seedAgeWeek(t, pool, user, "2026-11-29") // no birth year, no consent: nothing may stay
		seedHeartZoneDay(t, pool, user, "2026-11-28")
	}
	// The first account in the sweep's order (ORDER BY id) is the one whose delete fails.
	bad := slices.MinFunc(users, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	if _, err := pool.Exec(ctx, `CREATE FUNCTION age_sweep_refuses() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'private row data'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER age_sweep_refuses BEFORE DELETE ON ryft_age_weeks
		FOR EACH ROW WHEN (OLD.user_id = '`+bad.String()+`') EXECUTE FUNCTION age_sweep_refuses()`); err != nil {
		t.Fatal(err)
	}
	err := st.sweepRyftAgeWeeks(ctx, nil, ageSweepBatch)
	if err == nil || strings.Contains(err.Error(), "private row data") || !strings.Contains(err.Error(), "store operation failed") {
		t.Fatalf("the sweep must return the fixed store error, got %v", err)
	}
	var weeks int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks`).Scan(&weeks); err != nil || weeks != 1 {
		t.Fatalf("the other accounts must be swept, only the broken one's week stays: %d weeks, %v", weeks, err)
	}
	for user, got := range heartZoneDays(t, pool) {
		if user != bad {
			t.Fatalf("an account after the failing one kept day keys: %v", got)
		}
	}
	if _, err := pool.Exec(ctx, `DROP TRIGGER age_sweep_refuses ON ryft_age_weeks`); err != nil {
		t.Fatal(err)
	}
	if err := st.sweepRyftAgeWeeks(ctx, nil, ageSweepBatch); err != nil {
		t.Fatalf("the next tick finishes the broken account: %v", err)
	}
}

// D336: migration 0085's partial index holds the sweep's day predicate, both day keys, so the planner can use it on a
// large table. (Which index a near-empty test table's plan picks is not stable, the primary key serves the same
// columns, so the test pins the index's definition, not a plan.)
func TestRyftAgeSweepDayPredicateHasItsIndex(t *testing.T) {
	_, pool := testStore(t)
	var def string
	if err := pool.QueryRow(context.Background(),
		`SELECT indexdef FROM pg_indexes WHERE tablename='daily_scores' AND indexname='daily_scores_ryft_age_keys'`).Scan(&def); err != nil {
		t.Fatalf("the sweep's partial index: %v", err)
	}
	for _, want := range []string{"(user_id, day)", "?|", "heart_zone_minutes", "hr_minutes_awake"} {
		if !strings.Contains(def, want) {
			t.Fatalf("daily_scores_ryft_age_keys lacks %q: %s", want, def)
		}
	}
	if !strings.Contains(hasHeartZoneKeysSQL, "?|") {
		t.Fatalf("the sweep's predicate %q is not the index's", hasHeartZoneKeysSQL)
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

// ageInputModel is the route's floor (cmd/api/age.go admits ryftage.FirstZoneModel or later).
const ageInputModel = ryftage.FirstZoneModel

func admitTestAgeDay(row ageDayRow) ryftage.Day {
	return admitAgeDay(row, AgeRead{
		BirthYear: 1990,
		Location:  time.UTC,
		HasZoneModel: func(version string) bool {
			return version == ageInputModel
		},
	})
}

func ageTestRow(day time.Time) ageDayRow {
	start, end := day.Add(30*time.Minute), day.Add(7*time.Hour)
	return ageDayRow{
		key:     day.Format(time.DateOnly),
		version: ptr(ageInputModel),
		day:     ryftage.Day{Steps: 8000, ZoneMinutes: ptr(60), AwakeHR: 300, AllHR: 600},
		minutes: ptr(390), start: &start, end: &end,
	}
}

func TestAgeDayInputModelFloor(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, version := range []*string{nil, ptr("garbage"), ptr("2026.11.3"), ptr("2026.12.1"), ptr("2026.12.2"), ptr(ageInputModel)} {
		row := ageTestRow(day)
		row.version, row.day.RestingHR = version, ptr(62.0)
		d := admitTestAgeDay(row)
		want := version != nil && *version == ageInputModel
		if (d.ZoneMinutes != nil) != want || (d.AwakeHR == 300) != want ||
			(d.RestingHR != nil) != want || (d.Night != nil) != want || d.Steps != 8000 {
			label := "<nil>"
			if version != nil {
				label = *version
			}
			t.Errorf("model %s: zone=%t, awake=%d, resting HR=%t, night=%t, steps=%d; want daily inputs admitted=%t and steps=8000",
				label, d.ZoneMinutes != nil, d.AwakeHR, d.RestingHR != nil, d.Night != nil, d.Steps, want)
		}
	}
}

// Overlapping same-source in-bed segments sum to more than the night (720 for a 420-minute night): an in-bed-only
// night takes the union the writer stored in details, never in_bed_min (D339). Without a union there is no device night.
func TestAgeInBedOnlyNightUsesTheStoredUnion(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		union      *int
		wantNight  bool
		wantMinute int
	}{
		{"union below the summed segments", ptr(420), true, 420},
		{"no union", nil, false, 0},
		{"zero union", ptr(0), false, 0},
		{"negative union", ptr(-5), false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := ageTestRow(day)
			row.minutes, row.sleepInBedOnly, row.inBedUnion = ptr(351), true, tc.union
			d := admitTestAgeDay(row)
			if (d.Night != nil) != tc.wantNight || d.Night != nil && (d.Night.Minutes != tc.wantMinute || !d.Night.InBedOnly) {
				t.Fatalf("night = %+v; want present=%t with %d minutes", d.Night, tc.wantNight, tc.wantMinute)
			}
		})
	}
}

// A week's window is the 91 days [week-90, week]: an unrescored day on its first or last date holds the week back,
// one a day before the window or a day after the week does not.
func TestAgeWindowRescoredIsTheWeeksNinetyOneDays(t *testing.T) {
	week := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		day   time.Time
		ready bool
	}{
		{"the week's own date", week, false},
		{"the window's first date", week.AddDate(0, 0, -90), false},
		{"a day before the window", week.AddDate(0, 0, -91), true},
		{"a day after the week", week.AddDate(0, 0, 1), true},
	} {
		s := AgeSnapshot{Unrescored: map[string]bool{tc.day.Format(time.DateOnly): true}}
		if got := s.WindowRescored(week); got != tc.ready {
			t.Errorf("%s: WindowRescored = %t, want %t", tc.name, got, tc.ready)
		}
	}
	if !(AgeSnapshot{}).WindowRescored(week) {
		t.Error("no unrescored day must be rescored")
	}
}

func TestAgeRestingHRUsesOwnReadings(t *testing.T) {
	sunday := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	in := ryftage.Inputs{Days: map[string]ryftage.Day{}, Profile: ryftage.Profile{BirthYear: 1990}}
	var ownReadings int
	for i, bpm := range []float64{70, 70, 62, 62} {
		day := sunday.AddDate(0, 0, -(1-i/2)*7-1+i%2)
		row := ageTestRow(day)
		row.day.RestingHR = ptr(bpm)
		row.rhrCarried = i%2 == 1
		d := admitTestAgeDay(row)
		if d.RestingHR != nil {
			ownReadings++
		}
		in.Days[row.key] = d
	}
	resting := in.Evaluate(uuid.Nil, sunday, ageInputModel, false).Components[0]
	if ownReadings != 2 || resting.State != "missing" || resting.Value != nil || !slices.Equal(resting.Needs, []string{"watch_resting_hr"}) {
		var value float64
		if resting.Value != nil {
			value = *resting.Value
		}
		t.Fatalf("%d admitted readings: state=%s quality=%s value=%g needs=%v", ownReadings, resting.State, resting.Quality, value, resting.Needs)
	}
}

func TestAgeInBedOnlySleep(t *testing.T) {
	sunday := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                             string
		inBedOnly, checkIns, measuredMin int
		quality, source                  string
		wantMinutes                      float64
	}{
		{"every night in bed only", 8, 0, 390, "estimated", "apple_health", 390},
		{"below a quarter", 1, 0, 420, "measured", "apple_health", 416.25},
		{"quarter from both", 1, 1, 420, "estimated", "both", 412.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := ryftage.Inputs{Days: map[string]ryftage.Day{}, Profile: ryftage.Profile{BirthYear: 1990}}
			for i := range 8 {
				day := sunday.AddDate(0, 0, -(i/4)*7-i%4)
				row := ageTestRow(day)
				row.minutes = ptr(tc.measuredMin)
				if i < tc.inBedOnly {
					row.minutes, row.inBedUnion, row.sleepInBedOnly = ptr(351), ptr(390), true
				}
				d := admitTestAgeDay(row)
				if i >= tc.inBedOnly && i < tc.inBedOnly+tc.checkIns {
					d.Night = &ryftage.Night{Minutes: 390, Start: *row.start, End: *row.end, CheckIn: true}
				}
				if !d.Night.Start.Equal(*row.start) || !d.Night.End.Equal(*row.end) {
					t.Fatal("night clock times moved")
				}
				in.Days[row.key] = d
			}
			out := in.Evaluate(uuid.Nil, sunday, ageInputModel, false)
			sleep, regularity := out.Components[2], out.Components[5]
			if *sleep.Value != tc.wantMinutes || math.Abs(sleep.Years) > 0.00001 || *regularity.Value != 0 {
				t.Errorf("sleep = %g minutes and %.3f years, regularity = %g; want %g minutes, 0 years and 0 regularity",
					*sleep.Value, sleep.Years, *regularity.Value, tc.wantMinutes)
			}
			var wantNeeds []string
			if tc.quality == "estimated" {
				wantNeeds = []string{"watch_sleep"}
			}
			for _, c := range []model.RyftAgeComponent{sleep, regularity} {
				if c.Quality != tc.quality || *c.Source != tc.source || !slices.Equal(c.Needs, wantNeeds) {
					t.Errorf("%s quality=%s source=%s needs=%v; want %s %s %v", c.Input, c.Quality, *c.Source, c.Needs, tc.quality, tc.source, wantNeeds)
				}
			}
		})
	}
}

func TestAgeRejectsNonpositiveStoredRestingHR(t *testing.T) {
	for _, bpm := range []float64{0, -1} {
		row := ageTestRow(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
		row.day.RestingHR = &bpm
		if d := admitTestAgeDay(row); d.RestingHR != nil {
			t.Errorf("stored resting HR %g was admitted; want missing", bpm)
		}
	}
}
