package store

import (
	"context"
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

// The day's active minutes are stored only while the grant they were computed under is the account's current
// consent (D311); the rest of the row is stored whatever happens to it. A withdrawal leaves no grant, a regrant of
// the same version is another grant (its own id), and a pass without a grant stores no value. Needs a throwaway
// Postgres (testStore).
func TestUpsertDailyScoreActiveMinNeedsCurrentGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	const day = "2026-11-27"
	active, steps := 33, 4000
	user := newBareAccount(t, st)
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}

	current := func(t *testing.T) *model.Consent {
		t.Helper()
		u, _, err := st.GetUser(ctx, user)
		if err != nil || u.Consent == nil {
			t.Fatalf("current consent: %v", err)
		}
		return u.Consent
	}
	// put is a pass that computed the value (nil: none) under grant (nil: not granted).
	put := func(t *testing.T, grant *model.Consent, value *int) {
		t.Helper()
		row := ScoreRow{DailyScore: model.DailyScore{Day: day, Steps: &steps, ActiveMin: value}, ActiveGrant: grant}
		if _, err := st.UpsertDailyScore(ctx, user, row); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, step string, want *int) {
		t.Helper()
		var gotSteps, gotActive *int
		if err := pool.QueryRow(ctx, `SELECT steps, active_min FROM daily_scores WHERE user_id = $1 AND day = $2::date`,
			user, day).Scan(&gotSteps, &gotActive); err != nil {
			t.Fatal(err)
		}
		if gotSteps == nil || *gotSteps != steps {
			t.Fatalf("%s: the rest of the row must be stored", step)
		}
		if (gotActive == nil) != (want == nil) || (gotActive != nil && *gotActive != *want) {
			t.Fatalf("%s: active_min = %v, want %v", step, gotActive, want)
		}
	}

	first := current(t)
	if !model.NamesProfileBody(first.PolicyVersion) {
		t.Fatalf("policy %q does not name active time", first.PolicyVersion)
	}
	put(t, first, &active)
	check(t, "the current grant", &active)

	// A nil grant with a value keeps nothing.
	put(t, nil, &active)
	check(t, "a value without a grant", nil)

	put(t, first, &active)
	check(t, "the current grant again", &active)

	// Not computed (no value) is a plain write: the column clears, with or without a grant.
	put(t, nil, nil)
	check(t, "no value, no grant", nil)

	// The consent is withdrawn between the pass's read of the user and its write: the value is not stored, the rest is.
	put(t, first, &active)
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	put(t, first, &active)
	check(t, "a withdrawn grant", nil)

	// A regrant of the SAME version is another grant (its own id): the value computed under the withdrawn one is not
	// stored, which pins the comparison by id and not by policy version.
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	second := current(t)
	if second.PolicyVersion != first.PolicyVersion || second.ID == first.ID {
		t.Fatalf("the regrant must be the same version under another id: %q id %d, then %q id %d",
			first.PolicyVersion, first.ID, second.PolicyVersion, second.ID)
	}
	put(t, first, &active)
	check(t, "a regrant of the same version", nil)
	put(t, second, &active)
	check(t, "the regranted consent", &active)

	// A grant replaced by another one (an older version here): the value computed under the replaced one is not stored.
	if err := st.GrantConsent(ctx, user, "2026-11-26", nil); err != nil {
		t.Fatal(err)
	}
	put(t, second, &active)
	check(t, "a replaced grant", nil)
}
