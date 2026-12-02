package scoring

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The verify pass on #271's round-1 fixes (P1, D311): the 2026-11-26 policy does not name active time, 2026-11-28
// does. Scoring stores active_min only under a current consent to a version in model.NamesProfileBody, whatever
// CONSENT_ENFORCE says; otherwise the column is NULL.

// grantActiveTime gives user a current consent to the policy version that names active time.
func grantActiveTime(t *testing.T, st *store.Store, user uuid.UUID) {
	t.Helper()
	if err := st.GrantConsent(context.Background(), user, goldenPolicy, nil); err != nil {
		t.Fatal(err)
	}
}

// The row carries the consent the active minutes were computed under, for UpsertDailyScore's recheck under the
// consent lock (D311): the grant the day was scored under, nil when it was not computed.
func TestScoreRowCarriesTheActiveGrant(t *testing.T) {
	granted := &model.Consent{ID: 7, PolicyVersion: "2026-11-28"}
	if row := scoreRow(dayScore{day: "2026-11-27", activeGrant: granted}); row.ActiveGrant != granted {
		t.Errorf("ActiveGrant = %v, want %v", row.ActiveGrant, granted)
	}
	if row := scoreRow(dayScore{day: "2026-11-27"}); row.ActiveGrant != nil {
		t.Errorf("ActiveGrant = %v on a day scored without a grant, want nil", row.ActiveGrant)
	}
}

func TestActiveGrant(t *testing.T) {
	for _, tc := range []struct {
		name    string
		consent *model.Consent
		want    bool
	}{
		{"no consent (enforcement off or warn)", nil, false},
		{"2026-11-26, which does not name active time", &model.Consent{PolicyVersion: "2026-11-26"}, false},
		{"a test version", &model.Consent{PolicyVersion: "test"}, false},
		{"2026-11-28, which names it", &model.Consent{PolicyVersion: "2026-11-28"}, true},
		{"the golden users' version", &model.Consent{PolicyVersion: goldenPolicy}, true},
	} {
		got := activeGrant(model.User{Consent: tc.consent})
		if (got != nil) != tc.want || (tc.want && got != tc.consent) {
			t.Errorf("%s: activeGrant = %v, want the user's consent: %v", tc.name, got, tc.want)
		}
	}
	// The lookback reaches the longest workout the duplicate decision sees whole (C3).
	if activeLookback != 48*time.Hour {
		t.Errorf("activeLookback = %v, want 48h", activeLookback)
	}
}

// A 30-minute run without heart rate: under a naming consent the day stores its 30 active minutes; under none
// (enforcement off, so the day is scored at all) or 2026-11-26 the column is NULL and the rest of the day is still
// stored. A later grant of 2026-11-26 over 2026-11-28 clears the stored value on the next pass.
func TestEngineActiveTimeNeedsANamingConsent(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, _, engine := engineDB(t, admin)
	engine.SetConsentMode(config.ModeOff)
	ctx := context.Background()
	const day = "2026-11-27"
	start := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	newUser := func(t *testing.T, policy string) uuid.UUID {
		t.Helper()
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
		run := model.Workout{ID: uuid.New(), Activity: "running", Source: "watch", Start: start, End: start.Add(30 * time.Minute)}
		if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{run}); err != nil {
			t.Fatal(err)
		}
		return user
	}
	activeOf := func(t *testing.T, user uuid.UUID) *int {
		t.Helper()
		if _, err := engine.computeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
		rows, err := st.DailyScores(ctx, user, day, day)
		if err != nil || len(rows) != 1 {
			t.Fatalf("read daily score: %d rows, %v", len(rows), err)
		}
		return rows[0].ActiveMin
	}
	for _, tc := range []struct {
		name, policy string
		want         *int
	}{
		{"2026-11-28", "2026-11-28", ptrTo(30)},
		{"2026-11-26", "2026-11-26", nil},
		{"no consent, enforcement off", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFitnessTile(t, "active_min", activeOf(t, newUser(t, tc.policy)), tc.want)
		})
	}

	t.Run("a later grant of an older version clears it", func(t *testing.T) {
		user := newUser(t, "2026-11-28")
		checkFitnessTile(t, "active_min", activeOf(t, user), ptrTo(30))
		if err := st.GrantConsent(ctx, user, "2026-11-26", nil); err != nil {
			t.Fatal(err)
		}
		checkFitnessTile(t, "active_min", activeOf(t, user), nil)
	})
}
