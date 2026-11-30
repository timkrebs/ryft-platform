package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex's first round on #270 (D310).

// The Henry estimate reads the profile's weight and sex, which the policy covers from 2026-11-28 (the list ingest's
// Fitness gate reads, model.NamesProfileBody): under another consent, or none, they are not read, and the estimate
// is the birth-year-only one, which is none. The weight is the newest weigh-in the profile serves, and only a manual
// one feeds the estimate: when a newer HealthKit weigh-in exists there is none (HealthKit weight stays behind the
// sync flag, and the stale manual one is not used in its place).
func TestRestingInputsNeedProfileBodyConsent(t *testing.T) {
	sex, birth := "female", 1990
	day := time.Date(2026, time.November, 27, 0, 0, 0, 0, time.UTC)
	manual := &scoring.WeighIn{KG: 70, Source: model.WeightSourceManual, MeasuredAt: day.AddDate(0, 0, -3)}
	healthkit := &scoring.WeighIn{KG: 72, Source: model.WeightSourceHealthKit, MeasuredAt: day.AddDate(0, 0, -1)}
	names, older := &model.Consent{PolicyVersion: "2026-11-28"}, &model.Consent{PolicyVersion: "2026-11-26"}
	for _, tc := range []struct {
		name    string
		consent *model.Consent
		current *scoring.WeighIn
		want    *int
	}{
		// 70 kg, female, age 36: 0.0407 × 70 + 2.90 = 5.749 MJ × 239.006 = 1374.
		{"a policy that names the body data, the newest weigh-in is manual", names, scoring.CurrentWeighIn(manual, nil), ip(1374)},
		{"a newer HealthKit weigh-in", names, scoring.CurrentWeighIn(manual, healthkit), nil},
		{"HealthKit weigh-in only", names, scoring.CurrentWeighIn(nil, healthkit), nil},
		{"no weigh-in", names, nil, nil},
		{"an older policy", older, scoring.CurrentWeighIn(manual, nil), nil},
		{"withdrawn", nil, scoring.CurrentWeighIn(manual, nil), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := restingInputs(model.User{Sex: &sex, BirthYear: &birth, Consent: tc.consent}, tc.current)
			if in.BirthYear == nil || *in.BirthYear != birth {
				t.Fatal("the birth year is not profile body data: it stays")
			}
			if tc.want == nil && (in.WeightKG != nil || in.Sex != nil) {
				t.Fatalf("weight %v and sex %v were read without a consent that names them or a manual newest weigh-in",
					in.WeightKG, in.Sex)
			}
			got := scoring.RestingEstimateKcal(in, day, 1)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("estimate = %v, want %v (nil is none)", describeKcal(got), describeKcal(tc.want))
			}
		})
	}
}

func ip(v int) *int { return &v }

// describeKcal prints an estimate's value, or "none".
func describeKcal(v *int) string {
	if v == nil {
		return "none"
	}
	return strconv.Itoa(*v) + " kcal"
}

// currentGrant is the user's current consent, which a stored resting total is bound to (store.ScoreRow.RestingGrant).
func currentGrant(t *testing.T, st *store.Store, user uuid.UUID) *model.Consent {
	t.Helper()
	u, _, err := st.GetUser(context.Background(), user)
	if err != nil || u.Consent == nil {
		t.Fatalf("current consent: %v", err)
	}
	return u.Consent
}

// A day route never waits on the diary: the diary read has its own short deadline and a diary that does not answer
// reads as unknown intake, with the one fixed warn line, while the day's other reads are served (D310).
func TestDaysDoNotWaitOnTheDiary(t *testing.T) {
	rig := newNutritionRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	owner := rig.account()
	for _, key := range []string{model.FlagNutrition, model.FlagNutritionDiary} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{owner}}); err != nil {
			t.Fatal(err)
		}
	}
	const day = "2026-11-01"
	active, resting := 200, 1400
	if _, err := rig.st.UpsertDailyScore(ctx, owner, store.ScoreRow{DailyScore: model.DailyScore{
		Day: day, ActiveKcal: &active, RestingKcal: &resting}, RestingGrant: currentGrant(t, rig.st, owner)}); err != nil {
		t.Fatal(err)
	}

	// A lock on the diary's meals that nobody releases for the length of the test.
	lock, err := rig.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.Background()) }()
	if _, err := lock.Exec(ctx, `LOCK TABLE nutrition.meals IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/v1/days/" + day, "/v1/days?from=" + day + "&to=" + day} {
		answer := make(chan *httptest.ResponseRecorder, 1)
		go func() { answer <- rig.do(owner, http.MethodGet, path, nil) }()
		var resp *httptest.ResponseRecorder
		select {
		case resp = <-answer:
		case <-time.After(15 * time.Second):
			_ = lock.Rollback(context.Background()) // let the request end before the test does
			<-answer
			t.Fatalf("GET %s waited on the diary", path)
		}
		if resp.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d, want 200 with intake unknown", path, resp.Code)
		}
		var energy *model.DayEnergy
		if strings.HasPrefix(path, "/v1/days/") {
			var detail model.DayDetail
			if err := json.Unmarshal(resp.Body.Bytes(), &detail); err != nil {
				t.Fatal(err)
			}
			energy = detail.Score.Energy
		} else {
			var rows []model.DailyScore
			if err := json.Unmarshal(resp.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
				t.Fatalf("range: %d rows, %v", len(rows), err)
			}
			energy = rows[0].Energy
		}
		if energy == nil || energy.IntakeKcal != nil || energy.ActiveKcal == nil || *energy.ActiveKcal != active ||
			energy.RestingKcal == nil || *energy.RestingKcal != resting || !slices.Equal(energy.Missing, []string{model.EnergyPartIntake}) {
			t.Fatalf("GET %s: the stored parts must be served and intake unknown", path)
		}
	}
	if n := strings.Count(rig.logs.String(), "net energy: diary totals unavailable"); n != 2 {
		t.Fatalf("%d warn lines for two degraded reads, want 2", n)
	}
}
