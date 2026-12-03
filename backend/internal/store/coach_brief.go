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

// CoachBriefScores reads only the stored inputs the brief and D331 need.
func (s *Store) CoachBriefScores(ctx context.Context, user uuid.UUID, from, to string) ([]model.DailyScore, error) {
	rows, err := s.pool.Query(ctx, `SELECT day::text,recovery,strain,baseline_days,baseline_hrv_days,baseline_rhr_days,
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
type CoachBriefNutrition struct {
	HasGoal, HasProfile bool
	Consented           bool
	Plan, Yesterday     *CoachBriefPlan
	YesterdayKcal       *float64
	History             [14]energy.Day
	FrozenEnergy        [14]float64
}

// ReadCoachBriefNutrition reads profile presence for setup. It reads coaching
// inputs in one read-only snapshot, only under the grant that admitted the read.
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
		p := n2rProfile{Location: loc}
		if err := tx.QueryRow(ctx, `SELECT body_mass_kg,sweat_rate_l_per_h,sweat_na_mg_per_l
			FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.BodyMassKG, &p.SweatRateLPH, &p.SweatSodiumMgL); err != nil {
			return err
		}
		if model.NamesSexInCoaching(current.PolicyVersion) {
			if err := tx.QueryRow(ctx, `SELECT sex FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&p.Sex); err != nil {
				return err
			}
		}
		calendar := n2rCalendar{loc: loc, served: true}
		// Match the starting history of readN2RHistoryFor for the briefing.
		// The longer history can still carry the last usable weight into D.
		historyStart := addCivilDays(yesterday, -n2rLookback)
		data, err := loadCoaching(ctx, tx, user, p, historyStart, day, now, goal, checkinsOn, namesStatus, calendar, model.NamesSexInCoaching)
		if err != nil {
			return err
		}
		out.Plan, out.Yesterday = data.briefPlan(day), data.briefPlan(yesterday)
		// loadCoaching ends on D and walks every civil date from D-14. Drop D itself.
		if len(data.days) < 15 {
			return errors.New("coach brief: coaching history shorter than 15 days")
		}
		for i, entry := range data.days[len(data.days)-15 : len(data.days)-1] {
			out.History[i] = entry
			out.FrozenEnergy[i] = data.frozen[entry.Date.Format(time.DateOnly)].state.Plan.EnergyKcal
		}
		return nil
	})
	return out, err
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
