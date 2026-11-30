package store

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The day's resting total is stored only while the grant it was computed under is the account's current consent
// (D310, D319); the rest of the row is stored whatever happens to it. A regrant of the same version is another
// grant (it has its own id), a withdrawal leaves none. Needs a throwaway Postgres (testStore).
func TestUpsertDailyScoreRestingNeedsCurrentGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	const day = "2026-11-01"
	resting, active := 1400, 200
	user := consentUser(t, st, true)

	current := func(t *testing.T, user uuid.UUID) *model.Consent {
		t.Helper()
		u, _, err := st.GetUser(ctx, user)
		if err != nil || u.Consent == nil {
			t.Fatalf("current consent: %v", err)
		}
		return u.Consent
	}
	put := func(t *testing.T, user uuid.UUID, grant *model.Consent) {
		t.Helper()
		row := ScoreRow{DailyScore: model.DailyScore{Day: day, ActiveKcal: &active, RestingKcal: &resting}, RestingGrant: grant}
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(t *testing.T, user uuid.UUID) (active, resting *int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT active_kcal, resting_kcal FROM daily_scores WHERE user_id = $1 AND day = $2::date`,
			user, day).Scan(&active, &resting); err != nil {
			t.Fatal(err)
		}
		return active, resting
	}
	check := func(t *testing.T, step string, want *int) {
		t.Helper()
		a, r := stored(t, user)
		if a == nil || *a != active {
			t.Fatalf("%s: the rest of the row must be stored", step)
		}
		if (r == nil) != (want == nil) || (r != nil && *r != *want) {
			t.Fatalf("%s: resting_kcal = %v, want %v", step, r, want)
		}
	}

	first := current(t, user)
	put(t, user, first)
	check(t, "the current grant", &resting)

	put(t, user, nil)
	check(t, "no grant (a stored total is overwritten, not kept)", nil)

	put(t, user, first)
	check(t, "the current grant again", &resting)

	// A regrant of another version replaces the grant: the one the total was computed under is not current.
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	put(t, user, first)
	check(t, "a replaced grant", nil)
	second := current(t, user)
	put(t, user, second)
	check(t, "the replacing grant", &resting)

	// A withdrawal leaves no current grant at all.
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	put(t, user, second)
	check(t, "a withdrawn grant", nil)

	// A regrant of the SAME version after the withdrawal is another grant too (its own id): the total computed
	// under the withdrawn one is not stored, which pins the comparison by id and not by policy version.
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	third := current(t, user)
	if third.PolicyVersion != second.PolicyVersion || third.ID == second.ID {
		t.Fatalf("the regrant must be the same version under another id: %q id %d, then %q id %d",
			second.PolicyVersion, second.ID, third.PolicyVersion, third.ID)
	}
	put(t, user, second)
	check(t, "a regrant of the same version", nil)
	put(t, user, third)
	check(t, "the regranted consent", &resting)
}
