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
		// The row records whether its own estimate used the profile sex (loadCoaching under the grant's
		// model.NamesSexInCoaching, or a restored plan that did), so a later computation without that coverage never
		// seeds from it (D375, D432). The live read below is the same grant in the same snapshot, so it decides the
		// same. The mark describes this capture's plan and forecast only: a recapture does not inherit it from the row it
		// replaces. The provenance of the coefficients a capture tuned (plan.calibration) and of the residual it
		// evaluated (plan.residual) are separate keys, kept or rewritten below.
		saved := frozenPlan{CoachingPlan: state.Plan, Protective: &protectiveOff, Fit: state.Fit, ProtectiveFit: state.ProtectiveFit,
			SexAdjusted: state.sexAdjusted}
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
			plan=excluded.plan || jsonb_strip_nulls(jsonb_build_object('calibration',saved.plan->'calibration','residual',saved.plan->'residual')),
			n2r_projection=excluded.n2r_projection,captured_at=excluded.captured_at,model_version=excluded.model_version WHERE saved.captured_at<excluded.captured_at`,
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
	var forecastRows []frozenCoachDay // the frozen rows whose projections the residual used
	days := h.Coaching.days
	n := len(days)
	if n > 14 && state.Adaptive.WeightChange != nil {
		var forecasts []evaluation.ForecastDay
		window := days[n-15 : n-1]
		median := energy.MedianLogged(window)
		for _, d := range window {
			key := d.Date.Format(time.DateOnly)
			if f := h.Coaching.forecasts[key]; f > 0 && energy.CredibleIntake(d, median) {
				forecasts = append(forecasts, evaluation.ForecastDay{Intake: *d.Intake, TDEE: f})
				forecastRows = append(forecastRows, h.Coaching.frozen[key])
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
	if err != nil {
		return err
	}
	// The residual's provenance goes on this capture's row, in the same transaction as the evaluation, so the row
	// and the residual it evaluated agree: set with the residual, removed without one. (Without a frozen row for
	// yesterday this function returned above and the upsert's kept key still describes the earlier evaluation.)
	_, err = tx.Exec(ctx, `UPDATE nutrition.daily_energy_states
		SET plan=CASE WHEN $3::text='' THEN plan-'residual' ELSE plan||jsonb_build_object('residual',$3::text) END
		WHERE user_id=$1 AND day=$2::date`, user, today, residualProvenance(residual != nil, forecastRows, profile.coefficients))
	return err
}

// residualProvenance says whether the residual of a capture may inform a computation that does not use the sex
// (provenanceNeutral) or not (provenanceSexAdjusted), and is empty without a residual. It is neutral exactly when
// every forecast it used has known neutral provenance (knownNeutral: no mark, a seeding version) and so has the
// density it was computed with (coefficients). A neutral walk admits only neutral forecasts and starts from neutral
// coefficients (loadCoaching); a walk that uses the sex can mix, and the residual then says so (D375, D432).
func residualProvenance(has bool, forecasts []frozenCoachDay, coefficients string) string {
	if !has {
		return ""
	}
	if coefficients != provenanceNeutral {
		return provenanceSexAdjusted
	}
	for _, d := range forecasts {
		if !knownNeutral(d.version, d.sexAdjusted) {
			return provenanceSexAdjusted
		}
	}
	return provenanceNeutral
}

// capturedRow is what a frozen row says about where a residual came from: its version and sex-use mark, the
// coefficients its capture used (the columns of the row) and the provenance of the residual it evaluated.
type capturedRow struct {
	version, residual string
	marked            bool
	gme, density      float64
}

// admitsResidual says a stored residual of day (written by the capture of the next day) may feed a tuning that does
// not use the sex. Its capture row records the residual's provenance (plan.residual): neutral admits it, anything
// else records the sex and excludes it. A legacy residual (its capture row has no key, or there is no row) is
// admitted only when its inputs verify: the evaluation row's version and every frozen row of the 14 forecast days
// (day-13 to day, writeCoachingEvaluation's window days[n-15:n-1]) and of the capture row (day+1) that exists have
// known neutral provenance and the default coefficients (a legacy row's coefficients may be tuned, so unknown). A
// walk that uses the sex reads every residual and does not call this (D375, D432).
func admitsResidual(day, version string, rows map[string]capturedRow) bool {
	switch rows[addCivilDays(day, 1)].residual {
	case provenanceNeutral:
		return true
	case "":
	default:
		return false
	}
	if !slices.Contains(seedingModelVersions, version) {
		return false
	}
	for offset := -13; offset <= 1; offset++ {
		r, ok := rows[addCivilDays(day, offset)]
		if ok && (!knownNeutral(r.version, r.marked) || r.gme != energy.DefaultGME || r.density != energy.DefaultTissueDensity) {
			return false
		}
	}
	return true
}

// calibrationEvidence reads the 30 days of stored residuals up to date for a tuning. A walk that does not use the
// sex gets only those that admitsResidual.
func calibrationEvidence(ctx context.Context, tx pgx.Tx, user uuid.UUID, date string, sexUsed bool) ([]evaluation.Evidence, error) {
	rows, err := tx.Query(ctx, `SELECT day::text,model_version,energy_bias,intake_confidence,cycling_power_kcal,predicted_kg,actual_kg
		FROM nutrition.model_evaluation_logs WHERE user_id=$1 AND day BETWEEN $2::date-29 AND $2::date ORDER BY day`, user, date)
	if err != nil {
		return nil, err
	}
	type logged struct {
		day, version string
		evidence     evaluation.Evidence
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (logged, error) {
		var l logged
		e := &l.evidence
		err := row.Scan(&l.day, &l.version, &e.Bias, &e.Confidence, &e.PowerKcal, &e.PredictedKG, &e.ActualKG)
		return l, err
	})
	if err != nil {
		return nil, err
	}
	var captures map[string]capturedRow
	if !sexUsed {
		// The forecast window of the oldest residual starts 13 days before it; the newest one's capture row is date + 1.
		if captures, err = readCapturedRows(ctx, tx, user, addCivilDays(date, -42), addCivilDays(date, 1)); err != nil {
			return nil, err
		}
	}
	var evidence []evaluation.Evidence
	for _, l := range all {
		if sexUsed || admitsResidual(l.day, l.version, captures) {
			evidence = append(evidence, l.evidence)
		}
	}
	return evidence, nil
}

func readCapturedRows(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string) (map[string]capturedRow, error) {
	rows, err := tx.Query(ctx, `SELECT day::text,model_version,coalesce(plan->>'residual',''),
		coalesce(plan @> '{"sex_adjusted":true}'::jsonb,false),gme,tissue_density
		FROM nutrition.daily_energy_states WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]capturedRow{}
	for rows.Next() {
		var day string
		var r capturedRow
		if err := rows.Scan(&day, &r.version, &r.residual, &r.marked, &r.gme, &r.density); err != nil {
			return nil, err
		}
		out[day] = r
	}
	return out, rows.Err()
}

// calibrationProvenance is the provenance of the coefficients a tuning leaves: the input's when it did not move
// them (empty stays unknown), and when it did, sex-adjusted for a walk that uses the sex, else neutral. A walk that
// does not use the sex starts from neutral coefficients (loadCoaching) and read only neutral residuals
// (admitsResidual), so its use of the sex is the whole question (D375, D432).
func calibrationProvenance(input string, moved, sexUsed bool) string {
	switch {
	case !moved:
		return input
	case sexUsed:
		return provenanceSexAdjusted
	}
	return provenanceNeutral
}

// tuneCoaching moves the individual coefficients and records on the row of the capture that tuned (date + 1, written
// in the same transaction) whether they may inform a computation that does not use the sex (plan.calibration; a
// recapture of that row keeps it). p holds the coefficients the walk used.
func tuneCoaching(ctx context.Context, tx pgx.Tx, user uuid.UUID, date string, now time.Time, p coachingProfile, f model.CoachingFeedback, sexUsed bool) error {
	evidence, err := calibrationEvidence(ctx, tx, user, date, sexUsed)
	if err != nil {
		return err
	}
	transition := p.switched != nil && now.Before(p.switched.AddDate(0, 0, 28))
	if p.RaceDate != nil {
		race, err := time.Parse(time.DateOnly, *p.RaceDate)
		transition = transition || err == nil && !now.Before(race.AddDate(0, 0, -2)) && now.Before(race.AddDate(0, 0, 26))
	}
	tuned := evaluation.EnergyParameters(p.Parameters, evidence, transition)
	provenance := calibrationProvenance(p.coefficients, tuned.GME != p.GME || tuned.Density != p.Density, sexUsed)
	updated := evaluation.Sweat(tuned, f)
	if _, err = tx.Exec(ctx, `UPDATE nutrition.user_goal_profiles SET gme=$3,tissue_density=$4,
		sweat_rate_lph=$5,sweat_sodium_mg_l=$6,last_calibrated=$2::date WHERE user_id=$1`,
		user, date, updated.GME, updated.Density, updated.SweatRate, updated.SweatSodium); err != nil || provenance == "" {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE nutrition.daily_energy_states SET plan=plan||jsonb_build_object('calibration',$3::text)
		WHERE user_id=$1 AND day=$2::date+1`, user, date, provenance)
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
