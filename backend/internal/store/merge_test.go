package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// D90: everything of from moves to to; where both have the same row, to's is
// kept; the dry run's counts are the real run's; from can then be deleted.
func TestMergeUsers(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	from, to := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{from, to} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q[:40], err)
		}
	}
	// Raw data: one sample both have, one only from has; a workout id both have.
	shared := model.Sample{Type: model.SampleHeartRate, Start: now.Add(-2 * time.Hour), End: now.Add(-2 * time.Hour), Value: 60, Source: "Watch"}
	own := model.Sample{Type: model.SampleSteps, Start: now.Add(-3 * time.Hour), End: now.Add(-3 * time.Hour), Value: 10, Source: "iPhone"}
	if _, err := st.UpsertSamples(ctx, from, []model.Sample{shared, own}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, to, []model.Sample{shared}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSleep(ctx, from, []model.SleepSegment{{Start: now.Add(-9 * time.Hour), End: now.Add(-8 * time.Hour), Stage: "core", Source: "Watch"}}); err != nil {
		t.Fatal(err)
	}
	wkShared, wkOwn := uuid.New(), uuid.New()
	toLive, fromLive := uuid.New(), uuid.New()
	for _, w := range []struct {
		user, id uuid.UUID
	}{{from, wkShared}, {to, wkShared}, {from, wkOwn}, {to, toLive}, {from, fromLive}} {
		if _, err := st.UpsertWorkouts(ctx, w.user, []model.Workout{{ID: w.id, Activity: "running", Start: now.Add(-5 * time.Hour),
			End: now.Add(-4 * time.Hour), Source: "Watch"}}); err != nil {
			t.Fatal(err)
		}
	}
	foldShared, foldOwn := uuid.New(), uuid.New()
	toFoldKeep := uuid.New()
	for _, f := range []struct {
		user, id, kept uuid.UUID
	}{{from, foldShared, wkOwn}, {from, foldOwn, wkOwn}, {to, foldShared, toFoldKeep},
		{from, toLive, wkOwn}, {to, fromLive, toFoldKeep}} {
		if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id,id,kept_id) VALUES ($1,$2,$3)`, f.user, f.id, f.kept); err != nil {
			t.Fatal(err)
		}
	}
	// Recovery without a watch: from rated both its workouts (one is also to's: to's row wins, the rating stays
	// with from's), and has two check-ins, one of them a wake day to has too.
	rate(t, pool, from, wkOwn, 7)
	rate(t, pool, from, wkShared, 5)
	for _, c := range []struct {
		user uuid.UUID
		day  string
	}{{from, "2026-11-24"}, {from, "2026-11-25"}, {to, "2026-11-25"}} {
		if _, err := st.PutCheckin(ctx, c.user, nil, c.day, report(c.day, 6), now, fakeScorer); err != nil {
			t.Fatal(err)
		}
	}
	// One phone for both accounts, and a second device only from used.
	phone, tablet := uuid.New(), uuid.New()
	for _, d := range []struct{ user, id uuid.UUID }{{from, phone}, {to, phone}, {from, tablet}} {
		if err := st.TouchDevice(ctx, d.user, d.id, "x", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RegisterPushToken(ctx, from, tablet, model.PushRegistration{Token: hexToken(from), Env: "production", Locale: "de"}); err != nil {
		t.Fatal(err)
	}
	// Train: a custom exercise of the same slug on both, one only from has; a session
	// only from has (with the shared-slug exercise), and a session id both have.
	exFromPress, exToPress, exCurl := uuid.New(), uuid.New(), uuid.New()
	for _, e := range []struct {
		id, user uuid.UUID
		slug     string
	}{{exFromPress, from, "press"}, {exToPress, to, "press"}, {exCurl, from, "curl"}} {
		exec(`INSERT INTO exercises (id, user_id, slug, name_en, name_de, kind, primary_muscles, load_type)
			VALUES ($1, $2, $3, $3, $3, 'dumbbell', '{chest}', 'weight')`, e.id, e.user, e.slug)
	}
	sOwn, sShared := uuid.New(), uuid.New()
	session := func(user, id, ex uuid.UUID) {
		seID := uuid.New()
		exec(`INSERT INTO sessions (user_id, id, started_at, status) VALUES ($1, $2, $3, 'completed')`, user, id, now.Add(-30*time.Hour))
		exec(`INSERT INTO session_exercises (user_id, id, session_id, exercise_id, position) VALUES ($1, $2, $3, $4, 0)`, user, seID, id, ex)
		exec(`INSERT INTO session_sets (user_id, id, session_exercise_id, set_index, reps, weight_kg, updated_at)
			VALUES ($1, $2, $3, 0, 8, 20, now())`, user, uuid.New(), seID)
	}
	session(from, sOwn, exFromPress)
	session(from, sShared, exCurl)
	session(to, sShared, exToPress)
	// from's own session was imported (0028): origin, source and an assisted set move with it.
	exec(`UPDATE sessions SET origin = 'import', import_source = 'alpha_progression' WHERE user_id = $1 AND id = $2`, from, sOwn)
	exec(`UPDATE session_sets SET assist_kg = 25 WHERE user_id = $1 AND session_exercise_id IN
		(SELECT id FROM session_exercises WHERE user_id = $1 AND session_id = $2)`, from, sOwn)
	// Journal: a custom behavior of the same slug on both; a day only from has, a day both have.
	bFrom, bTo := uuid.New(), uuid.New()
	for _, b := range []struct{ id, user uuid.UUID }{{bFrom, from}, {bTo, to}} {
		exec(`INSERT INTO behaviors (id, user_id, slug, name_en, name_de, category, kind) VALUES ($1, $2, 'cold', 'Cold', 'Kalt', 'custom', 'yes_no')`, b.id, b.user)
	}
	dayOwn, dayShared := now.AddDate(0, 0, -3).Format("2006-01-02"), now.AddDate(0, 0, -2).Format("2006-01-02")
	for _, j := range []struct {
		user, behavior uuid.UUID
		day            string
	}{{from, bFrom, dayOwn}, {from, bFrom, dayShared}, {to, bTo, dayShared}} {
		exec(`INSERT INTO journal_days (user_id, day) VALUES ($1, $2)`, j.user, j.day)
		exec(`INSERT INTO journal_entries (user_id, day, behavior_id, value_bool) VALUES ($1, $2, $3, true)`, j.user, j.day, j.behavior)
	}
	if _, err := st.AddFeedback(ctx, from, model.FeedbackPost{Message: "from here"}, model.FeedbackOther); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertSources(ctx, from, []SourceSeen{{Name: "Watch", Kind: model.KindHR, LastSeen: now}}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, from, "2026-10-20", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBetaAccess(ctx, from, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBetaAccess(ctx, to, false); err != nil {
		t.Fatal(err)
	}
	// App Attest: one install's key under both accounts (the same key id), and an open challenge of from's.
	// from's are deleted, never moved; to's key stays as it was.
	seedAttest(t, st, from)
	sharedKey := attestKeyID("merge-shared")
	for _, user := range []uuid.UUID{from, to} {
		if err := st.PutAttestKey(ctx, AppAttestKey{UserID: user, KeyID: sharedKey, PublicKey: attestPublicKey("merge-shared"),
			Environment: "production", AttestedAt: now.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := st.AdvanceAttestCounter(ctx, to, sharedKey, 3, now); err != nil || !ok {
		t.Fatalf("to's counter: %v %v", ok, err)
	}

	byTable := func(r MergeResult) map[string][2]int64 {
		m := map[string][2]int64{}
		for _, x := range r.Tables {
			m[x.Table] = [2]int64{x.Moved, x.Dropped}
		}
		return m
	}
	want := map[string][2]int64{"samples": {1, 1}, "sleep_segments": {1, 0}, "workouts": {1, 2}, "workout_folds": {1, 2}, "devices": {1, 1},
		"push_tokens": {1, 0}, "exercises": {1, 1}, "sessions": {1, 1}, "behaviors": {0, 1}, "journal_days": {1, 1},
		"feedback": {1, 0}, "user_sources": {1, 0}, "app_attest_keys": {0, 2}, "app_attest_challenges": {0, 1},
		"workout_ratings": {1, 1}, "recovery_checkins": {1, 1}}
	check := func(step string, r MergeResult) {
		t.Helper()
		got := byTable(r)
		for table, w := range want {
			if got[table] != w {
				t.Errorf("%s %s: moved/dropped %v, want %v", step, table, got[table], w)
			}
		}
		if r.Consent != "copied" || r.BetaAccess != "copied" || r.FirstRecord == nil || len(r.ExerciseIDs) != 1 {
			t.Errorf("%s: consent %s, beta %s, first %v, exercises %v", step, r.Consent, r.BetaAccess, r.FirstRecord, r.ExerciseIDs)
		}
	}
	dry, err := st.MergeUsers(ctx, from, to, true)
	if err != nil {
		t.Fatal(err)
	}
	check("dry run", dry)
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(`SELECT count(*) FROM samples WHERE user_id = $1`, to) != 1 || count(`SELECT count(*) FROM feedback WHERE user_id = $1`, to) != 0 {
		t.Fatal("a dry run changes nothing")
	}
	if n := attestRows(t, pool, from); n != 3 {
		t.Fatalf("a dry run keeps from's App Attest rows: %d, want 3", n)
	}
	// A dry run erases nothing and leaves no tombstone.
	if n := owned(t, pool, from); n == 0 {
		t.Fatal("a dry run must not erase from")
	}
	if n := count(`SELECT count(*) FROM deleted_users WHERE id = $1`, from); n != 0 {
		t.Fatalf("a dry run left %d tombstone(s) of from", n)
	}

	res, err := st.MergeUsers(ctx, from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	check("merge", res)
	for _, c := range []struct {
		q    string
		args []any
		want int
	}{
		{`SELECT count(*) FROM samples WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM workouts WHERE user_id = $1`, []any{to}, 3},
		{`SELECT count(*) FROM workout_folds WHERE user_id = $1 AND id = $2 AND kept_id = $3`, []any{to, foldOwn, wkOwn}, 1},
		{`SELECT count(*) FROM workout_folds WHERE user_id = $1 AND id = $2 AND kept_id = $3`, []any{to, foldShared, toFoldKeep}, 1},
		{`SELECT count(*) FROM workout_folds WHERE user_id = $1`, []any{from}, 0},
		{`SELECT count(*) FROM workout_folds WHERE user_id = $1 AND id = $2`, []any{to, toLive}, 0},
		{`SELECT count(*) FROM workouts WHERE user_id = $1 AND id = $2`, []any{to, toLive}, 1},
		{`SELECT count(*) FROM workout_folds WHERE user_id = $1 AND id = $2`, []any{to, fromLive}, 1},
		{`SELECT count(*) FROM workouts WHERE user_id = $1 AND id = $2`, []any{to, fromLive}, 0},
		// the rating of the workout that moved follows it; the shared one's stays with from (to's row won)
		{`SELECT count(*) FROM workout_ratings WHERE user_id = $1 AND workout_id = $2`, []any{to, wkOwn}, 1},
		{`SELECT count(*) FROM workout_ratings WHERE user_id = $1`, []any{to}, 1},
		{`SELECT count(*) FROM recovery_checkins WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM devices WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM push_tokens WHERE user_id = $1`, []any{to}, 1},
		{`SELECT count(*) FROM sessions WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM session_exercises WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM session_sets WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM exercises WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM journal_days WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM journal_entries WHERE user_id = $1`, []any{to}, 2},
		{`SELECT count(*) FROM consents WHERE user_id = $1 AND revoked_at IS NULL`, []any{to}, 1},
		{`SELECT count(*) FROM users WHERE id = $1 AND beta_access_at IS NOT NULL`, []any{to}, 1},
		{`SELECT count(*) FROM feedback WHERE user_id = $1`, []any{to}, 1},
		{`SELECT count(*) FROM user_sources WHERE user_id = $1`, []any{to}, 1},
		// from's press now means to's press; from's "cold" entries point to to's "cold".
		{`SELECT count(*) FROM session_exercises WHERE user_id = $1 AND exercise_id = $2`, []any{to, exFromPress}, 0},
		{`SELECT count(*) FROM journal_entries WHERE user_id = $1 AND behavior_id <> $2`, []any{to, bTo}, 0},
		// to's session of the shared id keeps exactly its own exercise.
		{`SELECT count(*) FROM session_exercises WHERE user_id = $1 AND session_id = $2`, []any{to, sShared}, 1},
		// the imported session keeps its origin, its source and its assisted set.
		{`SELECT count(*) FROM sessions WHERE user_id = $1 AND id = $2 AND origin = 'import' AND import_source = 'alpha_progression'`, []any{to, sOwn}, 1},
		{`SELECT count(*) FROM session_sets WHERE user_id = $1 AND assist_kg = 25`, []any{to}, 1},
	} {
		if got := count(c.q, c.args...); got != c.want {
			t.Errorf("%s: %d, want %d", c.q, got, c.want)
		}
	}
	// from's App Attest rows are gone, none moved to to; to's key keeps its counter.
	if n := attestRows(t, pool, from); n != 0 {
		t.Errorf("from's App Attest rows after the merge: %d, want 0", n)
	}
	if n := attestRows(t, pool, to); n != 1 {
		t.Errorf("to's App Attest rows after the merge: %d, want its own key only", n)
	}
	if k, err := st.AttestKey(ctx, to, sharedKey); err != nil || k.Counter != 3 {
		t.Errorf("to's key after the merge: %+v %v", k, err)
	}
	// to's own session keeps exactly its one exercise (from's same-id session is dropped).
	if n := count(`SELECT count(*) FROM session_exercises WHERE user_id = $1 AND exercise_id = $2`, to, exToPress); n != 2 {
		t.Errorf("to's press: in to's session and in the moved one (remapped): %d", n)
	}
	// The merge erased from in its own transaction (RFT-88): nothing left, a tombstone, no way back.
	if n := owned(t, pool, from); n != 0 {
		t.Fatalf("from leaves nothing: %d", n)
	}
	if n := count(`SELECT count(*) FROM deleted_users WHERE id = $1`, from); n != 1 {
		t.Fatalf("from's tombstone: %d, want 1", n)
	}
	if _, err := st.EnsureUser(ctx, Identity{ID: from}); !errors.Is(err, ErrDeleted) {
		t.Fatalf("EnsureUser of the merged account: %v, want ErrDeleted", err)
	}
	// The account deletion that follows in the old flow stays an idempotent no-op.
	if err := st.DeleteUser(ctx, from); err != nil {
		t.Fatalf("deleting from afterwards: %v", err)
	}
	if n := owned(t, pool, from); n != 0 {
		t.Fatalf("from leaves nothing after DeleteUser: %d", n)
	}
	if _, err := st.MergeUsers(ctx, from, to, false); !errors.Is(err, ErrFromNotFound) {
		t.Fatalf("a second merge: %v", err)
	}
}

// Codex r1 finding 2
func TestMergeRefusesHydrationSource(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	from, to := applyUser(t, st), applyUser(t, st)
	logID := uuid.New()
	if err := st.DeleteHydrationLog(ctx, from, logID, true); err != nil {
		t.Fatal(err)
	}
	before, err := st.HydrationChanges(ctx, from, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{true, false} {
		if _, err := st.MergeUsers(ctx, from, to, dryRun); !errors.Is(err, ErrMergeSourceHasHydration) {
			t.Errorf("merge with dryRun=%v: %v", dryRun, err)
		}
		after, err := st.HydrationChanges(ctx, from, "", 10)
		if err != nil || after.NextCursor != before.NextCursor || len(after.Logs) != 1 ||
			after.Logs[0].ClientLogID != logID || after.Logs[0].DeletedAt == nil {
			t.Fatalf("source tombstone changed with dryRun=%v: %v", dryRun, err)
		}
	}
	if _, err := pool.Exec(ctx, "DELETE FROM hydration_logs WHERE user_id=$1", from); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergeUsers(ctx, from, to, false); !errors.Is(err, ErrMergeSourceHasHydration) {
		t.Errorf("merge while only hydration sync state remains: %v", err)
	}
}

func TestMergeWorkoutDeletionsAsAPIRole(t *testing.T) {
	owner, pool := testStore(t)
	ctx := t.Context()
	from, to := dupUser(t, owner), dupUser(t, owner)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	live := dupWorkout(t, pool, to, "fixture", at)
	tombedInDestination := dupWorkout(t, pool, from, "fixture", at)
	unique, shared := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO workout_deletions (user_id,id,deleted_at) VALUES
		($1,$3,$7), ($1,$4,$7), ($1,$5,$7), ($2,$4,$8), ($2,$6,$8)`,
		from, to, unique, shared, live, tombedInDestination, at, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	api := New(dupRolePool(t, pool, "ryft_api"))
	if _, err := api.MergeUsers(ctx, from, to, false); err != nil {
		t.Fatal(err)
	}
	if got := count(t, pool, `SELECT count(*) FROM workout_deletions WHERE user_id=$1`, from); got != 0 {
		t.Errorf("source markers after erasure = %d, want 0", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM workout_deletions WHERE user_id=$1`, to); got != 3 {
		t.Errorf("destination markers = %d, want 3", got)
	}
	for id, want := range map[uuid.UUID]time.Time{unique: at, shared: at.Add(time.Hour), tombedInDestination: at.Add(time.Hour)} {
		var got time.Time
		if err := pool.QueryRow(ctx, `SELECT deleted_at FROM workout_deletions WHERE user_id=$1 AND id=$2`, to, id).Scan(&got); err != nil || !got.Equal(want) {
			t.Errorf("deletion marker has timestamp %v, want %v (%v)", got, want, err)
		}
	}
	if count(t, pool, `SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2`, to, live) != 1 ||
		count(t, pool, `SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2`, to, tombedInDestination) != 0 {
		t.Fatal("merge changed the destination's live or deleted workout identity")
	}
}
