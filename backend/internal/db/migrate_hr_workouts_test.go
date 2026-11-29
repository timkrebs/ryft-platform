package db

import (
	"context"
	"testing"

	"github.com/timkrebs/ryft/internal/testsupport"
)

// 0074 (D321): daily_scores.hr_workouts, NULL on the rows that were there before it; scoring writes it and the api
// reads it through the table-level grants of 0009, with no grant of its own; a rerun of the file changes nothing.
func TestMigrateDailyHRWorkouts(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := migrateTo(ctx, pool, quiet, 72); err != nil {
		t.Fatal(err)
	}
	const user = "11111111-2222-4333-8444-555555555555"
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, trimp) VALUES ($1, '2026-11-10', 40)`, user); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT hr_workouts IS NULL FROM daily_scores WHERE day = '2026-11-10'`) {
		t.Error("a row from before 0074 must read NULL (rolled up before the list existed)")
	}
	for _, role := range []string{"ryft_scoring", "ryft_api"} {
		if err := testsupport.WithRoleLock(ctx, func() error { return SetRolePassword(ctx, pool, role, testsupport.RolePassword(role)) }); err != nil {
			t.Fatal(err)
		}
	}
	dsn := pool.Config().ConnString()
	scoring := asRole(t, dsn, "ryft_scoring", testsupport.RolePassword("ryft_scoring"))
	if _, err := scoring.Exec(ctx, `UPDATE daily_scores SET hr_workouts = ARRAY['66666666-7777-4888-8999-aaaaaaaaaaaa'::uuid]
		WHERE user_id = $1`, user); err != nil {
		t.Fatalf("scoring writes hr_workouts: %v", err)
	}
	var n int
	if err := asRole(t, dsn, "ryft_api", testsupport.RolePassword("ryft_api")).QueryRow(ctx,
		`SELECT cardinality(hr_workouts) FROM daily_scores WHERE user_id = $1`, user).Scan(&n); err != nil || n != 1 {
		t.Errorf("api reads hr_workouts: %d, %v", n, err)
	}
	body, err := migrations.ReadFile("migrations/0074_daily_hr_workouts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("0074 a second time: %v", err)
	}
	if !scalar[bool](t, pool, `SELECT cardinality(hr_workouts) = 1 FROM daily_scores WHERE user_id = $1`, user) {
		t.Error("a rerun of 0074 changed the stored lists")
	}
}
