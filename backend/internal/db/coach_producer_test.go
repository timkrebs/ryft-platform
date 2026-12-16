package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

func TestCoachProducerAsNotifyRole(t *testing.T) {
	for _, policy := range []string{"2026-11-26", "2026-12-17"} {
		t.Run(policy, func(t *testing.T) { testCoachProducerPolicy(t, policy) })
	}
}

func testCoachProducerPolicy(t *testing.T, policy string) {
	root := freshDB(t, false)
	ctx := t.Context()
	const fixture = "2026-11-26"
	if err := Migrate(ctx, root, quiet); err != nil {
		t.Fatal(err)
	}
	roleStore := func(role string) (*store.Store, *pgxpool.Pool) {
		t.Helper()
		cfg := root.Config()
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
		// The services' own AfterConnect first (registerTypes): in exec mode an id slice has no parameter type
		// without it (PutFlag's allow_user_ids), so replacing it would test a connection no service has.
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			registerTypes(conn.TypeMap())
			_, err := conn.Exec(ctx, "SET ROLE "+role)
			return err
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		st := store.New(pool)
		st.PrivacyPolicyVersion = policy
		if policy == fixture {
			st.PilotPolicy = func(version string) bool { return version == fixture }
			st.CoachLogNames = func(version string) bool { return version == fixture }
		}
		return st, pool
	}
	api, _ := roleStore("ryft_api")
	scoring, _ := roleStore("ryft_scoring")
	notify, pool := roleStore("ryft_notify")
	user := uuid.New()
	now := time.Now().UTC()
	day := now.Format(time.DateOnly)
	if _, err := root.Exec(ctx, `INSERT INTO users (id,tz,birth_year) VALUES ($1,'UTC',1990)`, user); err != nil {
		t.Fatal(err)
	}
	if err := api.GrantConsent(ctx, user, policy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutCoachingGoal(ctx, user, nil, model.GoalProfile{Goal: periodization.Hypertrophy, HeightCM: 180}, now.AddDate(0, 0, -10), store.GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{model.FlagNutrition, model.FlagTodayRecommendation, model.FlagRecoveryCheckin} {
		if _, _, err := api.PutFlag(ctx, model.FeatureFlag{Key: flag, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		date := now.AddDate(0, 0, -i)
		details := `{"sleep_start":"` + date.Add(-8*time.Hour).Format(time.RFC3339) + `","sleep_end":"` + date.Format(time.RFC3339) + `"}`
		if _, err := root.Exec(ctx, `INSERT INTO daily_scores(user_id,day,sleep_has_stages,recovery,details)
			VALUES ($1,$2,true,72,$3::jsonb)`, user, date.Format(time.DateOnly), details); err != nil {
			t.Fatal(err)
		}
	}
	if err := scoring.EnqueueCoachDue(ctx, user, day, nil, "scored", func(pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	producer := coach.Coach{St: notify, Now: func() time.Time { return now },
		Policy: coach.Policy{Version: policy, Pilot: notify.PilotPolicy, NamesStatus: notify.CoachDecisionNames, NamesLog: notify.CoachDecisionNames}}
	subject, err := notify.CoachSubject(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	all, err := notify.Flags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if policy != fixture {
		if err := producer.Drain(ctx, notify, user, day, all); err != nil {
			t.Fatal(err)
		}
		rows, err := api.CoachDecisions(ctx, user, day, day)
		if err != nil || len(rows) != 0 {
			t.Fatalf("draft decision rows: %d, error %v", len(rows), err)
		}
		var pending int
		if err := root.QueryRow(ctx, `SELECT count(*) FROM coach_decision_pending WHERE user_id=$1`, user).Scan(&pending); err != nil || pending != 0 {
			t.Fatalf("draft pending rows: %d, error %v", pending, err)
		}
		return
	}
	result, err := producer.Day(ctx, subject, all, day, true)
	if err != nil || result.Brief.Fuel == nil {
		t.Fatalf("notify role must assemble the live brief: %v", err)
	}
	if err := producer.Drain(ctx, notify, user, day, all); err != nil {
		t.Fatal(err)
	}
	if rows, err := api.CoachDecisions(ctx, user, day, day); err != nil || len(rows) != 1 {
		t.Fatalf("notify could not write a row for export: %v", err)
	}
	for _, query := range []string{
		`UPDATE daily_scores SET recovery=72 WHERE false`,
		`UPDATE nutrition.n2r_profiles SET body_mass_kg=80 WHERE false`,
		`DELETE FROM nutrition.daily_energy_states WHERE false`,
		`UPDATE coach_decisions SET brief='{}' WHERE false`,
	} {
		if _, err := pool.Exec(ctx, query); err == nil {
			t.Fatalf("notify must be denied %s", query)
		}
	}
}
