package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestTodayRecommendationReads(t *testing.T) {
	rr := newRecoveryRig(t, func(h *handler) { h.statusPolicyNames = apiStatusPolicy })
	u := rr.user()
	rr.flags(nil, []uuid.UUID{u})
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := rr.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const day = "2026-11-29"
	base, _ := time.Parse(time.DateOnly, day)
	date := func(offset int) string { return base.AddDate(0, 0, offset).Format(time.DateOnly) }
	// Exactly 21 cardio data days before the target, including D − 28.
	// D − 1 has no score. D's own heavy training must only affect Fitness.
	exec(`INSERT INTO daily_scores (user_id,day,trimp,hr_min,hr_workouts)
		SELECT $1,$2::date+n,CASE WHEN n=-28 THEN 400 ELSE 0 END,60,'{}'::uuid[]
		FROM generate_series(-28,-8) AS n`, u, day)
	for offset := -7; offset <= 0; offset++ {
		if offset == -1 {
			continue
		}
		exec(`INSERT INTO daily_scores (user_id,day,trimp,hr_min,hr_workouts,details)
			VALUES ($1,$2::date,0,0,'{}'::uuid[],jsonb_build_object('sleep_start',$3::text,'sleep_end',$4::text))`,
			u, date(offset), date(offset-1)+"T23:00:00+01:00", date(offset)+"T07:00:00+01:00")
	}
	exec(`UPDATE daily_scores SET recovery=72,sleep_has_stages=true,trimp=500,hr_min=60,calibrating_reason='no_hrv',
		baseline_hrv_days=0,baseline_rhr_days=10 WHERE user_id=$1 AND day=$2::date`, u, day)
	exec(`INSERT INTO athlete_status_periods (user_id,status,from_date,until_date)
		VALUES ($1,'sick',$2::date,$3::date), ($1,'on_break',$4::date,$4::date)`,
		u, date(-10), day, date(-11))

	assertDay := func(offset int) model.DailyScore {
		t.Helper()
		day := date(offset)
		var detail model.DayDetail
		rr.call(u, http.MethodGet, "/v1/days/"+day, nil, 200, &detail)
		return detail.Score
	}
	assertNull := func(d model.DailyScore) {
		t.Helper()
		if d.StrainTarget != nil || d.SleepRegularity != nil || d.SocialJetlagMin != nil || d.AthleteStatus != nil {
			t.Fatalf("M3 fields must be null: %+v", d)
		}
	}
	trend := func() model.Trend {
		t.Helper()
		var out model.Trend
		rr.call(u, http.MethodGet, "/v1/trends?metric=recovery&to="+day, nil, 200, &out)
		return out
	}
	assertNull(assertDay(0))
	if periods := trend().StatusPeriods; periods == nil || len(periods) != 0 {
		t.Fatalf("flag off periods: %+v", periods)
	}
	setTodayFlag(t, rr.st, true, u)
	setStrainTargetFlag(t, rr.st, u)
	withStatus := assertDay(0)
	if withStatus.StrainTarget != nil || withStatus.AthleteStatus == nil || *withStatus.AthleteStatus != model.StatusSick ||
		withStatus.SleepRegularity == nil || *withStatus.SleepRegularity != 100 ||
		withStatus.SocialJetlagMin == nil || *withStatus.SocialJetlagMin != 0 {
		t.Fatalf("status day: %+v", withStatus)
	}
	if periods := trend().StatusPeriods; len(periods) != 1 || periods[0].From != date(-10) {
		t.Fatalf("unclipped overlapping periods: %+v", periods)
	}
	assertNull(assertDay(-1))
	if err := rr.st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	assertFreshTarget := func(d model.DailyScore) {
		t.Helper()
		target := d.StrainTarget
		if d.AthleteStatus != nil || target == nil || target.RecoverySource != model.RecoverySourceWearable ||
			target.Min != 12.2 || target.Max != 16.2 || target.Form == nil || *target.Form != 100 ||
			target.FormState == nil || *target.FormState != model.FormFresh {
			t.Fatalf("after withdrawal, expected D − 1's fresh target: %+v, target %+v", d, target)
		}
		if d.TrainingLoad == nil || d.TrainingLoad.Cardio.Acute7D != 500 {
			t.Fatalf("Fitness load should include D: %+v", d.TrainingLoad)
		}
	}
	assertFreshTarget(assertDay(0))
	var days []model.DailyScore
	rr.call(u, http.MethodGet, "/v1/days?from="+day+"&to="+day, nil, 200, &days)
	if len(days) != 1 {
		t.Fatalf("one scored day: %+v", days)
	}
	assertFreshTarget(days[0])
	if periods := trend().StatusPeriods; periods == nil || len(periods) != 0 {
		t.Fatalf("periods after consent withdrawal: %+v", periods)
	}
	var status model.StatusState
	rr.call(u, http.MethodGet, meStatusPath, nil, 200, &status)
	if len(status.Periods) != 2 || status.Periods[0].From != date(-10) {
		t.Fatalf("stored periods after withdrawal: %+v", status)
	}

	for _, test := range []struct {
		offset   int
		reason   *string
		recovery *int
	}{
		{1, ptr(model.CalibratingShortHistory), ptr(50)},
		{2, ptr(model.CalibratingShortHistory), ptr(72)},
		{3, nil, ptr(72)},
		{4, ptr(model.CalibratingNoRHR), ptr(72)},
		{5, nil, nil},
	} {
		exec(`INSERT INTO daily_scores (user_id,day,recovery,calibrating_reason,baseline_hrv_days,baseline_rhr_days,sleep_has_stages)
			VALUES ($1,$2::date,$3,$4,0,0,$5)`, u, date(test.offset), test.recovery, test.reason, test.offset >= 2 && test.offset <= 4)
	}
	exec(`INSERT INTO recovery_checkins (user_id,wake_date,bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,
		perceived_freshness,soreness,sleep_duration_min,recovery_score,components,model_version)
		VALUES ($1,$2::date,$3,$4,0,1,1,false,480,60,'{}'::jsonb,'test.1')`,
		u, date(1), base.Add(23*time.Hour), base.Add(31*time.Hour))
	checkin := assertDay(1).StrainTarget
	if checkin == nil || checkin.RecoverySource != model.RecoverySourceCheckin || checkin.Recovery != 60 {
		t.Fatalf("calibrating day with check-in recovery of 60: %+v", checkin)
	}
	for _, offset := range []int{2, 3, 5} {
		if target := assertDay(offset).StrainTarget; target != nil {
			t.Errorf("day %s must withhold target: %+v", date(offset), target)
		}
	}
	if target := assertDay(4).StrainTarget; target == nil || target.RecoverySource != model.RecoverySourceWearable {
		t.Fatalf("no_rhr should keep the wearable target: %+v", target)
	}
	rr.flags(nil, nil)
	if target := assertDay(1).StrainTarget; target != nil {
		t.Fatalf("check-in flag off: %+v", target)
	}
}

func setStrainTargetFlag(t *testing.T, st *store.Store, users ...uuid.UUID) {
	t.Helper()
	if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagTodayStrainTarget,
		Enabled: true, AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
}

func TestDailyScoreStrainTargetGate(t *testing.T) {
	rr := newRecoveryRig(t, func(h *handler) { h.statusPolicyNames = apiStatusPolicy })
	user := rr.user()
	const day = "2026-11-29"
	// As in TestTodayRecommendationReads, D − 28 supplies the 21st cardio data day
	// and all 400 units of load. The equal sleep windows qualify for both sleep fields.
	_, err := rr.pool.Exec(t.Context(), `INSERT INTO daily_scores
		(user_id,day,trimp,hr_min,hr_workouts,recovery,sleep_has_stages,calibrating_reason,baseline_hrv_days,baseline_rhr_days,details)
		SELECT $1,$2::date+n,CASE WHEN n=-28 THEN 400 ELSE 0 END,CASE WHEN n<=-8 THEN 60 ELSE 0 END,
			'{}'::uuid[],CASE WHEN n=0 THEN 72 END,n=0,'no_hrv',0,10,
			jsonb_build_object('sleep_start',($2::date+n-1)::text||'T23:00:00Z','sleep_end',($2::date+n)::text||'T07:00:00Z')
		FROM generate_series(-28,0) AS n WHERE n <> -1`, user, day)
	if err != nil {
		t.Fatal(err)
	}

	check := func(targetOn, recommendationOn bool) {
		t.Helper()
		if on, err := rr.st.StrainTargetEnabled(t.Context(), user); err != nil || on != targetOn {
			t.Fatalf("StrainTargetEnabled = %t, %v; want %t", on, err, targetOn)
		}
		var detail model.DayDetail
		rr.call(user, http.MethodGet, "/v1/days/"+day, nil, http.StatusOK, &detail)
		var days []model.DailyScore
		rr.call(user, http.MethodGet, "/v1/days?from="+day+"&to="+day, nil, http.StatusOK, &days)
		if len(days) != 1 {
			t.Fatalf("got %d scores, want one", len(days))
		}
		for _, score := range []model.DailyScore{detail.Score, days[0]} {
			target := score.StrainTarget
			if (target != nil) != targetOn || (target != nil && (target.Form == nil || *target.Form != 100 || target.Min != 12.2)) {
				t.Errorf("target gate %t, recommendation gate %t: target %+v", targetOn, recommendationOn, target)
			}
			if (score.SleepRegularity != nil) != recommendationOn || (score.SocialJetlagMin != nil) != recommendationOn || score.AthleteStatus != nil {
				t.Errorf("target gate %t, recommendation gate %t: unexpected sleep fields or status", targetOn, recommendationOn)
			}
		}
	}

	setStrainTargetFlag(t, rr.st, uuid.New()) // 0 %, another account on the allow-list
	check(false, false)
	setTodayFlag(t, rr.st, true, user)
	if err := rr.st.DeleteFlag(t.Context(), model.FlagTodayStrainTarget); err != nil {
		t.Fatal(err)
	}
	check(false, true) // missing target row
	setStrainTargetFlag(t, rr.st, user)
	check(true, true)

	setTodayFlag(t, rr.st, false, user)
	check(true, false)
	resp := rr.do(user, http.MethodGet, coachBriefPath, nil)
	if resp.Code != http.StatusNotFound || errorCode(t, resp.Body.Bytes()) != "" {
		t.Fatalf("target-only coach brief: %d %s", resp.Code, resp.Body)
	}

	// The kill switch: enabled false with the account allow-listed is off.
	if _, _, err := rr.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagTodayStrainTarget,
		Enabled: false, RolloutPct: 100, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	setStrainTargetFlag(t, rr.st, user)

	// A stored sick period still hides the target once the coach is off (class 7: turning
	// today.recommendation off does not reopen what the status closed); athlete_status stays unserved.
	if _, err := rr.pool.Exec(t.Context(), `INSERT INTO athlete_status_periods (user_id,status,from_date)
		VALUES ($1,'sick',$2::date)`, user, day); err != nil {
		t.Fatal(err)
	}
	var detail model.DayDetail
	rr.call(user, http.MethodGet, "/v1/days/"+day, nil, http.StatusOK, &detail)
	var days []model.DailyScore
	rr.call(user, http.MethodGet, "/v1/days?from="+day+"&to="+day, nil, http.StatusOK, &days)
	if len(days) != 1 {
		t.Fatalf("got %d scores, want one", len(days))
	}
	for _, score := range []model.DailyScore{detail.Score, days[0]} {
		if score.StrainTarget != nil || score.AthleteStatus != nil || score.SleepRegularity != nil {
			t.Errorf("sick day with the coach off: target %+v, status %v, regularity %v",
				score.StrainTarget, score.AthleteStatus, score.SleepRegularity)
		}
	}
}

func TestTargetRecoveryForDayWearer(t *testing.T) {
	day := model.DailyScore{Day: "2026-12-02", Recovery: ptr(50)}
	got, source, ok := coach.TargetRecovery(day, map[string]int{day.Day: 60})
	if got != 60 || source != model.RecoverySourceCheckin || !ok {
		t.Errorf("target recovery = %d (%s, %t), want 60 (checkin, true)", got, source, ok)
	}
	if _, _, ok := coach.TargetRecovery(day, nil); ok {
		t.Error("non-wearable night without a check-in supplied target recovery")
	}
}
