package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// CoachBriefMorning reads the stored inputs of the brief's morning in [from, to] from one snapshot: the day's
// scores and, with checkins (the flag recovery.checkin is on), the current check-in recoveries. A check-in is hidden
// once a wearable night exists for its day, so the two reads must see the same commits: with two snapshots a
// wearable score that lands between them leaves its day with neither input and the brief falls back a day. The
// caller checks the flag before using the check-ins; without it none are read.
func (s *Store) CoachBriefMorning(ctx context.Context, user uuid.UUID, from, to string, checkins bool) ([]model.DailyScore, map[string]int, error) {
	var scores []model.DailyScore
	var recoveries map[string]int
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		if scores, err = coachBriefScores(ctx, tx, user, from, to); err != nil {
			return err
		}
		if checkins {
			recoveries, err = currentCheckinRecoveries(ctx, tx, user, from, to)
		}
		return err
	})
	return scores, recoveries, err
}

// coachBriefScores reads only the stored inputs the brief and D331 need.
func coachBriefScores(ctx context.Context, q querier, user uuid.UUID, from, to string) ([]model.DailyScore, error) {
	rows, err := q.Query(ctx, `SELECT day::text,recovery,strain,baseline_days,baseline_hrv_days,baseline_rhr_days,
		calibrating,calibrating_reason,`+wearableNightSQL+`
		FROM daily_scores d WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date ORDER BY day`, user, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.DailyScore, error) {
		var d model.DailyScore
		err := r.Scan(&d.Day, &d.Recovery, &d.Strain, &d.BaselineDays, &d.BaselineHRVDays, &d.BaselineRHRDays,
			&d.Calibrating, &d.CalibratingReason, &d.WearableNight)
		if err == nil {
			knownCalibration(&d)
		}
		return d, err
	})
}

// CoachBriefPlan is the served plan and the stored evidence of its goal and class source.
type CoachBriefPlan struct {
	model.CoachingPlan
	Goal           string
	PlannedSession bool
}

// CoachBriefNutrition holds setup and, under consent, the served plans and fuel evidence.
// History carries only what the fuel gate reads of a day: its date, intake, fasting and confirmation.
type CoachBriefNutrition struct {
	HasGoal, HasProfile bool
	Consented           bool
	Plan, Yesterday     *CoachBriefPlan
	YesterdayKcal       *float64
	History             [14]energy.Day
	FrozenEnergy        [14]float64
}

// coachBriefPlans are the coaching parts of CoachBriefNutrition: the plans of D and D-1 and the gate's 14 days.
type coachBriefPlans struct {
	plan, yesterday *CoachBriefPlan
	history         [14]energy.Day
	frozenEnergy    [14]float64
}

// ReadCoachBriefNutrition reads profile presence for setup. It reads coaching
// inputs in one read-only snapshot, only under the grant that admitted the read.
// A day whose plan and its day before are both frozen is served from the frozen rows alone
// (frozenCoachBriefPlans); any other day runs the live coaching walk (liveCoachBriefPlans).
func (s *Store) ReadCoachBriefNutrition(ctx context.Context, user uuid.UUID, day string, now time.Time, loc *time.Location,
	grant *model.Consent, pilotOn, diaryOn, checkinsOn bool, namesStatus func(string) bool) (CoachBriefNutrition, error) {
	var out CoachBriefNutrition
	err := s.nutritionTx(ctx, user, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT FROM nutrition.user_goal_profiles WHERE user_id=$1),
			EXISTS (SELECT FROM nutrition.n2r_profiles WHERE user_id=$1)`, user).Scan(&out.HasGoal, &out.HasProfile); err != nil {
			return err
		}
		if grant == nil {
			return nil
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil || !sameGrant(current, grant) {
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
		goal, err := readCoachingProfile(ctx, tx, user, false)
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
			if plans, err = liveCoachBriefPlans(ctx, tx, user, day, now, loc, goal, current, checkinsOn, namesStatus); err != nil {
				return err
			}
		}
		out.Plan, out.Yesterday, out.History, out.FrozenEnergy = plans.plan, plans.yesterday, plans.history, plans.frozenEnergy
		return nil
	})
	return out, err
}

// liveCoachBriefPlans walks the coaching days as the live briefing does and reads the plans of D and D-1 and the
// gate's days off the result.
func liveCoachBriefPlans(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, now time.Time, loc *time.Location,
	goal *coachingProfile, current *model.Consent, checkinsOn bool, namesStatus func(string) bool) (coachBriefPlans, error) {
	var out coachBriefPlans
	p := n2rProfile{Location: loc}
	if err := tx.QueryRow(ctx, `SELECT body_mass_kg,sweat_rate_l_per_h,sweat_na_mg_per_l
		FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.BodyMassKG, &p.SweatRateLPH, &p.SweatSodiumMgL); err != nil {
		return out, err
	}
	if model.NamesSexInCoaching(current.PolicyVersion) {
		if err := tx.QueryRow(ctx, `SELECT sex FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.Sex); err != nil {
			return out, err
		}
	}
	calendar := n2rCalendar{loc: loc, served: true}
	yesterday := addCivilDays(day, -1)
	// Match the starting history of readN2RHistoryFor for the briefing.
	// The longer history can still carry the last usable weight into D.
	historyStart := addCivilDays(yesterday, -n2rLookback)
	data, err := loadCoaching(ctx, tx, user, p, historyStart, day, now, goal, checkinsOn, namesStatus, calendar, model.NamesSexInCoaching)
	if err != nil {
		return out, err
	}
	out.plan, out.yesterday = data.briefPlan(day), data.briefPlan(yesterday)
	// loadCoaching ends on D and walks every civil date from D-14. Drop D itself.
	if len(data.days) < 15 {
		return out, errors.New("coach brief: coaching history shorter than 15 days")
	}
	for i, entry := range data.days[len(data.days)-15 : len(data.days)-1] {
		out.history[i] = briefFuelDay(entry.Date, entry.Intake, entry.Fasting, entry.IntakeConfirmed)
		out.frozenEnergy[i] = data.frozen[entry.Date.Format(time.DateOnly)].state.Plan.EnergyKcal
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
//     the live one stands in).
//
// It reads the 15 days' frozen rows, the status gate, the feedback and the intake of the gate's 14 days.
func frozenCoachBriefPlans(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, now time.Time, loc *time.Location,
	goal *coachingProfile, checkinsOn bool, namesStatus func(string) bool) (coachBriefPlans, bool, error) {
	var out coachBriefPlans
	yesterday, first := addCivilDays(day, -1), addCivilDays(day, -14)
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
	sick, err := sickStatusDays(ctx, tx, user, yesterday, day, namesStatus)
	if err != nil {
		return out, false, err
	}
	for _, key := range keys {
		if sick[key] && frozen[key].protectivePlan(checkinsOn) == nil {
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
		session := feedback[key].Session
		return &CoachBriefPlan{CoachingPlan: plan, Goal: saved.goal, PlannedSession: session != nil && session.Class == plan.SessionClass}
	}
	out.plan, out.yesterday = serve(day), serve(yesterday)
	for i := range out.history {
		key := addCivilDays(first, i)
		f := feedback[key]
		out.history[i] = briefFuelDay(civilDay(key), intakes[key].kcal, f.Fasting, f.IntakeComplete)
		out.frozenEnergy[i] = frozen[key].state.Plan.EnergyKcal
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
	session := state.Feedback.Session
	return &CoachBriefPlan{
		CoachingPlan: state.Plan, Goal: state.goal,
		PlannedSession: session != nil && session.Class == state.Plan.SessionClass,
	}
}
