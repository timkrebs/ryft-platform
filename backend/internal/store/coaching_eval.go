package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/evaluation"
	"github.com/timkrebs/ryft/internal/localday"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
	"github.com/timkrebs/ryft/internal/periodization"
)

// D355–D357 update workout evidence, the race-day floor and the consent gate.
const coachingModelVersion = "1.3.0"

// CoachingVersion identifies the current coaching plan model.
const CoachingVersion = coachingModelVersion

type coachingDue struct {
	Owner uuid.UUID
	Day   string
}

// RefreshCoaching captures a bounded batch of due forecasts and evaluation records.
func (s *Store) RefreshCoaching(ctx context.Context, now time.Time, policy string, enabled func(uuid.UUID) bool) error {
	rows, err := s.pool.Query(ctx, `SELECT owner_id,day::text FROM nutrition.coaching_due($1,$2)`, now, policy)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[coachingDue])
	if err != nil {
		return err
	}
	var result error
	const batchSize = 8
	count := 0
	for _, d := range due {
		if !enabled(d.Owner) {
			continue
		}
		result = errors.Join(result, s.captureCoachingDay(ctx, d.Owner, d.Day, now, policy))
		count++
		if count >= batchSize || ctx.Err() != nil {
			break
		}
	}
	return result
}

func (s *Store) captureCoachingDay(ctx context.Context, user uuid.UUID, key string, now time.Time, policy string) error {
	return s.nutritionTx(ctx, user, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if ok, err := coachingConsent(ctx, tx, user, policy); err != nil || !ok {
			return err
		}
		locked, err := readCoachingState(ctx, tx, user, true)
		if err != nil || locked == nil {
			return err
		}
		n2r, err := readN2RProfile(ctx, tx, user, false)
		if err != nil || n2r == nil {
			return err
		}
		// The capture's civil date key drives the evaluation and the calibration; adjacent dates step on keys
		// (addCivilDays), never from an instant in the account's zone, which is the day before where the zone skips
		// midnight (America/Santiago, 2026-09-06; D375).
		yesterday := addCivilDays(key, -1)
		// The projection, the evaluation's history and the calibration come from the day as if recovery.checkin
		// were off, so they do not outlive the kill switch (D295); only the evaluation's adherence follows the flag
		// (the plan shown while on, recovery_off once off). With the flag on, the plan the user is shown (a
		// check-in's readiness can move it) is saved, and the recovery-off one beside it when they differ (frozenPlan).
		h, err := readN2RHistoryWith(ctx, tx, user, *n2r, yesterday, key, now, false, policy)
		if err != nil {
			return err
		}
		profile := h.Coaching.profile
		state, ok := h.Coaching.plans[key]
		if !ok {
			return nil
		}
		// The row holds no athlete status (D332): the plan and its protective variant, both read without the status
		// gate, are the same whatever the status; a reader picks the variant per date (frozenPlan). The evaluation's
		// adherence is therefore measured against the status-independent plan.
		protectiveOff := state.Protective
		// The row records whether its estimate used the profile sex (loadCoaching under the grant's
		// model.NamesSexInCoaching), so a later computation without that coverage never seeds from it (D375, D432).
		// The live read below is the same grant in the same snapshot, so it decides the same.
		saved := frozenPlan{CoachingPlan: state.Plan, Protective: &protectiveOff, Fit: state.Fit, ProtectiveFit: state.ProtectiveFit,
			// A same-day retry can replace a live plan after calibration already ran.
			// Its mark still identifies the coefficients moved by the first capture.
			SexAdjusted: state.sexAdjusted || h.Coaching.frozen[key].sexAdjusted}
		on, err := recoveryOn(ctx, tx, user)
		if err != nil {
			return err
		}
		if on {
			live, err := readN2RHistoryWith(ctx, tx, user, *n2r, yesterday, key, now, true, policy)
			if err != nil {
				return err
			}
			if shown, ok := live.Coaching.plans[key]; ok {
				if !reflect.DeepEqual(shown.Plan, state.Plan) || shown.Fit != state.Fit {
					off := state.Plan
					saved.CoachingPlan, saved.RecoveryOff = shown.Plan, &off
					saved.Fit, saved.RecoveryOffFit = shown.Fit, state.Fit
				}
				if !reflect.DeepEqual(shown.Protective, protectiveOff) || shown.ProtectiveFit != state.ProtectiveFit {
					protective := shown.Protective
					saved.Protective, saved.ProtectiveRecoveryOff = &protective, &protectiveOff
					saved.ProtectiveFit, saved.ProtectiveRecoveryOffFit = shown.ProtectiveFit, state.ProtectiveFit
				}
			}
		}
		projection := score.N2R(h.input(key, false))
		b, err := json.Marshal(projection)
		if err != nil {
			return err
		}
		data, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		captured, err := tx.Exec(ctx, `INSERT INTO nutrition.daily_energy_states AS saved
			(user_id,day,goal,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,n2r_projection,captured_at,model_version)
			VALUES($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11::jsonb,$12,$13)
			ON CONFLICT(user_id,day) DO UPDATE SET goal=excluded.goal,workout_source=excluded.workout_source,sport=excluded.sport,
			tdee_kcal=excluded.tdee_kcal,projected_kcal=excluded.projected_kcal,gme=excluded.gme,tissue_density=excluded.tissue_density,
			plan=excluded.plan,n2r_projection=excluded.n2r_projection,captured_at=excluded.captured_at,model_version=excluded.model_version WHERE saved.captured_at<excluded.captured_at`,
			user, key, profile.Goal, state.Source, state.Sport, state.Adaptive.TDEE, state.Adaptive.Base+energy.Compensation*state.Plan.NetExercise,
			profile.GME, profile.Density, string(data), string(b), now, coachingModelVersion)
		if err != nil || captured.RowsAffected() == 0 {
			return err
		}
		if err := writeCoachingEvaluation(ctx, tx, user, key, n2r.Location, now, h, on); err != nil {
			return err
		}
		if profile.calibrated != nil && profile.calibrated.Format(time.DateOnly) >= yesterday {
			return nil
		}
		c := civilDay(key)
		return tuneCoaching(ctx, tx, user, yesterday, localday.DayStartIn(c.Year(), c.Month(), c.Day(), n2r.Location), *profile, h.Coaching.plans[yesterday].Feedback, h.Coaching.sexAdjusted)
	})
}

// writeCoachingEvaluation records yesterday's evaluation. withRecovery is the flag recovery.checkin: adherence and
// availability are measured against the saved plan the user was shown, with the flag off against its recovery_off
// (D295). today is the capture's civil date key; yesterday and the day before are keys stepped from it, and the
// next morning's sleep stages are read between the instants that begin today and tomorrow in loc (D375).
func writeCoachingEvaluation(ctx context.Context, tx pgx.Tx, user uuid.UUID, today string, loc *time.Location, now time.Time, h n2rHistory, withRecovery bool) error {
	yesterday, twoBack := addCivilDays(today, -1), addCivilDays(today, -2)
	c := civilDay(today)
	dayStart := localday.DayStartIn(c.Year(), c.Month(), c.Day(), loc)
	nextStart := localday.DayStartIn(c.Year(), c.Month(), c.Day()+1, loc)
	frozen, err := readFrozenCoachDays(ctx, tx, user, twoBack, yesterday, now)
	if err != nil {
		return err
	}
	saved, has := frozen[yesterday]
	if !has {
		return nil
	}
	plan := saved.plan(withRecovery)
	state := h.Coaching.plans[today]
	prior := h.Coaching.plans[yesterday]
	profile := h.Coaching.profile
	recovery := state.Recovery.Today
	var residual *evaluation.Residual
	days := h.Coaching.days
	n := len(days)
	if n > 14 && state.Adaptive.WeightChange != nil {
		var forecasts []evaluation.ForecastDay
		window := days[n-15 : n-1]
		median := energy.MedianLogged(window)
		for _, d := range window {
			if f := h.Coaching.forecasts[d.Date.Format(time.DateOnly)]; f > 0 && energy.CredibleIntake(d, median) {
				forecasts = append(forecasts, evaluation.ForecastDay{Intake: *d.Intake, TDEE: f})
			}
		}
		residual = evaluation.WeightResidual(forecasts, *state.Adaptive.WeightChange, profile.Density)
	}
	var bias, mape, predicted, actual *float64
	if residual != nil {
		bias, mape, predicted, actual = &residual.BiasKcalDay, residual.AbsolutePercentageError, &residual.PredictedKG, &residual.ActualKG
	}
	power := 0.
	for _, d := range days[max(0, n-15):max(0, n-1)] {
		power += d.PowerKcal / 14
	}
	var hrv, rhr, sws, rem, probability *float64
	var outcome, recovered *bool
	if recovery != nil {
		hrv, rhr = recovery.RMSSDDelta, recovery.RHRDelta
		if hrv != nil && rhr != nil && recovery.SWC != nil && *recovery.SWC > 0 {
			isRed := *hrv <= -3*(*recovery.SWC) && *rhr >= 2
			outcome = &isRed
		}
	}
	if err := tx.QueryRow(ctx, `WITH native AS (
		SELECT sws_min,rem_min FROM nutrition.wearable_nights WHERE user_id=$1 AND wake_at>=$2 AND wake_at<$3 AND wake_at<=$4
		) SELECT coalesce((SELECT max(sws_min) FROM native), legacy.deep),
		coalesce((SELECT max(rem_min) FROM native),legacy.rem)
		FROM (SELECT max(deep_min)::float8 AS deep,max(rem_min)::float8 AS rem FROM daily_scores
			WHERE user_id=$1 AND day=$5::date AND sleep_has_stages AND sleep_end<=$4) legacy`, user, dayStart, nextStart, now, today).Scan(&sws, &rem); err != nil {
		return err
	}
	var n2r, alc, caff, late, exposure, dose *float64
	attributed := false
	if p := saved.score; p != nil {
		n2r, alc, caff, late, exposure, dose = p.Score, &p.AlcoholPenalty, &p.CaffeinePenalty, &p.LateMealPenalty, p.CaffeineBedMg, &p.AlcoholGKG
		if n2r != nil {
			v := 1 - *n2r/100
			probability = &v
		}
		for _, t := range []string{"alcohol_above_035gkg", "caffeine_bed_high", "late_satfat_meal"} {
			attributed = attributed || slices.Contains(p.Tags, t)
		}
	}
	older := frozen[twoBack].plan(withRecovery).Availability.State
	priorAvailability := plan.Availability.State
	if (older == periodization.AvailabilityRed || older == periodization.AvailabilityYellow) && priorAvailability != "" && priorAvailability != periodization.AvailabilityUnknown {
		ok := priorAvailability == periodization.AvailabilityGreen
		recovered = &ok
	}
	adherence := map[string]float64{}
	if n >= 2 {
		d := days[n-2]
		for name, pair := range map[string]struct {
			actual *float64
			target float64
		}{
			"energy": {d.Intake, plan.EnergyKcal}, "carbs": {d.Carbs, plan.CarbsG},
			"protein": {d.Protein, plan.ProteinG}, "fat": {d.Fat, plan.FatG},
		} {
			if pair.actual != nil && pair.target > 0 {
				adherence[name] = *pair.actual / pair.target
			}
		}
	}
	f := prior.Feedback
	if f.GIDistress != nil {
		adherence["gi_distress"] = *f.GIDistress
	}
	if f.RPE != nil {
		adherence["rpe"] = *f.RPE
	}
	if f.IntraCarbs != nil && plan.Fuel != nil && plan.Fuel.CarbMinGPerH > 0 {
		minutes := coachingVal(f.WorkoutMinutes, 0)
		if minutes <= 0 && f.Session != nil {
			minutes = f.Session.Minutes
		}
		if minutes > 0 {
			adherence["intra_workout_carbs"] = *f.IntraCarbs / (plan.Fuel.CarbMinGPerH * minutes / 60)
		}
	}
	data, err := json.Marshal(adherence)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO nutrition.model_evaluation_logs
	(user_id,day,goal,workout_source,sport,energy_bias,weight_ape,predicted_kg,actual_kg,intake_confidence,cycling_power_kcal,
	n2r_score,alcohol_penalty,caffeine_penalty,late_meal_penalty,caffeine_exposure,alcohol_dose,hrv_delta,rhr_delta,sws_min,rem_min,
	red_probability,red_outcome,confounder_attributed,reported_confounder,intervention_recovered,adherence,model_version)
	VALUES($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27::jsonb,$28)
	ON CONFLICT(user_id,day) DO UPDATE SET energy_bias=excluded.energy_bias,weight_ape=excluded.weight_ape,predicted_kg=excluded.predicted_kg,
	actual_kg=excluded.actual_kg,intake_confidence=excluded.intake_confidence,cycling_power_kcal=excluded.cycling_power_kcal,
	hrv_delta=excluded.hrv_delta,rhr_delta=excluded.rhr_delta,sws_min=excluded.sws_min,rem_min=excluded.rem_min,
	red_outcome=excluded.red_outcome,reported_confounder=excluded.reported_confounder,
	intervention_recovered=excluded.intervention_recovered,adherence=excluded.adherence`,
		user, yesterday, saved.goal, saved.state.Source, saved.state.Sport, bias, mape, predicted, actual, state.Adaptive.Confidence, power,
		n2r, alc, caff, late, exposure, dose, hrv, rhr, sws, rem, probability, outcome, attributed, f.ReportedConfounder, recovered, string(data), saved.version)
	return err
}

func tuneCoaching(ctx context.Context, tx pgx.Tx, user uuid.UUID, date string, now time.Time, p coachingProfile, f model.CoachingFeedback, sexUsed bool) error {
	rows, err := tx.Query(ctx, `SELECT energy_bias,intake_confidence,cycling_power_kcal,predicted_kg,actual_kg
		FROM nutrition.model_evaluation_logs e
		LEFT JOIN nutrition.daily_energy_states evaluated ON evaluated.user_id=e.user_id AND evaluated.day=e.day
		LEFT JOIN nutrition.daily_energy_states capture ON capture.user_id=e.user_id AND capture.day=e.day+1
		WHERE e.user_id=$1 AND e.day BETWEEN $2::date-29 AND $2::date
		AND ($3::bool OR (evaluated.plan->'sex_adjusted' IS DISTINCT FROM 'true'::jsonb
			AND capture.plan->'sex_adjusted' IS DISTINCT FROM 'true'::jsonb))
		ORDER BY e.day`, user, date, sexUsed)
	if err != nil {
		return err
	}
	var evidence []evaluation.Evidence
	for rows.Next() {
		var e evaluation.Evidence
		if err := rows.Scan(&e.Bias, &e.Confidence, &e.PowerKcal, &e.PredictedKG, &e.ActualKG); err != nil {
			rows.Close()
			return err
		}
		evidence = append(evidence, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	transition := p.switched != nil && now.Before(p.switched.AddDate(0, 0, 28))
	if p.RaceDate != nil {
		race, err := time.Parse(time.DateOnly, *p.RaceDate)
		transition = transition || err == nil && !now.Before(race.AddDate(0, 0, -2)) && now.Before(race.AddDate(0, 0, 26))
	}
	updated := evaluation.Sweat(evaluation.EnergyParameters(p.Parameters, evidence, transition), f)
	_, err = tx.Exec(ctx, `UPDATE nutrition.user_goal_profiles SET gme=$3,tissue_density=$4,
		sweat_rate_lph=$5,sweat_sodium_mg_l=$6,last_calibrated=$2::date WHERE user_id=$1`,
		user, date, updated.GME, updated.Density, updated.SweatRate, updated.SweatSodium)
	return err
}

// CoachingCohorts reads only aggregate metrics exposed by the operator function.
func (s *Store) CoachingCohorts(ctx context.Context, since string) ([]model.EvaluationCohort, error) {
	rows, err := s.pool.Query(ctx, `SELECT * FROM nutrition.evaluation_cohorts($1::date)`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[model.EvaluationCohort])
}
