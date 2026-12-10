package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// CoachBriefMorning reads the stored inputs of the brief's morning in [from, to] from one snapshot: the day's
// scores and, with checkins (the flag recovery.checkin is on), the current check-in recoveries. A check-in is hidden
// once a wearable night exists for its day, so the two reads must see the same commits: with two snapshots a
// wearable score that lands between them leaves its day with neither input and the brief falls back a day. The
// caller checks the flag before using the check-ins; without it none are read.
func (s *Store) CoachBriefMorning(ctx context.Context, user uuid.UUID, from, to string, checkins bool, withoutN2R func(CheckinFacts) int) ([]model.DailyScore, map[string]int, error) {
	var scores []model.DailyScore
	var recoveries map[string]int
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		if scores, err = coachBriefScores(ctx, tx, user, from, to); err != nil {
			return err
		}
		if checkins {
			recoveries, err = s.currentCheckinRecoveries(ctx, tx, user, from, to, withoutN2R)
		}
		return err
	})
	return scores, recoveries, err
}

// coachBriefScores reads only the stored inputs the brief and D331 need.
func coachBriefScores(ctx context.Context, q querier, user uuid.UUID, from, to string) ([]model.DailyScore, error) {
	rows, err := q.Query(ctx, `SELECT day::text,recovery,strain,baseline_days,baseline_hrv_days,baseline_rhr_days,
		calibrating,calibrating_reason,model_version,`+wearableNightSQL+`
		FROM daily_scores d WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date ORDER BY day`, user, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.DailyScore, error) {
		var d model.DailyScore
		err := r.Scan(&d.Day, &d.Recovery, &d.Strain, &d.BaselineDays, &d.BaselineHRVDays, &d.BaselineRHRDays,
			&d.Calibrating, &d.CalibratingReason, &d.ModelVersion, &d.WearableNight)
		if err == nil {
			knownCalibration(&d)
		}
		return d, err
	})
}

// CoachBriefPlan is the served plan and the stored evidence of its goal and class source.
type CoachBriefPlan struct {
	model.CoachingPlan
	Fit            periodization.Fit
	Version        string
	Goal           string
	PlannedSession bool
}

// CoachBriefNutrition holds setup and, under consent, the plans and their fuel evidence.
type CoachBriefNutrition struct {
	HasGoal, HasProfile              bool
	Consented                        bool
	Plan, Yesterday                  *CoachBriefPlan
	YesterdayKcal                    *float64
	TodayEvidence, YesterdayEvidence CoachFuelEvidence
	Availability                     [14]model.Availability
}

// CoachFuelEvidence holds the intake reference, availability and N2R tag for one brief.
type CoachFuelEvidence struct {
	History      [14]energy.BriefFuelDay
	Availability model.Availability
	Tagged       bool
}

// PilotPolicy checks whether a policy names the nutrition pilot. Its zero value uses the model's list.
type PilotPolicy func(string) bool

// Names reports whether the policy version covers pilot processing.
func (p PilotPolicy) Names(version string) bool {
	if p == nil {
		return model.NamesNutritionPilot(version)
	}
	return p(version)
}

// Grant admits a matching current grant only when the serving policy names the pilot.
func (p PilotPolicy) Grant(consent *model.Consent, version string) *model.Consent {
	if p.Names(version) && consent != nil && consent.PolicyVersion == version {
		return consent
	}
	return nil
}

// ReadCoachBriefNutrition reads setup and coaching inputs in one read-only
// snapshot, under the naming grant that admitted the read.
// Two frozen plans can be read without the live walk when both fuel gates are closed.
func (s *Store) ReadCoachBriefNutrition(ctx context.Context, user uuid.UUID, day string, now time.Time, loc *time.Location,
	grant *model.Consent, pilotOn, diaryOn, checkinsOn bool, namesStatus func(string) bool) (CoachBriefNutrition, error) {
	var out CoachBriefNutrition
	if grant == nil {
		return out, nil
	}
	err := s.nutritionTx(ctx, user, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		current, err := currentConsent(ctx, tx, user)
		if err != nil || !sameGrant(current, grant) {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT FROM nutrition.user_goal_profiles WHERE user_id=$1),
			EXISTS (SELECT FROM nutrition.n2r_profiles WHERE user_id=$1)`, user).Scan(&out.HasGoal, &out.HasProfile); err != nil {
			return err
		}
		out.Consented = true
		yesterday := addCivilDays(day, -1)
		if diaryOn {
			totals, err := nutritionEnergyTotals(ctx, tx, user, yesterday, yesterday)
			if err != nil {
				return err
			}
			// Only an item that carries energy makes a value: meals without one stay null, not 0.
			if len(totals) != 0 {
				if total, ok := totals[0].Nutrients["energy_kcal"]; ok {
					kcal := total.KnownSubtotal
					out.YesterdayKcal = &kcal
				}
			}
		}
		if !pilotOn || !out.HasGoal || !out.HasProfile {
			return nil
		}
		goal, err := readCoachingState(ctx, tx, user, false)
		if err != nil {
			return err
		}
		if goal.birthYear == nil || !model.RyftAgeAdult(civilDay(day).Year(), *goal.birthYear) {
			return nil
		}
		plans, frozen, err := frozenCoachBriefPlans(ctx, tx, user, day, now, loc, goal, checkinsOn, namesStatus)
		if err != nil {
			return err
		}
		if !frozen {
			if plans, err = liveCoachBriefPlans(ctx, tx, user, day, now, loc, goal, current, checkinsOn, namesStatus, s.PrivacyPolicyVersion); err != nil {
				return err
			}
		}
		out.Plan, out.Yesterday = plans.Plan, plans.Yesterday
		out.TodayEvidence, out.YesterdayEvidence, out.Availability = plans.TodayEvidence, plans.YesterdayEvidence, plans.Availability
		return nil
	})
	return out, err
}

// liveCoachBriefPlans walks the coaching days as the live briefing does and reads the plans of D and D-1 and the
// gate's days off the result.
func liveCoachBriefPlans(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, now time.Time, loc *time.Location,
	goal *coachingProfile, current *model.Consent, checkinsOn bool, namesStatus func(string) bool, policy string) (CoachBriefNutrition, error) {
	var out CoachBriefNutrition
	p := n2rProfile{Location: loc}
	if err := tx.QueryRow(ctx, `SELECT body_mass_kg,sweat_rate_l_per_h,sweat_na_mg_per_l
		FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.BodyMassKG, &p.SweatRateLPH, &p.SweatSodiumMgL); err != nil {
		return out, err
	}
	namesSex := namedUse(policy, model.NamesSexInCoaching)
	if namesSex != nil && namesSex(current.PolicyVersion) {
		if err := tx.QueryRow(ctx, `SELECT sex FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.Sex); err != nil {
			return out, err
		}
	}
	calendar := n2rCalendar{loc: loc, served: true}
	yesterday := addCivilDays(day, -1)
	// Match the starting history of readN2RHistoryFor for the briefing.
	// The longer history can still carry the last usable weight into D.
	historyStart := addCivilDays(yesterday, -n2rLookback)
	data, err := loadCoaching(ctx, tx, user, p, historyStart, day, now, goal, checkinsOn, namesStatus, calendar, namesSex, true)
	if err != nil {
		return out, err
	}
	out.Plan, out.Yesterday = data.briefPlan(day), data.briefPlan(yesterday)
	if len(data.days) < 16 {
		return out, errors.New("coach brief: coaching history shorter than 16 days")
	}
	ref := func(key string) float64 {
		saved := data.frozen[key]
		if data.sick[key] {
			if protective := saved.protectivePlan(checkinsOn); protective != nil {
				return protective.EnergyKcal
			}
			if _, ok := data.frozen[key]; ok {
				return data.plans[key].Protective.EnergyKcal
			}
		}
		return saved.plan(checkinsOn).EnergyKcal
	}
	evidence := func(key string, back int) CoachFuelEvidence {
		entry := data.briefEvidence[key]
		end := len(data.days) - 1 - back
		for i, d := range data.days[end-14 : end] {
			entry.History[i] = energy.BriefFuelDay{Day: briefFuelDay(civilDay(addCivilDays(key, i-14)), d.Intake, d.Fasting, d.IntakeConfirmed), FrozenEnergy: ref(addCivilDays(key, i-14))}
		}
		return entry
	}
	out.TodayEvidence = evidence(day, 0)
	out.YesterdayEvidence = evidence(yesterday, 1)
	for i := range out.Availability {
		out.Availability[i] = data.briefEvidence[addCivilDays(day, i-13)].Availability
	}
	return out, nil
}

// frozenCoachBriefPlans serves D and D-1 from their frozen rows, without the live coaching walk (the 45 + 14 days
// of workouts, weights, nights and the morning's biometrics), when both qualify. It yields what liveCoachBriefPlans
// does for them, and false (and nothing) when either key has to be live. A key qualifies when
//   - a daily_energy_states row of it was captured at or before now,
//   - it is not today in loc (today's plan is live),
//   - it is on or after the goal profile's active date (loadCoaching plans no earlier day), and
//   - where the status gate marks it sick, the row has the protective variant (a row from before D332 has none and
//     the live one stands in), and
//   - the plan it serves was saved with its fit (a row from coaching 1.2.0 has none; the brief's variants need it, and
//     only the walk knows the day's mass to rebuild it, X2).
//
// It reads the 16 days of frozen rows, status, feedback and intake that cover both fuel gates.
func frozenCoachBriefPlans(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, now time.Time, loc *time.Location,
	goal *coachingProfile, checkinsOn bool, namesStatus func(string) bool) (CoachBriefNutrition, bool, error) {
	var out CoachBriefNutrition
	yesterday, first := addCivilDays(day, -1), addCivilDays(day, -15)
	today, active := now.In(loc).Format(time.DateOnly), goal.active.Format(time.DateOnly)
	// Today is never served frozen: the default request goes straight to the live walk.
	if day == today {
		return out, false, nil
	}
	frozen, err := readFrozenCoachDays(ctx, tx, user, first, day, now)
	if err != nil {
		return out, false, err
	}
	keys := [2]string{day, yesterday}
	for _, key := range keys {
		if _, ok := frozen[key]; !ok || key == today || key < active {
			return out, false, nil
		}
	}
	sick, err := sickStatusDays(ctx, tx, user, first, day, namesStatus)
	if err != nil {
		return out, false, err
	}
	for _, key := range keys {
		if sick[key] && frozen[key].protectivePlan(checkinsOn) == nil || frozen[key].fitMissing(checkinsOn, sick[key]) {
			return out, false, nil
		}
	}
	feedback, err := readDailyFeedback(ctx, tx, user, first, day)
	if err != nil {
		return out, false, err
	}
	intakes, err := readCoachIntake(ctx, tx, user, first, yesterday, now)
	if err != nil {
		return out, false, err
	}
	serve := func(key string) *CoachBriefPlan {
		saved := frozen[key]
		plan := saved.plan(checkinsOn)
		if sick[key] {
			plan = *saved.protectivePlan(checkinsOn)
		}
		return makeBriefPlan(plan, saved.briefFit(checkinsOn, sick[key]), saved.goal, saved.version, feedback[key].Session)
	}
	out.Plan, out.Yesterday = serve(day), serve(yesterday)
	for i := range 15 {
		key := addCivilDays(first, i)
		f, saved := feedback[key], frozen[key]
		ref := saved.plan(checkinsOn).EnergyKcal
		if sick[key] {
			if protective := saved.protectivePlan(checkinsOn); protective != nil {
				ref = protective.EnergyKcal
			} else if _, ok := frozen[key]; ok {
				return CoachBriefNutrition{}, false, nil
			}
		}
		entry := energy.BriefFuelDay{Day: briefFuelDay(civilDay(key), intakes[key].kcal, f.Fasting, f.IntakeComplete), FrozenEnergy: ref}
		if i < 14 {
			out.YesterdayEvidence.History[i] = entry
		}
		if i > 0 {
			out.TodayEvidence.History[i-1] = entry
		}
	}
	if energy.BriefFuelGate(true, out.TodayEvidence.History) || energy.BriefFuelGate(true, out.YesterdayEvidence.History) {
		return CoachBriefNutrition{}, false, nil
	}
	return out, true, nil
}

// briefFuelDay is what the fuel gate reads of a completed day. A fasting day without a log counts as zero intake,
// as loadCoaching reads it.
func briefFuelDay(date time.Time, intake *float64, fasting, confirmed bool) energy.Day {
	if fasting && intake == nil {
		zero := 0.
		intake = &zero
	}
	return energy.Day{Date: date, Intake: intake, Fasting: fasting, IntakeConfirmed: confirmed}
}

func (d coachingData) briefPlan(day string) *CoachBriefPlan {
	state, ok := d.plans[day]
	if !ok {
		return nil
	}
	return makeBriefPlan(state.Plan, state.Fit, state.goal, state.version, state.Feedback.Session)
}

func makeBriefPlan(plan model.CoachingPlan, fit periodization.Fit, goal, version string, session *model.PlannedSession) *CoachBriefPlan {
	return &CoachBriefPlan{
		CoachingPlan: plan, Fit: fit, Goal: goal, Version: version,
		PlannedSession: session != nil && session.Class == plan.SessionClass,
	}
}
