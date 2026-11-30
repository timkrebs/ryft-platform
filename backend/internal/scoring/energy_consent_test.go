package scoring

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex's first round on #270 (D310): the resting total is scored only under a consent whose policy version names
// basal energy (model.NamesProfileBody, the list ingest's Fitness gate reads), re-checked under the consent lock
// when the row is stored, and only from samples in kcal. Opt-in like every engine test (RYFT_TEST_POSTGRES_URL).

const (
	namingPolicy    = "2026-11-28" // in model.NamesProfileBody
	notNamingPolicy = "2026-11-26" // a real policy that does not name basal energy
	restingDay      = "2026-10-24"
)

// restingUser is a UTC account with the consent policy names ("" for none).
func restingUser(t *testing.T, st *store.Store, policy string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if policy != "" {
		if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
			t.Fatal(err)
		}
	}
	return user
}

// restingSamples stores one sample of typ per value on restingDay, each in its own hour from 07:00, and one
// 50 kcal active_energy sample, which the day's row must keep whatever happens to the resting total.
func restingSamples(t *testing.T, st *store.Store, user uuid.UUID, typ, unit string, values ...float64) {
	t.Helper()
	base, err := time.Parse(dayLayout, restingDay)
	if err != nil {
		t.Fatal(err)
	}
	var xs []model.Sample
	for i, v := range values {
		at := base.Add(time.Duration(7+i) * time.Hour)
		xs = append(xs, model.Sample{Type: typ, Start: at, End: at.Add(15 * time.Minute), Value: v, Unit: unit, Source: "watch"})
	}
	at := base.Add(12 * time.Hour)
	xs = append(xs, model.Sample{Type: model.SampleActiveEnergy, Start: at, End: at.Add(15 * time.Minute), Value: 50, Unit: "kcal", Source: "watch"})
	if _, err := st.UpsertSamples(context.Background(), user, xs); err != nil {
		t.Fatal(err)
	}
}

// storedDay is the day's stored active and resting totals.
func storedDay(t *testing.T, st *store.Store, user uuid.UUID) (active, resting *int) {
	t.Helper()
	rows, err := st.DailyScores(context.Background(), user, restingDay, restingDay)
	if err != nil || len(rows) != 1 {
		t.Fatalf("stored days: %d, %v", len(rows), err)
	}
	return rows[0].ActiveKcal, rows[0].RestingKcal
}

// Basal energy is only stored under a consent that names it (ingest's gate), but a stored sample must not become a
// score on any other consent: an older policy, none at all (enforcement off or warn), is no basis for it.
func TestEngineRestingNeedsNamingConsent(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, _, engine := engineDB(t, admin)
	engine.SetConsentMode(config.ModeOff) // so that the account without a consent is scored at all
	ctx := context.Background()
	for _, tc := range []struct {
		name, policy string
		want         *int
	}{
		{"a policy that names basal energy", namingPolicy, ip(175)},
		{"a policy that does not", notNamingPolicy, nil},
		{"no consent, enforcement off", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := restingUser(t, st, tc.policy)
			restingSamples(t, st, user, model.SampleBasalEnergy, "kcal", 100, 75)
			if err := engine.ComputeDay(ctx, user, restingDay); err != nil {
				t.Fatal(err)
			}
			active, resting := storedDay(t, st, user)
			if active == nil || *active != 50 {
				t.Fatal("the rest of the day must be scored whatever the resting total")
			}
			if (resting == nil) != (tc.want == nil) || (resting != nil && *resting != *tc.want) {
				t.Fatalf("resting_kcal = %v, want %v", resting, tc.want)
			}
		})
	}
}

// A withdrawal that commits after the day was computed and before its row is stored must not let the pass store its
// resting total: the row is stored under the consent lock, after the grant it was computed under is checked again
// (D319). The pass skipped the total, so it keeps the one stored before (retained data, D310; Codex round 2), and
// does not clear it. The withdrawal here holds the lock and has not committed, so the row cannot be stored before it.
func TestEngineRestingWithdrawalBetweenComputeAndPersist(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, pool, engine := engineDB(t, admin)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	user := restingUser(t, st, namingPolicy)
	restingSamples(t, st, user, model.SampleBasalEnergy, "kcal", 100, 75)
	if err := engine.ComputeDay(ctx, user, restingDay); err != nil {
		t.Fatal(err)
	}
	if _, resting := storedDay(t, st, user); resting == nil || *resting != 175 {
		t.Fatalf("resting_kcal before the withdrawal = %v, want 175", resting)
	}
	// Another basal sample, so the pass below computes a total (225) other than the stored one.
	base, err := time.Parse(dayLayout, restingDay)
	if err != nil {
		t.Fatal(err)
	}
	at := base.Add(10 * time.Hour)
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{{Type: model.SampleBasalEnergy, Start: at,
		End: at.Add(15 * time.Minute), Value: 50, Unit: "kcal", Source: "watch"}}); err != nil {
		t.Fatal(err)
	}

	// A withdrawal as RevokeConsent writes it, under the apply lock, not committed.
	w, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Rollback(context.Background()) }()
	if _, err := w.Exec(ctx, `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`, user); err != nil { // store.lockApply
		t.Fatal(err)
	}
	if _, err := w.Exec(ctx, `UPDATE consents SET revoked_at = clock_timestamp()
		WHERE user_id = $1 AND kind = 'health_processing' AND revoked_at IS NULL`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Exec(ctx, `UPDATE users SET consent_rev = consent_rev + 1 WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { _, err := engine.computeDay(ctx, user, restingDay); done <- err }()
	waitForLockWait(t, pool, done)
	if err := w.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("scoring after the withdrawal: %v", err)
	}
	active, resting := storedDay(t, st, user)
	if resting == nil || *resting != 175 {
		t.Fatalf("resting_kcal = %v, want the stored 175: neither the withdrawn pass's total nor cleared", resting)
	}
	if active == nil || *active != 50 {
		t.Fatal("the rest of the day must still be stored")
	}
}

// waitForLockWait polls until a backend of the database waits for a lock, failing when the call behind done
// finishes first (it stored the row without waiting for the consent lock) or nothing waits within 10 s.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("the day was stored without waiting for the consent lock (%v)", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("scoring never waited for the consent lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A sample whose unit is not kcal (a kJ value that got past an older ingest, or no unit) is no kcal: the day's
// total counts the kcal samples only, and none is no total, not zero.
func TestEngineRestingCountsKcalSamplesOnly(t *testing.T) {
	st, engine, _ := engineStore(t)
	ctx := context.Background()

	mixed := restingUser(t, st, namingPolicy)
	restingSamples(t, st, mixed, model.SampleBasalEnergy, "kcal", 100)
	base, err := time.Parse(dayLayout, restingDay)
	if err != nil {
		t.Fatal(err)
	}
	var others []model.Sample
	for i, unit := range []string{"kJ", "", "Cal"} {
		at := base.Add(time.Duration(8+i) * time.Hour)
		others = append(others, model.Sample{Type: model.SampleBasalEnergy, Start: at, End: at.Add(15 * time.Minute), Value: 400, Unit: unit, Source: "watch"})
	}
	if _, err := st.UpsertSamples(ctx, mixed, others); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, mixed, restingDay); err != nil {
		t.Fatal(err)
	}
	if _, resting := storedDay(t, st, mixed); resting == nil || *resting != 100 {
		t.Fatalf("resting_kcal = %v, want 100 (the kcal sample only)", resting)
	}

	none := restingUser(t, st, namingPolicy)
	restingSamples(t, st, none, model.SampleBasalEnergy, "kJ", 400, 300)
	if err := engine.ComputeDay(ctx, none, restingDay); err != nil {
		t.Fatal(err)
	}
	if _, resting := storedDay(t, st, none); resting != nil {
		t.Fatalf("resting_kcal = %d from samples that are not in kcal, want none", *resting)
	}
}
