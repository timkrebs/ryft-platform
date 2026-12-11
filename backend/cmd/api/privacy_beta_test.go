package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const publishedPrivacyPolicy = "2026-12-08"

type beforePilotBody struct {
	*strings.Reader
	before func()
}

func (b *beforePilotBody) Read(p []byte) (int, error) {
	if b.before != nil {
		b.before()
		b.before = nil
	}
	return b.Reader.Read(p)
}

func TestPilotWritesRejectWithdrawalAfterAdmission(t *testing.T) {
	rig := newNutritionRig(t, useNutritionPilotPolicy)
	ctx := t.Context()
	for _, tc := range []struct {
		name, path, body, table string
	}{
		{"N2R profile", nutritionPrefix + "/n2r/profile", `{"body_mass_kg":70}`, "n2r_profiles"},
		{"coaching goal", "/v1/users/goal-profile", `{"goal":"FAT_LOSS_RECOMP","height_cm":172}`, "user_goal_profiles"},
		{"coaching feedback", "/v1/coaching/feedback/" + time.Now().UTC().Format(time.DateOnly),
			`{"intake_complete":true}`, "coaching_feedback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := rig.account()
			if _, err := rig.pool.Exec(ctx, "UPDATE users SET birth_year=1990 WHERE id=$1", user); err != nil {
				t.Fatal(err)
			}
			if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true,
				AllowUserIDs: []uuid.UUID{user}}); err != nil {
				t.Fatal(err)
			}
			if tc.table == "coaching_feedback" {
				res := rig.do(user, http.MethodPut, "/v1/users/goal-profile", `{"goal":"FAT_LOSS_RECOMP","height_cm":172}`)
				if res.Code != http.StatusOK {
					t.Fatalf("enroll for feedback: %d", res.Code)
				}
			}
			body := &beforePilotBody{Reader: strings.NewReader(tc.body), before: func() {
				if err := rig.st.RevokeConsent(ctx, user); err != nil {
					t.Fatal(err)
				}
			}}
			req := httptest.NewRequest(http.MethodPut, tc.path, body)
			req.Header.Set("Authorization", "Bearer "+user.String())
			res := httptest.NewRecorder()
			rig.srv.ServeHTTP(res, req)
			if body.before != nil {
				t.Fatal("request never reached body decoding after admission")
			}
			var rows int
			if err := rig.pool.QueryRow(ctx, "SELECT count(*) FROM nutrition."+tc.table+" WHERE user_id=$1", user).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired || rows != 0 {
				t.Fatalf("write after withdrawal: HTTP %d, rows %d", res.Code, rows)
			}
		})
	}
}

func TestRetainedN2RDoesNotChangeClosedPilotRecommendations(t *testing.T) {
	rr := newRecoveryRig(t, func(h *handler) { h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy })
	user := rr.user()
	rr.flags(nil, []uuid.UUID{user})
	setTodayFlag(t, rr.st, true, user)
	setStrainTargetFlag(t, rr.st, user)
	day := rr.now.Format(time.DateOnly)
	var original model.RecoveryCheckin
	rr.call(user, http.MethodPut, checkins+day, night(day, 6, 6), http.StatusOK, &original)
	if _, err := rr.pool.Exec(t.Context(), `INSERT INTO daily_scores(user_id,day) VALUES($1,$2)`, user, day); err != nil {
		t.Fatal(err)
	}
	read := func() (model.CoachBrief, model.StrainTarget) {
		t.Helper()
		var brief model.CoachBrief
		rr.call(user, http.MethodGet, coachBriefPath+"?day="+day, nil, http.StatusOK, &brief)
		var d model.DayDetail
		rr.call(user, http.MethodGet, "/v1/days/"+day, nil, http.StatusOK, &d)
		if d.Score.StrainTarget == nil {
			t.Fatal("expected a check-in Strain target")
		}
		return brief, *d.Score.StrainTarget
	}
	without, target := read()
	withN2R := scoring.CheckinScore(scoring.CheckinInput{
		Bedtime: original.Bedtime, WakeTime: original.WakeTime, TZOffsetSec: original.TZOffsetSec,
		Quality: original.PerceivedSleepQuality, Freshness: original.PerceivedFreshness, N2R: ptr(0),
	}).RecoveryScore
	if withN2R == original.RecoveryScore {
		t.Fatal("fixture must change recovery when N2R is included")
	}
	if _, err := rr.pool.Exec(t.Context(), `UPDATE recovery_checkins
		SET recovery_score=$3, components=jsonb_set(components, '{n2r}', '0')
		WHERE user_id=$1 AND wake_date=$2`, user, day, withN2R); err != nil {
		t.Fatal(err)
	}
	with, retainedTarget := read()
	if !reflect.DeepEqual(with, without) || !reflect.DeepEqual(retainedTarget, target) {
		t.Fatalf("retained pilot evidence changed recommendations: stance %s -> %s, target recovery %d -> %d",
			without.Stance, with.Stance, target.Recovery, retainedTarget.Recovery)
	}
	var saved model.RecoveryCheckin
	rr.call(user, http.MethodGet, checkins+day, nil, http.StatusOK, &saved)
	if saved.Components.N2R == nil || saved.RecoveryScore != withN2R {
		t.Fatal("retained check-in changed on its read path")
	}
}

func TestAPIPolicyRollbackClosesDraftUses(t *testing.T) {
	rig := newNutritionRig(t, func(h *handler) { h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy })
	user := rig.account(true)
	ctx := t.Context()
	if err := rig.st.GrantConsent(ctx, user, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	setTodayFlag(t, rig.st, true, user)
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, meStatusPath, `{"status":"sick"}`},
		{http.MethodPut, nutritionPrefix + "/n2r/profile", `{"body_mass_kg":70}`},
		{http.MethodGet, "/v1/coaching/daily-briefing", ""},
		{http.MethodGet, coachBriefPath, ""},
	} {
		res := rig.do(user, tc.method, tc.path, tc.body)
		if res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired {
			t.Errorf("%s %s: got %d, want 403 consent_required", tc.method, tc.path, res.Code)
		}
	}
	res := rig.do(user, http.MethodGet, meStatusPath, nil)
	var retained model.StatusState
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &retained) != nil || len(retained.Periods) != 0 {
		t.Fatal("refused status write must leave no period")
	}
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagRecoveryCheckin, Enabled: true,
		AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	workout := uuid.New()
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if _, err := rig.pool.Exec(ctx, "UPDATE users SET sex='female',tz='UTC' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, `INSERT INTO workouts(id,user_id,activity,start_at,end_at,source)
		VALUES($1,$2,'running',$3,$4,'test')`, workout, user, at, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, `INSERT INTO workout_ratings(user_id,workout_id,session_rpe)
		VALUES($1,$2,8)`, user, workout); err != nil {
		t.Fatal(err)
	}
	day := at.Format(time.DateOnly)
	if _, err := rig.pool.Exec(ctx, "INSERT INTO daily_scores(user_id,day,hr_workouts) VALUES($1,$2,'{}')", user, day); err != nil {
		t.Fatal(err)
	}
	res = rig.do(user, http.MethodGet, "/v1/days/"+day, nil)
	var detail model.DayDetail
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &detail) != nil || detail.Score.TrainingLoad == nil {
		t.Fatalf("day load is unavailable: HTTP %d", res.Code)
	}
	want := math.Round(scoring.RatedWorkoutTRIMP(60, 8, nil)*10) / 10
	if detail.Score.TrainingLoad.Cardio.Acute7D != want {
		t.Fatal("day load did not use the sex-neutral weighting")
	}
}

func TestBetaScopeWrites(t *testing.T) {
	const draft = "2026-12-17"
	rig := newNutritionRig(t, func(h *handler) { h.beta.PrivacyPolicyVersion = draft })
	user := rig.account()
	for _, key := range []string{model.FlagNutrition, model.FlagNutritionDiary, model.FlagHydration, model.FlagTodayRecommendation} {
		if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{"PUT", "/v1/hydration/tags/" + uuid.NewString(), `{"revision":0,"name":"Bottle","volume_ml":500,"drink_type":"water","default_mode":"instant"}`},
		{"PUT", nutritionPrefix + "/n2r/profile", `{"body_mass_kg":70}`},
		{"POST", nutritionPrefix + "/meals", "{}"},
		{"POST", nutritionPrefix + "/recognition/" + uuid.NewString() + "/confirm", "{}"},
		{"GET", coachBriefPath, ""},
		{"GET", "/v1/coaching/daily-briefing", ""},
	} {
		res := rig.do(user, tc.method, tc.path, tc.body)
		if res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired {
			t.Errorf("%s: got %d, want 403 consent_required", tc.path, res.Code)
		}
	}
}

func TestDraftDiaryReadsAndErasure(t *testing.T) {
	var h *handler
	rig := newNutritionRig(t, func(handler *handler) { h = handler; h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy })
	user := rig.account()
	ctx := t.Context()
	for _, key := range []string{model.FlagNutritionDiary, model.FlagHydration} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(method, path string, body any, status int, out any) {
		t.Helper()
		res := rig.do(user, method, nutritionPrefix+path, body)
		if res.Code != status {
			t.Fatalf("%s %s: HTTP %d", method, path, res.Code)
		}
		if out != nil {
			if err := json.Unmarshal(res.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	at := time.Now().UTC().AddDate(0, 0, -1)
	date := at.Format(time.DateOnly)
	meal, _ := logCompleteNutritionMeal(t, at, check)
	check("PUT", "/goals", model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 3000}}, 200, nil)
	if _, err := rig.pool.Exec(ctx, "UPDATE users SET birth_year=1990,sex='female',weight_manual_kg=70,weight_manual_at=now() WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, "INSERT INTO daily_scores(user_id,day,active_kcal) VALUES($1,$2,200)", user, date); err != nil {
		t.Fatal(err)
	}
	log := model.HydrationLogInput{ClientLogID: uuid.New(), VolumeML: 500, DrinkType: "water", LoggedAt: at, Timezone: "UTC", Source: "manual"}
	if res := rig.do(user, "POST", "/v1/hydration/logs", log); res.Code != 201 {
		t.Fatalf("seed drink: %d", res.Code)
	}
	for _, tc := range []struct{ serving, grant string }{
		{publishedPrivacyPolicy, publishedPrivacyPolicy}, {publishedPrivacyPolicy, "2026-12-17"}, {"2026-12-17", publishedPrivacyPolicy}, {"2026-12-17", "2026-12-17"},
	} {
		h.beta.PrivacyPolicyVersion = tc.serving
		version := tc.grant
		if err := rig.st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
		published := version == publishedPrivacyPolicy && tc.serving == publishedPrivacyPolicy
		var daily model.NutritionDaily
		var summary []model.NutritionDaily
		check("GET", "/daily?date="+date, nil, 200, &daily)
		check("GET", "/summary?from="+date+"&to="+date, nil, 200, &summary)
		if len(summary) != 1 {
			t.Fatal("missing summary day")
		}
		for _, d := range []model.NutritionDaily{daily, summary[0]} {
			if d.Meals != 1 || d.Items != 1 || (d.QualityScore != nil) != published || (d.NutritionScore != nil) != published || d.GlucoseScore != nil || len(d.MealGlucoseScores) != 0 {
				t.Fatalf("%s: unexpected diary scores or counts", version)
			}
		}
		var detail model.DayDetail
		res := rig.do(user, "GET", "/v1/days/"+date, nil)
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &detail) != nil {
			t.Fatalf("day: %d", res.Code)
		}
		if !published && !strings.Contains(res.Body.String(), `"net_kcal":null`) {
			t.Fatal("expected explicit null net energy")
		}
		e := detail.Score.Energy
		if e == nil || e.RestingSource == nil || *e.RestingSource != model.RestingSourceEstimated || e.RestingKcal == nil || (e.IntakeKcal != nil) != published || (e.NetKcal != nil) != published {
			t.Fatalf("%s: unexpected day energy", version)
		}
		var drink model.HydrationDay
		var drinks []model.HydrationDay
		for path, out := range map[string]any{"daily?date=" + date: &drink, "summary?from=" + date + "&to=" + date: &drinks} {
			r := rig.do(user, "GET", "/v1/hydration/"+path, nil)
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), out) != nil {
				t.Fatalf("drinks: %d", r.Code)
			}
		}
		if len(drinks) != 1 {
			t.Fatal("missing drink summary day")
		}
		for _, d := range []model.HydrationDay{drink, drinks[0]} {
			want := 2500
			if published {
				want = 2310
			}
			if d.LogCount != 1 || d.VolumeML != 500 || d.Goal.BaseML != want || (d.Goal.BodyMassKG != nil) != published {
				t.Fatalf("%s: unexpected retained drink or goal", version)
			}
		}
	}
	post := rig.do(user, "POST", nutritionPrefix+"/meals", "{}")
	if post.Code != 403 || errorCode(t, post.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("new meal: %d", post.Code)
	}
	if res := rig.do(user, http.MethodDelete, nutritionPrefix+"/meals/"+meal.ID.String(), nil); res.Code != http.StatusNoContent {
		t.Fatalf("delete stored meal: got %d, want 204", res.Code)
	}
}

func TestCoreBetaKeepsProfileStatusAndAge(t *testing.T) {
	rig := newNutritionRig(t, func(h *handler) { h.beta.PrivacyPolicyVersion = "2026-12-17" })
	user := rig.account()
	setTodayFlag(t, rig.st, false, user)
	setStrainTargetFlag(t, rig.st, user) // #374 (D433): the target has its own per-account gate
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagRyftAge, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(t.Context(), "UPDATE users SET birth_year=1990 WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	profile := profileResponse(t, rig, user, http.MethodPatch, `{"sex":"female"}`, http.StatusOK)
	assertProfileFields(t, profile, map[string]any{"sex": "female"})
	if res := rig.do(user, "GET", agePath, nil); res.Code != 200 {
		t.Fatalf("age: %d", res.Code)
	}
	if res := rig.do(user, "PUT", meStatusPath, `{"status":"on_break"}`); res.Code != 404 {
		t.Fatalf("set status: %d", res.Code)
	}
	date := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	if _, err := rig.pool.Exec(t.Context(), "INSERT INTO athlete_status_periods(user_id,status,from_date) VALUES($1,'sick',$2)", user, date); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(t.Context(), "INSERT INTO daily_scores(user_id,day,recovery,sleep_has_stages,calibrating,baseline_days,baseline_hrv_days,baseline_rhr_days) VALUES($1,$2,72,true,false,10,10,10)", user, date); err != nil {
		t.Fatal(err)
	}
	day := func() model.DailyScore {
		t.Helper()
		res := rig.do(user, "GET", "/v1/days/"+date, nil)
		var d model.DayDetail
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &d) != nil {
			t.Fatalf("day: %d", res.Code)
		}
		return d.Score
	}
	var retained model.StatusState
	res := rig.do(user, http.MethodGet, meStatusPath, nil)
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &retained) != nil || len(retained.Periods) != 1 {
		t.Fatal("stored period unavailable with coach off")
	}
	if day().StrainTarget != nil {
		t.Fatal("target served with coach off")
	}
	setTodayFlag(t, rig.st, true, user)
	if d := day(); d.AthleteStatus == nil || *d.AthleteStatus != model.StatusSick || d.StrainTarget != nil {
		t.Fatal("retained period did not suppress target")
	}
	setTodayFlag(t, rig.st, false, user)
	for range 2 {
		res := rig.do(user, "DELETE", meStatusPath, nil)
		if res.Code != 204 || res.Body.Len() != 0 {
			t.Fatalf("erase status: %d", res.Code)
		}
	}
	setTodayFlag(t, rig.st, true, user)
	if d := day(); d.AthleteStatus != nil || d.StrainTarget == nil {
		t.Fatal("deletion did not restore eligible target")
	}
}

func TestUnpublishedBetaConsentRefused(t *testing.T) {
	h := &handler{}
	h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy
	req := httptest.NewRequest(http.MethodPost, "/v1/me/consent", strings.NewReader(`{"policy_version":"2026-12-17"}`))
	res := httptest.NewRecorder()
	h.postConsent(res, req)
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("draft consent: got %d, want 422", res.Code)
	}
}

func TestDiaryWriteRechecksGrantAfterAdmission(t *testing.T) {
	rig := newNutritionRig(t, func(h *handler) { h.beta.PrivacyPolicyVersion = publishedPrivacyPolicy })
	grantPool, err := pgxpool.NewWithConfig(t.Context(), rig.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(grantPool.Close)
	grants := store.New(grantPool)
	for _, change := range []string{"narrower", "withdrawn", "same version regranted"} {
		t.Run(change, func(t *testing.T) {
			ctx, user := t.Context(), rig.account()
			if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
				t.Fatal(err)
			}
			res := rig.do(user, "POST", nutritionPrefix+"/foods/custom", model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Fixture"})
			var food model.FoodDetail
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &food) != nil {
				t.Fatalf("food: %d", res.Code)
			}
			data, err := json.Marshal(model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: time.Now(), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry", Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}}})
			if err != nil {
				t.Fatal(err)
			}
			body := &beforePilotBody{Reader: strings.NewReader(string(data)), before: func() {
				if change == "narrower" {
					if err := grants.GrantConsent(ctx, user, "2026-12-17", nil); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := grants.RevokeConsent(ctx, user); err != nil {
					t.Fatal(err)
				}
				if change == "same version regranted" {
					if err := grants.GrantConsent(ctx, user, publishedPrivacyPolicy, nil); err != nil {
						t.Fatal(err)
					}
				}
			}}
			req := httptest.NewRequest(http.MethodPost, nutritionPrefix+"/meals", body)
			req.Header.Set("Authorization", "Bearer "+user.String())
			res = httptest.NewRecorder()
			rig.srv.ServeHTTP(res, req)
			var rows int
			if err := rig.pool.QueryRow(ctx, "SELECT count(*) FROM nutrition.meals WHERE user_id=$1", user).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if body.before != nil || res.Code != 403 || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired || rows != 0 {
				t.Fatalf("stale meal: HTTP %d, rows %d", res.Code, rows)
			}
		})
	}
}
