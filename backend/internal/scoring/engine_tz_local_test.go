package scoring

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex r2 on #324 (high): an account whose stored zone is "Local" (Go loads it, PostgreSQL's AT TIME ZONE refuses
// it; the profile API accepted it until this fix) must still get its morning: today's first recovery after a night
// with sleep commits, with its coach_decision_due marker, and the morning push is announced once. The marker's day
// is the local today scoring resolved in Go, the one the push is announced for; the database never converts the
// zone. The coaching flag is off, as for every account the coach does not serve.
func TestEngineMorningScoreCommitsForAStoredLocalZone(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, pool, engine := engineDB(t, admin)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "test", nil); err != nil {
		t.Fatal(err)
	}
	// Saved before the profile API refused it.
	if _, err := pool.Exec(ctx, `UPDATE users SET tz='Local' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	announced := 0
	engine.OnScored(func(context.Context, model.ScoredEvent) { announced++ })

	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	var segs []model.SleepSegment
	var hrv []model.Sample
	for n := 3; n >= 0; n-- {
		d := today.AddDate(0, 0, -n)
		segs = append(segs, model.SleepSegment{Start: d.Add(-time.Hour), End: d.Add(6 * time.Hour), Stage: model.SleepCore, Source: "watch"})
		at := d.Add(3 * time.Hour)
		hrv = append(hrv, model.Sample{Type: model.SampleHRVSDNN, Start: at, End: at, Value: float64(40 + 25*min(n, 1)), Unit: "ms", Source: "watch"})
	}
	if _, err := st.UpsertSleep(ctx, user, segs); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, user, hrv); err != nil {
		t.Fatal(err)
	}
	from, to := today.AddDate(0, 0, -3).Format(dayLayout), today.Format(dayLayout)
	if err := engine.ComputeRange(ctx, user, from, to); err != nil {
		t.Fatalf("scoring an account with tz Local: %v", err)
	}
	row := scoresByDay(t, st, user, to, to)[to]
	if row.Recovery == nil {
		t.Fatalf("today's recovery was not committed: %+v", row)
	}
	var markers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM coach_decision_due WHERE user_id=$1 AND day=$2::date AND trigger='scored'`,
		user, to).Scan(&markers); err != nil {
		t.Fatal(err)
	}
	if markers != 1 || announced != 1 {
		t.Fatalf("today's marker rows = %d, announced = %d; want the morning's one marker and one push", markers, announced)
	}
}
