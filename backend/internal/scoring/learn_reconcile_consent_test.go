package scoring

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex #311 r2 (D340): a withdrawal that lands after ReconcileLearnedBase admitted the account and rescored the
// learner's window, before the estimate, stops the reconciliation: ErrNoConsent, and the account's sleep-base
// columns, the stored decision included, stay as they were. The store rechecks the admitting grant under the
// withdrawal lock before it reads the rows and writes. A twin with the same nights and no withdrawal gets its base
// moved (540 to 450, cmd/scoring's thresholdNights explains the numbers), so the refusal is what keeps the base.
func TestReconcileLearnedBaseStopsAtAWithdrawalAfterTheWindow(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, pool, engine := engineDB(t, admin)
	ctx := context.Background()
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	today := midnight.Format(dayLayout)
	withdrawn, twin := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{withdrawn, twin} {
		reconcileFixture(t, st, id, midnight)
	}
	before := baseColumns(t, pool, withdrawn)

	afterReconcileWindow = func(id uuid.UUID) {
		if id != withdrawn {
			return
		}
		if err := st.RevokeConsent(ctx, id); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterReconcileWindow = nil })

	if outcome, err := engine.ReconcileLearnedBase(ctx, withdrawn, today); !errors.Is(err, ErrNoConsent) {
		t.Errorf("withdrawn after the window: %q, %v; want ErrNoConsent", outcome, err)
	}
	if after := baseColumns(t, pool, withdrawn); after != before {
		t.Errorf("withdrawn after the window: users %s; want them unchanged, %s", after, before)
	}

	outcome, err := engine.ReconcileLearnedBase(ctx, twin, today)
	if err != nil || outcome != LearnApplied {
		t.Fatalf("twin: %q, %v; want %q", outcome, err, LearnApplied)
	}
	u, _, err := st.GetUser(ctx, twin)
	if err != nil {
		t.Fatal(err)
	}
	if u.SleepBaseMin == 540 || u.SleepBaseSource != model.BaseLearned {
		t.Errorf("twin: base %d (%s); want a learned base moved from 540", u.SleepBaseMin, u.SleepBaseSource)
	}
}

// reconcileFixture is an account in UTC with a consent, 29 measured nights that repeat 430, 470 and 360 minutes
// asleep before today, and the base an older model learned, 540 (cmd/scoring's thresholdNights).
func reconcileFixture(t *testing.T, st *store.Store, id uuid.UUID, today time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, id, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, "test", nil); err != nil {
		t.Fatal(err)
	}
	asleep := [3]int{360, 430, 470}
	var segs []model.SleepSegment
	for k := 1; k <= 29; k++ {
		wake := today.AddDate(0, 0, -k).Add(7 * time.Hour)
		segs = append(segs, model.SleepSegment{Start: wake.Add(-time.Duration(asleep[k%3]) * time.Minute), End: wake,
			Stage: model.SleepCore, Source: "watch"})
	}
	if _, err := st.UpsertSleep(ctx, id, segs); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetLearnedBase(ctx, id, 540); err != nil {
		t.Fatal(err)
	}
}

// baseColumns is the account's sleep-base columns, the reconciliation's decision included (0095), as one row's text.
func baseColumns(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT row(sleep_base_min, sleep_base_source, sleep_base_learned_min,
		sleep_base_learned_at, sleep_base_reconciled_model, sleep_base_reconciled_outcome)::text FROM users WHERE id=$1`,
		id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}
