package store

import (
	"slices"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

func TestUpdateUserGoalDetail(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user, other := applyUser(t, st), applyUser(t, st)
	for _, tt := range []struct {
		body                 string
		goal, stored, served *string
		focus                []string
	}{
		{`{"goal_detail":"get_fitter"}`, new("endurance"), new("get_fitter"), new("get_fitter"), []string{"rhr", "hrv"}},
		{`{"goal_detail":"strength"}`, new("strength"), new("strength"), new("strength"), []string{"hrv", "sleep"}},
		{`{"goal":"performance","goal_detail":"event"}`, new("performance"), new("event"), new("event"), []string{"hrv", "rhr", "sleep"}},
		{`{"goal_detail":"sleep_recovery"}`, new("health"), new("sleep_recovery"), new("sleep_recovery"), []string{"sleep", "hrv"}},
		{`{"goal":"health"}`, new("health"), new("sleep_recovery"), new("sleep_recovery"), []string{"sleep", "hrv"}},
		{`{"tz":"UTC"}`, new("health"), new("sleep_recovery"), new("sleep_recovery"), []string{"sleep", "hrv"}},
		{`{"goal":"performance"}`, new("performance"), nil, new("event"), []string{"hrv", "rhr", "sleep"}},
		{`{"goal":"body_composition"}`, new("body_composition"), nil, nil, []string{}},
		{`{"goal_detail":"health"}`, new("health"), new("health"), new("health"), []string{"rhr", "hrv", "spo2"}},
		{`{"goal_detail":null}`, nil, nil, nil, []string{}},
		{`{"goal_detail":"health"}`, new("health"), new("health"), new("health"), []string{"rhr", "hrv", "spo2"}},
		{`{"goal":null}`, nil, nil, nil, []string{}},
	} {
		u, err := st.UpdateUserAt(ctx, user, patchOf(t, tt.body), nil, time.Now(), model.NamesProfileBody)
		if err != nil {
			t.Fatalf("%s: %v", tt.body, err)
		}
		checkGoalDetail(t, u, tt.goal, tt.served, tt.focus)
		u, _, err = st.GetUser(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		checkGoalDetail(t, u, tt.goal, tt.served, tt.focus)
		var goal, detail *string
		if err := pool.QueryRow(ctx, `SELECT goal, goal_detail FROM users WHERE id=$1`, user).Scan(&goal, &detail); err != nil {
			t.Fatal(err)
		}
		if !equalNullableString(goal, tt.goal) || !equalNullableString(detail, tt.stored) {
			t.Fatalf("%s: stored goal/detail = %v/%v, want %v/%v", tt.body, goal, detail, tt.goal, tt.stored)
		}
		otherUser, _, err := st.GetUser(ctx, other)
		if err != nil {
			t.Fatal(err)
		}
		checkGoalDetail(t, otherUser, nil, nil, []string{})
	}
}

func TestGoalDetailRollbackRead(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)

	if _, err := st.UpdateUser(ctx, user, patchOf(t, `{"goal_detail":"sleep_recovery"}`), nil); err != nil {
		t.Fatal(err)
	}
	// A pre-D436 API writes only the goal, leaving the detail from the newer revision.
	if _, err := pool.Exec(ctx, `UPDATE users SET goal='performance' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	checkGoalDetail(t, u, new("performance"), new("event"), []string{"hrv", "rhr", "sleep"})
}

func TestUpdateUserGoalDetailWriteOrder(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	detailPatch := patchOf(t, `{"goal_detail":"sleep_recovery"}`)
	goalPatch := patchOf(t, `{"goal":"performance"}`)
	compatiblePatch := patchOf(t, `{"goal":"health"}`)
	for _, tt := range []struct {
		name          string
		first, second model.UserPatch
		goal, detail  *string
		concurrent    bool
	}{
		{"detail then old goal", detailPatch, goalPatch, new("performance"), nil, false},
		{"old goal then detail", goalPatch, detailPatch, new("health"), new("sleep_recovery"), false},
		{"concurrent incompatible goal", detailPatch, goalPatch, new("performance"), nil, true},
		{"concurrent compatible goal", detailPatch, compatiblePatch, new("health"), new("sleep_recovery"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			user := applyUser(t, st)
			update := func(p model.UserPatch) error {
				_, err := st.UpdateUser(ctx, user, p, nil)
				return err
			}
			if tt.concurrent {
				tx, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = tx.Rollback(ctx) }()
				if _, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, user); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 2)
				// Queue the two updates in order while both are blocked on the same row.
				go func() { done <- update(tt.first) }()
				waitForTransactionWaiters(t, pool, 1)
				go func() { done <- update(tt.second) }()
				waitForTransactionWaiters(t, pool, 2)
				if err := tx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := <-done; err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if err := update(tt.first); err != nil {
					t.Fatal(err)
				}
				if err := update(tt.second); err != nil {
					t.Fatal(err)
				}
			}
			var goal, detail *string
			if err := pool.QueryRow(ctx, `SELECT goal, goal_detail FROM users WHERE id=$1`, user).Scan(&goal, &detail); err != nil {
				t.Fatal(err)
			}
			if !equalNullableString(goal, tt.goal) || !equalNullableString(detail, tt.detail) {
				t.Fatalf("stored goal/detail = %v/%v, want %v/%v", goal, detail, tt.goal, tt.detail)
			}
		})
	}
}

func checkGoalDetail(t *testing.T, u model.User, goal, detail *string, focus []string) {
	t.Helper()
	if !equalNullableString(u.Goal, goal) || !equalNullableString(u.GoalDetail, detail) ||
		u.FocusMetrics == nil || !slices.Equal(u.FocusMetrics, focus) {
		t.Fatalf("served goal/detail/focus = %v/%v/%#v, want %v/%v/%#v", u.Goal, u.GoalDetail, u.FocusMetrics, goal, detail, focus)
	}
}

func equalNullableString(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
