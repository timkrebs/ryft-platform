package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/train"
)

func TestMuscleFreshnessHistory(t *testing.T) {
	st, pool, user, other := trainStore(t)
	ctx := context.Background()
	until := t0.Add(2 * time.Hour)
	since := until.Add(-14 * 24 * time.Hour)
	lookback := until.Add(-90 * 24 * time.Hour)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	addSession := func(owner, session uuid.UUID, status string) {
		exec(`INSERT INTO sessions (user_id, id, started_at, status) VALUES ($1,$2,$3,$4)`, owner, session, t0, status)
	}
	addExercise := func(owner, session, entry, exercise uuid.UUID) {
		exec(`INSERT INTO session_exercises (user_id, session_id, id, exercise_id, position) VALUES ($1,$2,$3,$4,0)`,
			owner, session, entry, exercise)
	}
	addSet := func(owner, entry uuid.UUID, at *time.Time, warmup bool) {
		exec(`INSERT INTO session_sets (user_id, session_exercise_id, id, set_index, reps, weight_kg, completed_at, is_warmup, updated_at)
			VALUES ($1,$2,$3,0,5,50,$4,$5,now())`, owner, entry, uuid.New(), at, warmup)
	}
	history := func(since, until time.Time) MuscleHistory {
		t.Helper()
		h, err := st.MuscleHistory(ctx, user, lookback, since, until)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	ownExercise, foreignExercise := uuid.New(), uuid.New()
	exec(`INSERT INTO exercises (id, user_id, slug, name_en, name_de, kind, load_type, primary_muscles, secondary_muscles, is_unilateral)
		VALUES ($1,$2,'own','Own','Own','dumbbell','weight',ARRAY['calves'],ARRAY['forearms'],true),
		       ($3,$4,'foreign','Foreign','Foreign','dumbbell','weight',ARRAY['biceps'],ARRAY['abs'],false)`,
		ownExercise, user, foreignExercise, other)

	// The same session and entry IDs can exist under two users.
	session, benchEntry := uuid.New(), uuid.New()
	addSession(other, session, model.SessionCompleted)
	addExercise(other, session, benchEntry, squat)
	addSet(other, benchEntry, ptr(until.Add(-time.Minute)), false)
	addSession(user, session, model.SessionInProgress)
	addExercise(user, session, benchEntry, bench)
	builtInAt := until.Add(-time.Hour)
	addSet(user, benchEntry, &builtInAt, false)
	addSet(user, benchEntry, &since, false)
	addSet(user, benchEntry, &until, false)
	addSet(user, benchEntry, ptr(until.Add(time.Second)), false)
	addSet(user, benchEntry, ptr(until.Add(-time.Second)), true)
	addSet(user, benchEntry, nil, false)

	ownEntry, foreignEntry, oldEntry := uuid.New(), uuid.New(), uuid.New()
	addExercise(user, session, ownEntry, ownExercise)
	customAt := until.Add(-30 * time.Minute)
	addSet(user, ownEntry, &customAt, false)
	// The schema permits this reference, but the exercise is invisible to user.
	addExercise(user, session, foreignEntry, foreignExercise)
	addSet(user, foreignEntry, &customAt, false)
	addExercise(user, session, oldEntry, squat)
	oldAt := since.Add(-time.Hour)
	addSet(user, oldEntry, &oldAt, false)
	// The lookback bounds the history (D309): pull-ups at its edge or before it are not "recent".
	pullEntry := uuid.New()
	addExercise(user, session, pullEntry, train.BuiltinExerciseID("pull-up"))
	addSet(user, pullEntry, &lookback, false)
	addSet(user, pullEntry, ptr(lookback.Add(-24*time.Hour)), false)

	for _, status := range []string{model.SessionDiscarded, model.SessionInProgress} {
		id, entry := uuid.New(), uuid.New()
		addSession(user, id, status)
		addExercise(user, id, entry, bench)
		addSet(user, entry, ptr(until.Add(-time.Minute)), false)
	}
	if h := history(since, until); h.HasCompletedSession || len(h.Sets) != 0 || len(h.Last) != 0 {
		t.Fatalf("history before completion = %+v; want nothing", h)
	}
	if err := st.CompleteSession(ctx, user, session, Completion{EndedAt: until}); err != nil {
		t.Fatal(err)
	}

	h := history(since, until)
	if !h.HasCompletedSession {
		t.Fatal("HasCompletedSession = false after completing a session")
	}
	sets, last := h.Sets, h.Last
	wantSets := []MuscleSet{
		{CompletedAt: builtInAt, Kind: model.KindBarbell, Primary: []string{"chest", "triceps", "front_delts"}},
		{CompletedAt: customAt, Kind: model.KindDumbbell, Primary: []string{"calves"}, Secondary: []string{"forearms"}},
	}
	if len(sets) != len(wantSets) {
		t.Fatalf("got working sets %v, want %v", sets, wantSets)
	}
	for i, want := range wantSets {
		got := sets[i]
		if !got.CompletedAt.Equal(want.CompletedAt) || got.Kind != want.Kind || !slices.Equal(got.Primary, want.Primary) || !slices.Equal(got.Secondary, want.Secondary) {
			t.Errorf("set %d = %+v, want %+v", i, got, want)
		}
	}

	wantLast := map[string]time.Time{
		"chest": builtInAt, "triceps": builtInAt, "front_delts": builtInAt,
		"calves": customAt, "forearms": customAt,
		"quads": oldAt, "glutes": oldAt, "hamstrings": oldAt, "adductors": oldAt, "lower_back": oldAt,
	}
	if len(last) != len(wantLast) {
		t.Fatalf("training history = %v, want %v", last, wantLast)
	}
	for muscle, want := range wantLast {
		if got := last[muscle]; !got.Equal(want) {
			t.Errorf("last trained for %s = %v, want %v", muscle, got, want)
		}
	}

	// The timestamps at the original boundaries now lie inside the open window.
	h = history(since.Add(-time.Nanosecond), until.Add(time.Nanosecond))
	if len(h.Sets) != 4 {
		t.Fatalf("working sets with fractional boundaries = %v; want four sets", h.Sets)
	}
	if !h.Last["chest"].Equal(until) {
		t.Fatalf("latest chest set with fractional boundary = %v; want %v", h.Last["chest"], until)
	}
}

// TestMuscleHistoryPlan pins the cost of the day read (D309): with years of history the statement reads the
// account's sets of the lookback through session_sets_user_completed, never the whole table or the whole history.
func TestMuscleHistoryPlan(t *testing.T) {
	st, pool, user, other := trainStore(t)
	ctx := context.Background()
	users := []uuid.UUID{user, other}
	for range 6 {
		id := uuid.New()
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		users = append(users, id)
	}
	// Four years, a session every other day, four exercises of four sets: ~11,700 sets per account.
	until := t0
	first := until.AddDate(-4, 0, 0)
	exercises := []uuid.UUID{bench, squat, train.BuiltinExerciseID("pull-up"), train.BuiltinExerciseID("barbell-row")}
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO sessions (user_id, id, started_at, status)
			SELECT u, gen_random_uuid(), $2::timestamptz + g * interval '2 days', 'completed'
			FROM unnest($1::uuid[]) u, generate_series(0, 730) g`, []any{users, first}},
		{`INSERT INTO session_exercises (user_id, id, session_id, exercise_id, position)
			SELECT s.user_id, gen_random_uuid(), s.id, ($2::uuid[])[p + 1], p
			FROM sessions s, generate_series(0, 3) p
			WHERE s.user_id = ANY($1)`, []any{users, exercises}},
		{`INSERT INTO session_sets (user_id, id, session_exercise_id, set_index, reps, weight_kg, completed_at, is_warmup, updated_at)
			SELECT e.user_id, gen_random_uuid(), e.id, i, 5, 50, s.started_at + (e.position * 4 + i) * interval '3 minutes', i = 0, now()
			FROM session_exercises e JOIN sessions s ON s.user_id = e.user_id AND s.id = e.session_id, generate_series(0, 3) i
			WHERE e.user_id = ANY($1)`, []any{users}},
	} {
		if _, err := pool.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatal(err)
		}
	}
	// Statistics as production has them (autovacuum); without them on exercises the planner guessed 2 rows.
	if _, err := pool.Exec(ctx, `ANALYZE exercises, sessions, session_exercises, session_sets`); err != nil {
		t.Fatal(err)
	}

	lookback, since := until.Add(-90*24*time.Hour), until.Add(-14*24*time.Hour)
	var raw string
	if err := pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON) `+muscleHistorySQL, user, until, since, lookback).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plans []struct{ Plan planNode }
	if err := json.Unmarshal([]byte(raw), &plans); err != nil || len(plans) != 1 {
		t.Fatalf("EXPLAIN = %s (%v)", raw, err)
	}
	var reads []planNode
	plans[0].Plan.walk(func(n planNode) {
		if n.Relation == "session_sets" || strings.HasPrefix(n.Index, "session_sets") {
			reads = append(reads, n)
		}
	})
	usesIndex := false
	for _, n := range reads {
		if n.Type == "Seq Scan" {
			t.Errorf("session_sets is read by a sequential scan: %+v", n)
		}
		if n.Index != "" && n.Index != "session_sets_user_completed" {
			t.Errorf("session_sets is read through %s, want session_sets_user_completed", n.Index)
		}
		usesIndex = usesIndex || n.Index == "session_sets_user_completed"
	}
	if !usesIndex || t.Failed() {
		t.Fatalf("the plan does not bound session_sets by the completion-time index:\n%s", raw)
	}

	// And the bounded read answers what it should: 14 days of working sets, nothing older than the lookback.
	h, err := st.MuscleHistory(ctx, user, lookback, since, until)
	if err != nil {
		t.Fatal(err)
	}
	if !h.HasCompletedSession || len(h.Sets) == 0 {
		t.Fatalf("history = %+v sets; want the last 14 days", len(h.Sets))
	}
	for _, s := range h.Sets {
		if !s.CompletedAt.After(since) || !s.CompletedAt.Before(until) {
			t.Fatalf("set at %v outside (%v, %v)", s.CompletedAt, since, until)
		}
	}
	for muscle, at := range h.Last {
		if !at.After(lookback) || !at.Before(until) {
			t.Fatalf("last %s at %v outside (%v, %v)", muscle, at, lookback, until)
		}
	}
}

// planNode is the part of EXPLAIN (FORMAT JSON) the plan test reads.
type planNode struct {
	Type     string     `json:"Node Type"`
	Relation string     `json:"Relation Name"`
	Index    string     `json:"Index Name"`
	Plans    []planNode `json:"Plans"`
}

func (n planNode) walk(visit func(planNode)) {
	visit(n)
	for _, c := range n.Plans {
		c.walk(visit)
	}
}
