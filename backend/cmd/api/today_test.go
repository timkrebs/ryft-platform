package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/model"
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
