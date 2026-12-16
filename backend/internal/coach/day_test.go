package coach

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const (
	testToday     = "2027-01-18"
	testYesterday = "2027-01-17"
	testVersion   = "2026-11-26"
)

var testUser = uuid.MustParse("00000000-0000-4000-8000-000000000001")

func versionIs(v string) func(string) bool { return func(got string) bool { return got == v } }

// dayFixture is a user with wearable recovery today and yesterday, a current grant, a plan for both days,
// and every flag on. Each test changes what it is about.
func dayFixture() (Coach, *fakeStore) {
	grant := &model.Consent{PolicyVersion: testVersion, ID: 7}
	birth := 1990
	st := &fakeStore{
		flags: []model.FeatureFlag{flagOn(model.FlagRecoveryCheckin), flagOn(model.FlagTodayRecommendation), flagOn(model.FlagNutrition)},
		subject: model.User{
			ID: testUser, TZ: "UTC", SleepBaseMin: 480, BirthYear: &birth, Consent: grant,
		},
		scores: []model.DailyScore{
			{Day: testYesterday, Recovery: ptr(60), WearableNight: true, Strain: ptr(9.5)},
			{Day: testToday, Recovery: ptr(72), WearableNight: true, BaselineDays: 14},
		},
		nutrition: store.CoachBriefNutrition{
			HasGoal: true, HasProfile: true, YesterdayKcal: ptr(2250.0),
			Plan:      &store.CoachBriefPlan{Version: "plan-v9", CoachingPlan: model.CoachingPlan{EnergyKcal: 2400, ProteinG: 130, CarbsG: 280, FatG: 80}},
			Yesterday: &store.CoachBriefPlan{CoachingPlan: model.CoachingPlan{EnergyKcal: 2300, ProteinG: 130, CarbsG: 270, FatG: 80}},
		},
		decision: &model.CoachDecision{Day: testYesterday, Brief: model.CoachBrief{Stance: "hold"}},
	}
	now := time.Date(2027, 1, 18, 7, 0, 0, 0, time.UTC)
	c := Coach{
		St:     st,
		Policy: Policy{Version: testVersion, Pilot: versionIs(testVersion), NamesStatus: versionIs(testVersion), NamesLog: versionIs(testVersion)},
		Now:    fixedNow(now),
	}
	return c, st
}

func TestDayExplicitServesTheRequestedDay(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.scores = slices.DeleteFunc(st.scores, func(s model.DailyScore) bool { return s.Day == testToday })
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Brief.Day != testToday || out.Brief.Stale {
		t.Fatalf("explicit read of a day without morning input = day %s stale %v, want %s and fresh", out.Brief.Day, out.Brief.Stale, testToday)
	}
	if got := st.morning; len(got) != 1 || got[0].from != testYesterday || got[0].to != testToday || !got[0].checkins {
		t.Fatalf("explicit read asked the morning snapshot for %+v, want %s..%s with check-ins on", got, testYesterday, testToday)
	}
	if !out.Brief.AsOf.Equal(c.Now()) {
		t.Fatalf("as_of = %s, want the clock", out.Brief.AsOf)
	}
}

func TestDayImplicitReadFallsBackToYesterdayWhenTodayHasNoMorningInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		change    func(*fakeStore)
		wantDay   string
		wantStale bool
	}{
		{"today has a wearable night", func(*fakeStore) {}, testToday, false},
		{"today has no input, yesterday has", func(st *fakeStore) {
			st.scores = st.scores[:1]
		}, testYesterday, true},
		{"today has a wearable night without recovery, yesterday has recovery", func(st *fakeStore) {
			st.scores[1].Recovery = nil
		}, testYesterday, true},
		{"today has a check-in only", func(st *fakeStore) {
			st.scores = st.scores[:1]
			st.checkins = map[string]int{testToday: 55}
		}, testToday, false},
		{"neither day has input: stays on today", func(st *fakeStore) {
			st.scores = nil
		}, testToday, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			tc.change(st)
			out, err := c.Day(context.Background(), st.subject, st.flags, testToday, false)
			if err != nil {
				t.Fatal(err)
			}
			if out.Brief.Day != tc.wantDay || out.Brief.Stale != tc.wantStale {
				t.Fatalf("day %s stale %v, want %s and %v", out.Brief.Day, out.Brief.Stale, tc.wantDay, tc.wantStale)
			}
			// An implicit read widens the snapshot by a day so the fallback day's own yesterday is there.
			if got := st.morning[0]; got.from != "2027-01-16" || got.to != testToday {
				t.Fatalf("implicit read asked for %s..%s, want 2027-01-16..%s", got.from, got.to, testToday)
			}
		})
	}
}

func TestDayStaleFallbackDoesNotFallBackOnAnExplicitRead(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.scores = st.scores[:1]
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Brief.Day != testToday || out.Brief.Stale {
		t.Fatalf("explicit read moved to %s (stale %v)", out.Brief.Day, out.Brief.Stale)
	}
}

func TestDayNutritionPilotCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		policy      string
		grant       string
		wantConsent bool
	}{
		{"policy version in force matches the grant", testVersion, testVersion, true},
		{"current policy does not name the pilot", "2026-12-08", "2026-12-08", false},
		{"no policy version in force fails closed", "", testVersion, false},
		{"grant is for another version", "2026-12-08", testVersion, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			c.Policy.Version = tc.policy
			st.subject.Consent.PolicyVersion = tc.grant
			out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
			if tc.policy != tc.grant {
				if !errors.Is(err, store.ErrConsentRequired) || len(st.morning) != 0 || len(st.nutritionArgs) != 0 {
					t.Fatalf("invalid health grant reached the brief: %+v, %v", out.Brief, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			read := st.nutritionArgs[0]
			if (read.grant != nil) != tc.wantConsent {
				t.Fatalf("the Nutrition read got grant %v, want present=%v", read.grant, tc.wantConsent)
			}
			hasConsentMissing := slices.Contains(out.Brief.Setup.Missing, "consent")
			if hasConsentMissing == tc.wantConsent {
				t.Fatalf("setup.missing = %v, consent listed = %v, want %v", out.Brief.Setup.Missing, hasConsentMissing, !tc.wantConsent)
			}
			if (out.Brief.Fuel != nil) != tc.wantConsent {
				t.Fatalf("fuel = %+v, want present=%v", out.Brief.Fuel, tc.wantConsent)
			}
			if (out.NutritionGrant != nil) != tc.wantConsent {
				t.Fatalf("result grant = %v, want present=%v", out.NutritionGrant, tc.wantConsent)
			}
			if !tc.wantConsent {
				if out.Brief.Yesterday == nil {
					t.Fatal("yesterday is still served from the wearable score")
				}
				if out.Brief.Yesterday.Stance != nil || out.Brief.Yesterday.EnergyKcal != nil || out.Brief.Yesterday.EnergyTargetKcal != nil {
					t.Fatalf("yesterday leaked protected fields: %+v", out.Brief.Yesterday)
				}
				if len(st.decisionDays) != 0 {
					t.Fatalf("the decision log was read without a current grant: %v", st.decisionDays)
				}
				if len(out.Brief.Guardrails) != 0 {
					t.Fatalf("guardrails without a grant: %+v", out.Brief.Guardrails)
				}
			}
		})
	}
}

func TestDayUserWithoutAnyConsentFailsClosed(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.subject.Consent = nil
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if !errors.Is(err, store.ErrConsentRequired) || out.Brief.Fuel != nil || out.NutritionGrant != nil || len(st.morning) != 0 {
		t.Fatalf("a user with no consent reached the brief: %+v, %v", out.Brief, err)
	}
	if len(st.periodsArgs) != 0 || len(st.decisionDays) != 0 {
		t.Fatal("status periods or the decision log were read without a consent")
	}
}

func TestDayYesterdayStanceNeedsTheLogNamedInTheGrantAndTheNutritionCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		change   func(*Coach, *fakeStore)
		wantRead bool
	}{
		{"grant names the log", func(*Coach, *fakeStore) {}, true},
		{"no log policy at all", func(c *Coach, _ *fakeStore) { c.Policy.NamesLog = nil }, false},
		{"grant does not name the log", func(c *Coach, _ *fakeStore) { c.Policy.NamesLog = versionIs("other") }, false},
		{"nutrition check fails", func(c *Coach, st *fakeStore) {
			c.Policy.Version = "2026-12-08"
			st.subject.Consent.PolicyVersion = c.Policy.Version
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			tc.change(&c, st)
			out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRead {
				if out.Brief.Yesterday == nil || out.Brief.Yesterday.Stance == nil || *out.Brief.Yesterday.Stance != "hold" {
					t.Fatalf("yesterday = %+v, want the logged stance", out.Brief.Yesterday)
				}
				if !slices.Equal(st.decisionDays, []string{testYesterday}) || st.decisionGrants[0] != st.subject.Consent {
					t.Fatalf("decision read for %v with grant %v, want yesterday under the user's grant", st.decisionDays, st.decisionGrants)
				}
				return
			}
			if len(st.decisionDays) != 0 {
				t.Fatalf("decision log read for %v", st.decisionDays)
			}
			if y := out.Brief.Yesterday; y != nil && y.Stance != nil {
				t.Fatalf("yesterday.stance = %q without the log being named", *y.Stance)
			}
		})
	}
}

func TestDayYesterdayCarriesTheLoggedTargetAndTheDayBeforesPlan(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.decision.Brief.Train.StrainTarget = &model.CoachRange{Min: 8, Max: 12}
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	y := out.Brief.Yesterday
	if y == nil {
		t.Fatal("no yesterday")
	}
	if y.Strain == nil || *y.Strain != 9.5 {
		t.Fatalf("strain = %v, want 9.5 from yesterday's score", y.Strain)
	}
	if y.StrainTarget == nil || *y.StrainTarget != (model.CoachRange{Min: 8, Max: 12}) {
		t.Fatalf("strain target = %+v, want the logged one", y.StrainTarget)
	}
	if y.EnergyKcal == nil || *y.EnergyKcal != 2250 || y.EnergyTargetKcal == nil || *y.EnergyTargetKcal != 2300 {
		t.Fatalf("energy = %v of %v, want 2250 of 2300", y.EnergyKcal, y.EnergyTargetKcal)
	}
	if out.Brief.Fuel == nil || out.Brief.Fuel.EnergyKcal != 2400 {
		t.Fatalf("fuel = %+v, want today's 2400 kcal plan", out.Brief.Fuel)
	}
	if out.NutritionGrant != st.subject.Consent {
		t.Fatal("the result does not carry the grant that admitted the read")
	}
}

func TestDayStatusIsCountedOnlyWithTheTodayRecommendationFlag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		flags      func(all []model.FeatureFlag) []model.FeatureFlag
		wantStatus string
		wantRead   bool
	}{
		{"flag on", func(all []model.FeatureFlag) []model.FeatureFlag { return all }, "sick", true},
		{"flag off", func(all []model.FeatureFlag) []model.FeatureFlag {
			return slices.DeleteFunc(slices.Clone(all), func(f model.FeatureFlag) bool { return f.Key == model.FlagTodayRecommendation })
		}, "", false},
		{"flag disabled", func(all []model.FeatureFlag) []model.FeatureFlag {
			all = slices.Clone(all)
			for i := range all {
				if all[i].Key == model.FlagTodayRecommendation {
					all[i].Enabled = false
				}
			}
			return all
		}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			until := testYesterday
			st.periods = []model.StatusPeriod{{Status: "sick", From: "2027-01-10", Until: &until}}
			out, err := c.Day(context.Background(), st.subject, tc.flags(st.flags), testToday, true)
			if err != nil {
				t.Fatal(err)
			}
			if out.YesterdayStatus != tc.wantStatus {
				t.Fatalf("yesterday status = %q, want %q", out.YesterdayStatus, tc.wantStatus)
			}
			if read := len(st.periodsArgs) == 1; read != tc.wantRead {
				t.Fatalf("status periods read = %v, want %v", st.periodsArgs, tc.wantRead)
			}
			if tc.wantRead {
				want := periodsCall{from: testYesterday, to: testToday, version: testVersion}
				if st.periodsArgs[0] != want {
					t.Fatalf("status read %+v, want %+v", st.periodsArgs[0], want)
				}
			}
			if got := st.nutritionArgs[0].namesStatusWasNil; got == tc.wantRead {
				t.Fatalf("the Nutrition read got a status policy = %v, want %v", !got, tc.wantRead)
			}
		})
	}
}

func TestDayStatusOnTheDayDecidesFromTheOpenPeriod(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.periods = []model.StatusPeriod{
		{Status: "travel", From: "2027-01-01", Until: ptr("2027-01-16")},
		{Status: "sick", From: "2027-01-17"}, // open: also covers today
	}
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.YesterdayStatus != "sick" {
		t.Fatalf("yesterday status = %q, want sick from the open period", out.YesterdayStatus)
	}
	if out.Brief.Stance == "" {
		t.Fatal("no stance")
	}
}

func TestDayCheckinsFlagOffHidesCheckins(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.flags = []model.FeatureFlag{flagOn(model.FlagNutrition)}
	st.scores = st.scores[:1]
	st.checkins = map[string]int{testToday: 60}
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.morning[0].checkins {
		t.Fatal("the snapshot asked for check-ins with the flag off")
	}
	if out.Brief.Day != testYesterday || !out.Brief.Stale {
		t.Fatalf("with check-ins hidden the read stays on %s stale %v, want the fallback to %s", out.Brief.Day, out.Brief.Stale, testYesterday)
	}
}

func TestDayNightsFeedTheRecoverWindowAndHistoryNeedsThreeNights(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		nights      []store.StoredNight
		wantHistory bool
	}{
		{"no nights", nil, false},
		{"two nights", []store.StoredNight{storedNight(17), storedNight(18)}, false},
		{"unparsable nights do not count", []store.StoredNight{
			storedNight(16), storedNight(17), {Day: "2027-01-18", Start: "garbage", End: "2027-01-18T06:30:00Z"},
		}, false},
		{"three nights", []store.StoredNight{storedNight(16), storedNight(17), storedNight(18)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			st.nights = tc.nights
			if _, err := c.Day(context.Background(), st.subject, st.flags, testToday, true); err != nil {
				t.Fatal(err)
			}
			if got := st.nightsArgs[0]; got != [2]string{"2027-01-12", testToday} {
				t.Fatalf("nights read %v, want the seven days to %s", got, testToday)
			}
			if read := len(st.historyEnd) == 1; read != tc.wantHistory {
				t.Fatalf("score history read = %v, want %v", st.historyEnd, tc.wantHistory)
			}
			if tc.wantHistory && st.historyEnd[0] != "2027-01-19" {
				t.Fatalf("history bound %s, want the exclusive end 2027-01-19", st.historyEnd[0])
			}
		})
	}
}

func storedNight(d int) store.StoredNight {
	return store.StoredNight{
		Day:   fmt.Sprintf("2027-01-%02d", d),
		Start: fmt.Sprintf("2027-01-%02dT23:00:00Z", d-1),
		End:   fmt.Sprintf("2027-01-%02dT06:30:00Z", d),
	}
}

func TestDaySetupReflectsAgeAndAccess(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	young := 2015
	st.subject.BirthYear = &young
	st.flags = []model.FeatureFlag{flagOn(model.FlagRecoveryCheckin)}
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"birth_year", "nutrition_access"} {
		if !slices.Contains(out.Brief.Setup.Missing, want) {
			t.Fatalf("setup.missing = %v, want %q", out.Brief.Setup.Missing, want)
		}
	}
	if out.Brief.Setup.State != "incomplete" {
		t.Fatalf("state = %q, want incomplete", out.Brief.Setup.State)
	}
	if st.nutritionArgs[0].pilot {
		t.Fatal("the Nutrition read was told the pilot flag is on")
	}
}

func TestDayModelVersionFollowsTheStoredScore(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.scores[1].ModelVersion = ptr("m-test")
	out, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.ModelVersion != "m-test" {
		t.Fatalf("model version = %q, want the score's", out.ModelVersion)
	}
}

func TestDayInvalidTimezone(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.subject.TZ = "Mars/Olympus_Mons"
	if _, err := c.Day(context.Background(), st.subject, st.flags, testToday, true); err == nil {
		t.Fatal("an unknown time zone was accepted")
	}
	if len(st.morning) != 0 {
		t.Fatal("the store was read before the zone was known")
	}
}

func TestDayStoreErrorsAreReturnedAndStopTheRead(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	for _, method := range []string{
		"CoachBriefMorning", "TrainingLoadDays", "TrainingLoadWorkouts", "FirstCompletedSessionStart",
		"ConsentedStatusPeriods", "StoredNights", "ScoreHistory", "ReadCoachBriefNutrition", "CoachDecision",
	} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			c, st := dayFixture()
			// Every optional read is reached: three nights for the history, a grant for the log.
			st.nights = []store.StoredNight{storedNight(16), storedNight(17), storedNight(18)}
			st.fail = map[string]error{method: boom}
			_, err := c.Day(context.Background(), st.subject, st.flags, testToday, true)
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want the store's", err)
			}
			if st.calls[method] != 1 {
				t.Fatalf("%s called %d times", method, st.calls[method])
			}
		})
	}
}

func TestDayDoesNotReadTheDecisionLogBeforeTheNutritionRead(t *testing.T) {
	t.Parallel()
	c, st := dayFixture()
	st.fail = map[string]error{"ReadCoachBriefNutrition": errors.New("down")}
	if _, err := c.Day(context.Background(), st.subject, st.flags, testToday, true); err == nil {
		t.Fatal("no error")
	}
	if st.calls["CoachDecision"] != 0 {
		t.Fatal("the log was read although the grant was not confirmed")
	}
}
