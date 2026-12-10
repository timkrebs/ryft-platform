package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/evaluation"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/wearables"
)

const coachingHistoryDays = 45

// ErrGoalProfileChanged means a conditional goal-profile write did not apply.
var ErrGoalProfileChanged = errors.New("the goal profile changed since it was read")

// GoalProfilePrecondition is unconditional when zero. A non-nil Versions
// slice requires one of those versions, even when the slice is empty.
type GoalProfilePrecondition struct {
	Versions   []string
	MatchAny   bool
	CreateOnly bool
}

func (c GoalProfilePrecondition) conditional() bool {
	return c.Versions != nil || c.MatchAny || c.CreateOnly
}

func (c GoalProfilePrecondition) check(ctx context.Context, tx pgx.Tx, user uuid.UUID) (*model.GoalProfile, error) {
	if !c.conditional() {
		return nil, nil
	}
	current, err := readCoachingProfile(ctx, tx, user, true)
	if err != nil {
		return nil, err
	}
	matches := current != nil && (c.MatchAny || slices.Contains(c.Versions, current.Version))
	if c.CreateOnly {
		matches = current == nil
	}
	if matches {
		return nil, nil
	}
	return current, ErrGoalProfileChanged
}

type coachingProfile struct {
	model.GoalProfile
	evaluation.Parameters
	active     time.Time
	switched   *time.Time
	calibrated *time.Time
	// coefficients is the provenance of GME and Density: provenanceNeutral when no tuning ever moved them or the
	// capture that last tuned recorded them as neutral, provenanceSexAdjusted when it recorded the sex, and empty
	// when the row of that capture has no record (tuned before the key existed: unknown, so never neutral). A
	// computation that does not use the sex plans with the defaults unless this says neutral (loadCoaching; D375, D432).
	coefficients string
	birthYear    *int
	maxHR        int
}

// forWalk is the profile a walk plans, captures and tunes with. Coefficients of unknown or sex-adjusted provenance
// never reach a walk that does not use the sex: it starts from the defaults, which are neutral by construction (a copy;
// the stored profile and what the API serves of it stay as they are). A walk that uses the sex takes them as stored.
func (p *coachingProfile) forWalk(sexUsed bool) *coachingProfile {
	if sexUsed || p.coefficients == provenanceNeutral {
		return p
	}
	effective := *p
	effective.GME, effective.Density = energy.DefaultGME, energy.DefaultTissueDensity
	effective.coefficients = provenanceNeutral
	return &effective
}

// The provenance a frozen row records beside its plan: plan.calibration for the coefficients its capture tuned and
// plan.residual for the weight residual its capture evaluated (D375, D432). A row without the key is a legacy one.
const (
	provenanceNeutral     = "neutral"
	provenanceSexAdjusted = "sex_adjusted"
)

// readCoachingState serves the coaching calculations, including the notify role's column-scoped reads.
func readCoachingState(ctx context.Context, tx pgx.Tx, user uuid.UUID, lock bool) (*coachingProfile, error) {
	var p coachingProfile
	var data []byte
	var coefficients *string
	// The capture that tuned set last_calibrated = Y and recorded the coefficients' provenance on its own row, Y + 1.
	sql := `SELECT p.settings,p.active_from,p.switched_on,p.gme,p.tissue_density,
		p.sweat_rate_lph,p.sweat_sodium_mg_l,p.last_calibrated,u.birth_year,u.max_hr,
		CASE WHEN p.last_calibrated IS NULL THEN 'neutral'::text ELSE
			(SELECT d.plan->>'calibration' FROM nutrition.daily_energy_states d
			WHERE d.user_id=p.user_id AND d.day=p.last_calibrated+1) END
		FROM nutrition.user_goal_profiles p JOIN users u ON u.id=p.user_id WHERE p.user_id=$1`
	if lock {
		sql += " FOR UPDATE OF p"
	}
	err := tx.QueryRow(ctx, sql, user).Scan(&data, &p.active, &p.switched, &p.GME, &p.Density,
		&p.SweatRate, &p.Parameters.SweatSodium, &p.calibrated, &p.birthYear, &p.maxHR, &coefficients)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &p.GoalProfile); err != nil {
		return nil, err
	}
	if coefficients != nil {
		p.coefficients = *coefficients
	}
	return &p, nil
}

func readCoachingProfile(ctx context.Context, tx pgx.Tx, user uuid.UUID, lock bool) (*model.GoalProfile, error) {
	var data []byte
	var version string
	sql := `SELECT settings,version::text FROM nutrition.user_goal_profiles WHERE user_id=$1`
	if lock {
		sql += " FOR UPDATE"
	}
	err := tx.QueryRow(ctx, sql, user).Scan(&data, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p model.GoalProfile
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	p.Version = version
	return &p, nil
}

// CoachingGoal returns account-scoped coaching settings.
func (s *Store) CoachingGoal(ctx context.Context, user uuid.UUID) (*model.GoalProfile, error) {
	var out *model.GoalProfile
	err := s.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = readCoachingProfile(ctx, tx, user, false)
		return err
	})
	return out, err
}

// PutCoachingGoal enrolls an adult account or replaces its goal settings.
// On ErrGoalProfileChanged it returns the current profile, if any.
func (s *Store) PutCoachingGoal(ctx context.Context, user uuid.UUID, grant *model.Consent, p model.GoalProfile, at time.Time, condition GoalProfilePrecondition) (*model.GoalProfile, error) {
	if !periodization.ValidProfile(p) {
		return nil, nutrition.ErrInvalid
	}
	data, err := json.Marshal(struct {
		model.GoalProfile
		Version *string `json:"version,omitempty"`
	}{GoalProfile: p})
	if err != nil {
		return nil, err
	}
	var out *model.GoalProfile
	err = s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		if current, err := condition.check(ctx, tx, user); err != nil {
			out = current
			return err
		}
		var birth *int
		var zone string
		if err := tx.QueryRow(ctx, `SELECT birth_year,tz FROM users WHERE id=$1`, user).Scan(&birth, &zone); err != nil {
			return err
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return err
		}
		at = at.In(loc)
		if birth == nil || at.Year()-*birth < 19 {
			return nutrition.ErrInvalid
		}
		sql := `INSERT INTO nutrition.user_goal_profiles AS c(user_id,settings,goal,active_from)
			VALUES($1,$2::jsonb,$3,$4::date) ON CONFLICT(user_id) `
		if condition.CreateOnly {
			sql += "DO NOTHING"
		} else {
			sql += `DO UPDATE SET settings=excluded.settings,goal=excluded.goal,
				switched_on=CASE WHEN c.goal<>excluded.goal THEN excluded.active_from ELSE c.switched_on END`
		}
		err = tx.QueryRow(ctx, sql+" RETURNING version::text", user, string(data), p.Goal, at.Format(time.DateOnly)).Scan(&p.Version)
		if condition.CreateOnly && errors.Is(err, pgx.ErrNoRows) {
			// A row can be inserted after the locked read found no profile.
			out, err = readCoachingProfile(ctx, tx, user, true)
			if err != nil {
				return err
			}
			return ErrGoalProfileChanged
		}
		if err != nil {
			return err
		}
		out = &p
		return nil
	})
	return out, err
}

// DeleteCoachingGoal removes the coaching enrollment and associated history.
// On ErrGoalProfileChanged it returns the current profile, if any.
func (s *Store) DeleteCoachingGoal(ctx context.Context, user uuid.UUID, condition GoalProfilePrecondition) (*model.GoalProfile, error) {
	var out *model.GoalProfile
	err := s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Serialize opt-out with a delivery applying under this goal before removing its data.
		if condition.conditional() {
			current, err := condition.check(ctx, tx, user)
			if err != nil {
				out = current
				return err
			}
		} else if _, err := tx.Exec(ctx, `SELECT 1 FROM nutrition.user_goal_profiles WHERE user_id=$1 FOR UPDATE`, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM nutrition.canonical_workouts WHERE user_id=$1`, user); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM nutrition.user_goal_profiles WHERE user_id=$1`, user)
		return err
	})
	return out, err
}

// PutCoachingFeedback validates and replaces feedback for one local day.
func (s *Store) PutCoachingFeedback(ctx context.Context, user uuid.UUID, grant *model.Consent, date string, f model.CoachingFeedback, at time.Time) (model.CoachingFeedback, error) {
	if !periodization.ValidFeedback(f) {
		return f, nutrition.ErrInvalid
	}
	data, err := json.Marshal(f)
	if err != nil {
		return f, err
	}
	err = s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		p, err := readCoachingState(ctx, tx, user, true)
		if err != nil {
			return err
		}
		if p == nil {
			return ErrNotFound
		}
		var zone string
		if err := tx.QueryRow(ctx, `SELECT tz FROM users WHERE id=$1`, user).Scan(&zone); err != nil {
			return err
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return err
		}
		day, err := time.ParseInLocation(time.DateOnly, date, loc)
		today := parseN2RDay(at.In(loc).Format(time.DateOnly), loc)
		if err != nil || day.Before(today.AddDate(0, 0, -45)) || day.After(today.AddDate(0, 0, 28)) ||
			f.Session != nil && f.Session.Start.In(loc).Format(time.DateOnly) != date {
			return nutrition.ErrInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO nutrition.coaching_feedback(user_id,day,data) VALUES($1,$2::date,$3::jsonb)
			ON CONFLICT(user_id,day) DO UPDATE SET data=excluded.data`, user, date, string(data))
		return err
	})
	return f, err
}

type coachingPlanDay struct {
	Plan               model.CoachingPlan
	Fit, ProtectiveFit periodization.Fit
	version            string
	goal               string
	// Protective is the day's plan under the sick status's protection (D332), computed for every day whatever the
	// status; Plan is it on a date the status gate allows (sickStatusDays).
	Protective    model.CoachingPlan
	Load          model.CoachingLoad
	Readiness     string
	Reasons       []string
	Physiology    energy.Physiology
	Adaptive      energy.Adaptive
	Recovery      periodization.Recovery
	Feedback      model.CoachingFeedback
	Source, Sport string
	// sexAdjusted says the day's estimate used the profile sex: the walk did (coachingData.sexAdjusted), or the plan
	// restored from a frozen row that did. The capture records it on the row (frozenPlan.SexAdjusted; D375, D432).
	sexAdjusted bool
}

type coachingData struct {
	briefEvidence map[string]CoachFuelEvidence
	frozen        map[string]frozenCoachDay
	profile       *coachingProfile
	workouts      []wearables.Workout
	days          []energy.Day
	plans         map[string]coachingPlanDay
	forecasts     map[string]float64
	sick          map[string]bool // the dates whose plan is the protective one (sickStatusDays)
	// sexAdjusted says this walk plans with the profile sex (coachingSex): only then may a frozen row whose estimate
	// used it seed the learned expenditure, count as a forecast or give a target (mayInform).
	sexAdjusted bool
}

// coachingNamesSex is the policy gate for profile sex in coaching: its own list, never Strain's (D357, D375).
// A variable so tests can name a version.
var coachingNamesSex = model.NamesSexInCoaching

// coachingSexUse is the profile sex admitted for one walk, or the neutral midpoint.
type coachingSexUse struct {
	value    string
	adjusted bool
}

// coachingSex resolves the grant and serving policy before any reader uses a stored estimate (D375, D432).
func coachingSex(consent *model.Consent, namesSex func(string) bool, profile string) coachingSexUse {
	if consent == nil || namesSex == nil || !namesSex(consent.PolicyVersion) {
		return coachingSexUse{value: "unspecified"}
	}
	return coachingSexUse{value: profile, adjusted: profile == "male" || profile == "female"}
}

// readWorkoutFacts reads the workouts of the coaching load. With ratings (the flag recovery.checkin is on) each
// carries the user's session RPE (D293); without, none does, whatever is stored.
// A stored zero counts as measured when scoring says its load came from heart rate (workouts.strain_measured: a
// sampled interval or the average); a row scored before that column (NULL) keeps the older rule, an average heart rate
// on the row (D355, D375).
func readWorkoutFacts(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to time.Time, ratings bool) ([]wearables.Workout, error) {
	rows, err := tx.Query(ctx, `SELECT source_provider,external_id,coalesce(parent_workout_id,''),'' AS label,'' AS bundle,
		was_user_entered,start_at,end_at,tz_offset_sec,sport_type,duration_sec,active_kcal_raw,mechanical_work_kj,distance_m,avg_hr,max_hr,
		normalized_power_w,ftp_w,rr_intervals_available,0::float8,false,0::float8,0::float8,NULL::uuid
		FROM nutrition.canonical_workouts WHERE user_id=$1 AND start_at >= $2 AND end_at <= $3
		UNION ALL
		SELECT CASE WHEN w.source=$4 THEN 'MANUAL' ELSE 'APPLE_HEALTHKIT' END,w.id::text,'',w.source,coalesce(w.coaching_source_bundle_id,''),
		coalesce(w.coaching_user_entered,false),w.start_at,w.end_at,coalesce(w.coaching_tz_offset_sec,0),w.activity,
		extract(epoch from w.end_at-w.start_at)::float8,coalesce(w.energy_kcal,0),0,coalesce(w.distance_m,0),coalesce(w.avg_hr,0),
		coalesce(w.max_hr,0),0,0,false,coalesce(w.strain,0),w.strain IS NOT NULL AND coalesce(w.strain_measured,coalesce(w.avg_hr,0)>0),
		CASE WHEN $5::bool THEN coalesce((SELECT r.session_rpe::float8 FROM public.workout_ratings r
			WHERE r.user_id=w.user_id AND r.workout_id=w.id),0) ELSE 0 END,coalesce(w.muscular_load,0),w.session_id
		FROM public.workouts w WHERE w.user_id=$1 AND w.start_at >= $2 AND w.end_at <= $3`,
		user, from, to, model.SessionSource, ratings)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (wearables.Workout, error) {
		var w wearables.Workout
		err := row.Scan(&w.Provider, &w.ExternalID, &w.ParentID, &w.Source, &w.Bundle, &w.UserEntered, &w.Start, &w.End, &w.OffsetSec, &w.Sport, &w.DurationSec,
			&w.RawKcal, &w.WorkKJ, &w.DistanceM, &w.AvgHR, &w.MaxHR, &w.NormalizedPower, &w.FTP, &w.HasRR, &w.Strain, &w.StrainKnown, &w.RPE, &w.MuscularLoad, &w.SessionID)
		if w.Source == "" {
			w.Source = string(w.Provider)
		}
		return w, err
	})
	if err != nil {
		return nil, err
	}
	return wearables.Reconcile(out), nil
}

type intakeRow struct {
	kcal, carb, protein, fat *float64
}

func readCoachIntake(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string, asOf time.Time) (map[string]intakeRow, error) {
	rows, err := tx.Query(ctx, `WITH items AS (
			SELECT m.local_date,i.nutrients->'energy_kcal'->>'amount' AS kcal,
			coalesce(i.nutrients->'carbohydrates'->>'amount',i.nutrients->'carbohydrates_total'->>'amount') AS carb,
			i.nutrients->'protein'->>'amount' AS protein,i.nutrients->'fat'->>'amount' AS fat
			FROM nutrition.meals m JOIN nutrition.meal_items i ON i.meal_id=m.id AND i.user_id=m.user_id
			WHERE m.user_id=$1 AND m.local_date BETWEEN $2::date AND $3::date AND m.consumed_at<=$4)
		SELECT local_date::text,CASE WHEN count(kcal)=count(*) THEN sum(kcal::float8) END,
		CASE WHEN count(carb)=count(*) THEN sum(carb::float8) END,
		CASE WHEN count(protein)=count(*) THEN sum(protein::float8) END,
		CASE WHEN count(fat)=count(*) THEN sum(fat::float8) END FROM items GROUP BY local_date`, user, from, to, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]intakeRow{}
	for rows.Next() {
		var day string
		var x intakeRow
		if err := rows.Scan(&day, &x.kcal, &x.carb, &x.protein, &x.fat); err != nil {
			return nil, err
		}
		out[day] = x
	}
	return out, rows.Err()
}

func readDailyFeedback(ctx context.Context, tx pgx.Tx, user uuid.UUID, start, end string) (map[string]model.CoachingFeedback, error) {
	rows, err := tx.Query(ctx, `SELECT day::text,data FROM nutrition.coaching_feedback WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date`, user, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.CoachingFeedback{}
	for rows.Next() {
		var day string
		var data []byte
		var f model.CoachingFeedback
		if err := rows.Scan(&day, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, err
		}
		out[day] = f
	}
	return out, rows.Err()
}

func readWeights(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, asOf time.Time, loc *time.Location) (map[string]float64, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (day) day::text,value FROM (
		SELECT (start_at AT TIME ZONE $4)::date AS day,value,start_at,id FROM public.samples
		WHERE user_id=$1 AND type='body_mass' AND unit='kg' AND value BETWEEN 25 AND 350 AND start_at BETWEEN $2 AND $3
				UNION ALL SELECT (at_time AT TIME ZONE $4)::date,mass_kg,at_time,0
		FROM nutrition.wearable_weights WHERE user_id=$1 AND at_time BETWEEN $2 AND $3
		) x ORDER BY day,start_at DESC,id DESC`, user, from, asOf, loc.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var day string
		var value float64
		if err := rows.Scan(&day, &value); err != nil {
			return nil, err
		}
		out[day] = value
	}
	return out, rows.Err()
}

type frozenCoachDay struct {
	goal, version    string
	state            coachingPlanDay
	tdee, projection float64
	score            *model.N2RScore
	// recoveryOff is the day's plan without the check-in's readiness, saved beside the plan shown when a check-in
	// moved it (frozenPlan); nil when it did not or the flag was off at capture.
	recoveryOff                      *model.CoachingPlan
	recoveryOffFit, protectiveOffFit periodization.Fit
	// protective and protectiveOff are the same two under the sick status's protection (frozenPlan.Protective);
	// protective is nil in a row captured before D332.
	protective, protectiveOff *model.CoachingPlan
	// sexAdjusted is frozenPlan.SexAdjusted: the row's estimate used the profile sex. A row without the key (every
	// row captured before 2026-12-17 was in force) is neutral.
	sexAdjusted bool
}

// knownNeutral is the one rule every reader of stored coaching evidence applies on a walk that does not use the
// profile sex: the evidence carries no sex-use mark and its version has known neutral provenance (seedingModelVersions;
// rows before 1.2.0 may be shaped by the sex and carry no mark, D375). Unmarked is not enough, and neither is a
// listed version when the row is marked (D432).
func knownNeutral(version string, sexMarked bool) bool {
	return !sexMarked && slices.Contains(seedingModelVersions, version)
}

// mayInform says the row may change what a walk computes (an expenditure, a forecast, a fuel reference, a target,
// a card, a residual): a walk that uses the sex (sexUsed, coachingData.sexAdjusted) may use every row, as before; one
// that does not (a withdrawal, a grant to a version that does not name sex in coaching, a serving policy that does
// not name it, an unspecified profile) only a row of known neutral provenance. A saved plan may still be shown as it
// was captured; deriving something new from it needs this (D375, D432).
func (d frozenCoachDay) mayInform(sexUsed bool) bool {
	return sexUsed || knownNeutral(d.version, d.sexAdjusted)
}

// mayInform is frozenCoachDay.mayInform for the plan a walk holds for a day: a live plan carries the walk's own
// mark and the current version, a restored one the saved row's mark (loadCoaching) and version.
func (s coachingPlanDay) mayInform(sexUsed bool) bool {
	return sexUsed || knownNeutral(s.version, s.sexAdjusted)
}

// frozenFuelReference gives the brief's evidence target. Only an eligible sick day
// without a saved protective variant needs the live protective plan. A row that may not inform the walk gives no
// reference, as a day without a frozen row does (energy.BriefFuelCounting then does not count it).
func frozenFuelReference(frozen map[string]frozenCoachDay, key string, withRecovery, sick, sexUsed bool) (kcal float64, needsLive bool) {
	d, ok := frozen[key]
	if !ok || !d.mayInform(sexUsed) {
		return 0, false
	}
	if sick {
		if plan := d.protectivePlan(withRecovery); plan != nil {
			return plan.EnergyKcal, false
		}
		return 0, true
	}
	return d.plan(withRecovery).EnergyKcal, false
}

// plan is the saved plan a reader restores: the one shown, or with the flag recovery.checkin off its recovery_off
// (D295). It never carries a status (D332); the evaluation measures adherence against it.
func (d frozenCoachDay) plan(withRecovery bool) model.CoachingPlan {
	if !withRecovery && d.recoveryOff != nil {
		return *d.recoveryOff
	}
	return d.state.Plan
}

// protectivePlan is plan's protective variant; nil in a row captured before D332.
func (d frozenCoachDay) protectivePlan(withRecovery bool) *model.CoachingPlan {
	if !withRecovery && d.protectiveOff != nil {
		return d.protectiveOff
	}
	return d.protective
}

// briefFit follows the same selection as plan and protectivePlan.
func (d frozenCoachDay) briefFit(withRecovery, sick bool) periodization.Fit {
	if sick {
		if !withRecovery && d.protectiveOff != nil {
			return d.protectiveOffFit
		}
		return d.state.ProtectiveFit
	}
	if !withRecovery && d.recoveryOff != nil {
		return d.recoveryOffFit
	}
	return d.state.Fit
}

// fitMissing says the plan a reader restores (plan, or protectivePlan when sick) was saved without its fit: a row
// captured before coaching 1.3.0 (X2). Only the live walk can rebuild it (rebuiltFit needs the day's mass), so the
// brief's frozen fast path declines such a key. A plan without energy (Plan fitted no macros) has no fit to miss.
func (d frozenCoachDay) fitMissing(withRecovery, sick bool) bool {
	plan := d.plan(withRecovery)
	if protective := d.protectivePlan(withRecovery); sick && protective != nil {
		plan = *protective
	}
	return plan.EnergyKcal > 0 && d.briefFit(withRecovery, sick).Mass <= 0
}

// rebuiltFit is fit, or for a plan the row saved without one the fit periodization.RebuildFit rebuilds from the row
// (projected_kcal is the fit's maintenance, the row's goal) and the walk's mass on the day. When Plan at that mass
// does not give the plan exactly, it is the held fit RebuildFit returns (the validated maintenance and deficit, the
// carbohydrate held, no mass: the brief's variants then move the energy only), or the zero fit when the row's
// maintenance does not validate either (Y4). The row itself is never rewritten (X2, D360).
func (d frozenCoachDay) rebuiltFit(plan model.CoachingPlan, fit periodization.Fit, mass float64, recreational bool) periodization.Fit {
	if fit.Mass > 0 || plan.EnergyKcal <= 0 {
		return fit
	}
	rebuilt, _ := periodization.RebuildFit(plan, d.goal, d.projection, mass, recreational)
	return rebuilt
}

// frozenPlan is daily_energy_states.plan: the plan the user was shown and, when the flag recovery.checkin was on
// and a check-in's readiness changed it, the plan without that readiness (recovery_off). A reader with the flag off
// (the stored night always) restores recovery_off, so a check-in does not outlive the kill switch through a saved
// plan (D295).
//
// The row holds no athlete status (D332): the plan is the status-independent one, and protective (with
// protective_recovery_off beside it as recovery_off is beside the plan) is the same day under the sick mode's
// protection, saved for every day whatever the status. A reader takes it only on a date the flag, a current grant
// naming the status and a sick period allow when it reads (sickStatusDays), so turning the flag off, withdrawing or
// deleting the status takes effect on frozen days too, and the row says nothing about a status.
type frozenPlan struct {
	model.CoachingPlan
	Fit                      periodization.Fit   `json:"fit,omitzero"`
	RecoveryOffFit           periodization.Fit   `json:"recovery_off_fit,omitzero"`
	ProtectiveFit            periodization.Fit   `json:"protective_fit,omitzero"`
	ProtectiveRecoveryOffFit periodization.Fit   `json:"protective_recovery_off_fit,omitzero"`
	RecoveryOff              *model.CoachingPlan `json:"recovery_off,omitempty"`
	Protective               *model.CoachingPlan `json:"protective,omitempty"`
	ProtectiveRecoveryOff    *model.CoachingPlan `json:"protective_recovery_off,omitempty"`
	// SexAdjusted records that the row's estimate (tdee_kcal, projected_kcal and the plans) used the profile sex.
	// Absent means neutral: no row captured before 2026-12-17 was in force could use it. The model version stays
	// 1.3.0; the key keeps D375's distinction instead, so a reader can leave the row out (mayInform; D432). It
	// describes this row's own estimate: a re-capture sets it by its own walk. plan.calibration and plan.residual are
	// separate keys written beside it by SQL (tuneCoaching, writeCoachingEvaluation), not fields of this struct.
	SexAdjusted bool `json:"sex_adjusted,omitempty"`
}

func readFrozenCoachDays(ctx context.Context, tx pgx.Tx, user uuid.UUID, start, end string, asOf time.Time) (map[string]frozenCoachDay, error) {
	rows, err := tx.Query(ctx, `SELECT day::text,tdee_kcal,projected_kcal,plan,workout_source,sport,n2r_projection,goal,model_version FROM nutrition.daily_energy_states
	WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date AND captured_at<=$4`, user, start, end, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]frozenCoachDay{}
	for rows.Next() {
		var day string
		var x frozenCoachDay
		var plan, prediction []byte
		if err := rows.Scan(&day, &x.tdee, &x.projection, &plan, &x.state.Source, &x.state.Sport, &prediction, &x.goal, &x.version); err != nil {
			return nil, err
		}
		var saved frozenPlan
		if err := json.Unmarshal(plan, &saved); err != nil {
			return nil, err
		}
		x.state.Plan, x.recoveryOff = saved.CoachingPlan, saved.RecoveryOff
		x.protective, x.protectiveOff = saved.Protective, saved.ProtectiveRecoveryOff
		x.state.Fit, x.state.ProtectiveFit = saved.Fit, saved.ProtectiveFit
		x.recoveryOffFit, x.protectiveOffFit = saved.RecoveryOffFit, saved.ProtectiveRecoveryOffFit
		x.sexAdjusted = saved.SexAdjusted
		if prediction != nil {
			if err := json.Unmarshal(prediction, &x.score); err != nil {
				return nil, err
			}
		}
		out[day] = x
	}
	return out, rows.Err()
}

type coachNight struct {
	b       model.N2RBiometrics
	score   *model.N2RScore
	resting *float64
}

func readCoachNights(ctx context.Context, tx pgx.Tx, user uuid.UUID, start, end string, asOf time.Time) (map[string]coachNight, error) {
	rows, err := tx.Query(ctx, `SELECT coalesce(b.wake_date,d.day)::text,b.ln_rmssd_7d_cv,b.ln_rmssd_delta,b.rhr_delta,
	b.swc,b.n2r_score_breakdown,d.rhr FROM
	(SELECT user_id,wake_date,ln_rmssd_7d_cv,ln_rmssd_delta,rhr_delta,swc,n2r_score_breakdown FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date BETWEEN $2::date AND $3::date AND processed_at<=$4) b
	FULL JOIN (SELECT day,rhr FROM public.daily_scores WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date
	AND (sleep_end IS NULL OR sleep_end<=$4)) d ON d.day=b.wake_date`, user, start, end, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]coachNight{}
	for rows.Next() {
		var day string
		var x coachNight
		var data []byte
		if err := rows.Scan(&day, &x.b.RMSSDCV, &x.b.RMSSDDelta, &x.b.RHRDelta, &x.b.SWC, &data, &x.resting); err != nil {
			return nil, err
		}
		x.b.WakeDate = day
		if data != nil {
			if err := json.Unmarshal(data, &x.score); err != nil {
				return nil, err
			}
		}
		out[day] = x
	}
	return out, rows.Err()
}

// loadCoaching builds the days of the coaching load, readiness and plan. withRecovery says the flag recovery.checkin
// is on: only then do a current check-in count for readiness where the HRV path yields UNKNOWN (D294) and a
// session RPE for the load of a workout without heart rate or power (D293). namesStatus is the status gate's policy
// list (sickStatusDays): nil for a status-independent read. sexUse is resolved for the current snapshot. first and
// last are the date keys to plan: every step below comes from them as civil dates (D375). An instant parsed in
// the account's zone is the day before where the zone skips midnight (America/Santiago, 2026-09-06), so keys derived
// from first and last instants lose the last day.
func loadCoaching(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, first, last string, asOf time.Time, profile *coachingProfile, withRecovery bool, namesStatus func(string) bool, calendar n2rCalendar, sexUse coachingSexUse, brief bool) (coachingData, error) {
	var out coachingData
	if profile == nil || profile.birthYear == nil {
		return out, nil
	}
	sex, sexAdjusted := sexUse.value, sexUse.adjusted
	profile = profile.forWalk(sexAdjusted)
	out.profile, out.sexAdjusted = profile, sexAdjusted
	firstKey, lastKey := addCivilDays(first, -coachingHistoryDays), last
	start := calendar.date(firstKey)
	workouts, err := readWorkoutFacts(ctx, tx, user, calendar.start(start, 0).Add(-48*time.Hour), asOf, withRecovery)
	if err != nil {
		return out, err
	}
	out.workouts = workouts
	var checkins map[string]*periodization.CheckinState
	if withRecovery {
		if checkins, err = readCheckinStates(ctx, tx, user, firstKey, lastKey); err != nil {
			return out, err
		}
	}
	intakes, err := readCoachIntake(ctx, tx, user, firstKey, lastKey, asOf)
	if err != nil {
		return out, err
	}
	weights, err := readWeights(ctx, tx, user, calendar.start(start, 0), asOf, p.Location)
	if err != nil {
		return out, err
	}
	feedback, err := readDailyFeedback(ctx, tx, user, firstKey, lastKey)
	if err != nil {
		return out, err
	}
	nights, err := readCoachNights(ctx, tx, user, firstKey, lastKey, asOf)
	if err != nil {
		return out, err
	}
	frozen, err := readFrozenCoachDays(ctx, tx, user, firstKey, lastKey, asOf)
	if err != nil {
		return out, err
	}
	// The learned expenditure of a gap longer than the window still seeds the first day after it. The row only
	// serves latestFrozenTDEE: its date lies before the first day the loop plans or reads a forecast for.
	if earlier, row, err := readEarlierFrozenTDEE(ctx, tx, user, firstKey, asOf, sexAdjusted); err != nil {
		return out, err
	} else if row.tdee > 0 {
		if _, ok := frozen[earlier]; !ok {
			frozen[earlier] = row
		}
	}
	out.frozen = frozen
	if out.sick, err = sickStatusDays(ctx, tx, user, firstKey, lastKey, namesStatus); err != nil {
		return out, err
	}
	today := asOf.In(p.Location).Format(time.DateOnly)
	out.plans = map[string]coachingPlanDay{}
	out.forecasts = map[string]float64{}
	if brief {
		out.briefEvidence = make(map[string]CoachFuelEvidence)
	}
	active := profile.active.Format(time.DateOnly)
	lastMass := p.BodyMassKG
	for key := firstKey; key <= lastKey; key = addCivilDays(key, 1) {
		day, priorKey := calendar.date(key), addCivilDays(key, -1)
		from, next := calendar.start(day, 0), calendar.start(day, 1)
		f := feedback[key]
		i := intakes[key]
		input := energy.Day{Date: day, Intake: i.kcal, Carbs: i.carb, Protein: i.protein, Fat: i.fat, Fasting: f.Fasting, IntakeConfirmed: f.IntakeComplete}
		if w, ok := weights[key]; ok {
			input.Weight = &w
			lastMass = w
		}
		if f.TrackedCycles >= 2 && f.CycleWaterKG != nil {
			input.WaterOffset = *f.CycleWaterKG
		}
		if input.Fasting && input.Intake == nil {
			zero := 0.
			input.Intake = &zero
			input.Carbs = &zero
		}
		age := civilDay(key).Year() - *profile.birthYear
		phys := energy.Physiology{MassKG: lastMass, RMR: energy.MifflinStJeor(lastMass, profile.HeightCM, age, sex), GME: profile.GME, FTP: coachingVal(profile.FTP, 0), MaxHR: coachingVal(profile.HRMax, float64(profile.maxHR)), Sex: sex}
		bio := nights[key].b
		prior := nights[priorKey].b
		phys.RestHR = coachingVal(profile.HRRest, coachingVal(nights[key].resting, coachingVal(nights[priorKey].resting, 0)))
		minutes, peak, power := 0., 0., 0.
		source, sport := "none", "none"
		for _, w := range workouts {
			if !w.Start.Before(next) || !from.Before(w.End) {
				continue
			}
			clip := w.Slice(maxTimeForCoach(from, w.Start), minTimeForCoach(next, w.End))
			x := energy.RatedWorkout(clip, phys, w.RPE)
			input.NetExercise += x.NetKcal
			input.Load += x.Load()
			minutes += clip.Seconds() / 60
			reserve, _ := energy.Reserve(clip, phys)
			peak = max(reserve, peak)
			if clip.Priority() == 1 {
				power += x.NetKcal
			}
			if source == "none" || x.NetKcal > 0 && clip.Seconds() >= minutes*30 {
				source, sport = string(clip.Provider), normalizedCohortSport(clip.Sport)
			}
		}
		input.HighStrain = peak >= .75 || minutes >= 90
		if key == lastKey {
			if morning, err := morningN2R(ctx, tx, user, civilDay(key), p.Location, asOf); err != nil {
				return out, err
			} else if morning != nil {
				bio = *morning
			}
			if prior.RMSSDCV == nil {
				if previous, err := morningN2R(ctx, tx, user, civilDay(priorKey), p.Location, asOf); err != nil {
					return out, err
				} else if previous != nil {
					prior = *previous
				}
			}
		}
		var recovery periodization.Recovery
		recovery.Today, recovery.Prior = &bio, &prior
		recovery.Fatigue = f.Fatigue
		if n := nights[key].score; n != nil {
			recovery.YesterdayTags = n.Tags
		}
		if f.MeasuredRMR != nil && phys.RMR > 0 {
			v := *f.MeasuredRMR / phys.RMR
			recovery.RMRRatio = &v
		}
		for offset := 0; offset < 7; offset++ {
			b := nights[addCivilDays(key, -offset)].b
			if b.RMSSDDelta == nil || b.SWC == nil || *b.SWC <= 0 || *b.RMSSDDelta > -3*(*b.SWC) {
				break
			}
			recovery.PersistentHRVDays++
		}
		ffm := 0.
		if profile.BodyFatPct != nil {
			ffm = lastMass * (1 - *profile.BodyFatPct/100)
		}
		ea := periodization.CheckAvailability(out.days, lastMass, ffm, sex, recovery)
		if brief && key >= addCivilDays(lastKey, -13) {
			var tagged bool
			// A stored night is keyed by wake date and scores the preceding intake day.
			if night := nights[key].score; night != nil {
				tagged = slices.Contains(night.Tags, "underfueled_high_strain")
			}
			out.briefEvidence[key] = CoachFuelEvidence{
				Availability: periodization.CompleteAvailability(out.days, lastMass, ffm, sex, recovery),
				Tagged:       tagged,
			}
		}
		input.PowerKcal = power
		out.days = append(out.days, input)
		// A sex-adjusted forecast counts in the evaluation's weight residual only for a walk that uses the sex too.
		if frozenDay, ok := frozen[key]; ok && frozenDay.countsAsForecast(sexAdjusted) {
			out.forecasts[key] = frozenDay.projection
		}
		// A day with a frozen row had RMR > 0 when it was captured (the capture runs this loop and plans only past
		// this line). The brief serves such a day from the row alone (frozenCoachBriefPlans) without this walk, so
		// it does not test RMR now: a profile that has since lost its mass or height still serves the frozen
		// plans there, where this loop would plan nothing for the day (accepted).
		if key < first || key < active || phys.RMR <= 0 {
			continue
		}
		prev := latestFrozenTDEE(frozen, civilDay(key), sexAdjusted)
		var switched time.Time
		if profile.switched != nil {
			switched = calendar.date(profile.switched.Format(time.DateOnly))
		}
		priorTDEE := phys.RMR * energy.BaselineActivity
		if lastMass > 0 && key >= active && profile.RaceDate != nil {
			race, parseErr := time.ParseInLocation(time.DateOnly, *profile.RaceDate, calendar.dateLocation())
			if parseErr == nil && !day.Before(race.AddDate(0, 0, -2)) && day.Before(race.AddDate(0, 0, 26)) {
				switched = maxTimeForCoach(switched, race.AddDate(0, 0, -2))
			}
		}
		adapt := energy.Learn(out.days, priorTDEE, prev, profile.Density, switched)
		ready, reasons := periodization.ReadinessWithCheckin(recovery, ea, checkins[key])
		netWorkout := input.NetExercise
		if planned, ok := plannedExerciseKcal(f.Session, minutes, next, asOf, phys); ok {
			netWorkout = planned
		}
		var lost *float64
		if f.PreMass != nil && f.PostMass != nil {
			v := *f.PreMass - *f.PostMass
			lost = &v
		}
		in := periodization.Input{Profile: profile.GoalProfile, Day: day, Sex: sex, Mass: lastMass, FFM: ffm,
			Base: adapt.Base, NetExercise: netWorkout, Minutes: minutes, PeakReserve: peak, Availability: ea, Readiness: ready, ReadinessReasons: reasons,
			SweatRate:   coachingVal(profile.SweatRate, coachingVal(p.SweatRateLPH, .8)),
			SweatSodium: coachingVal(profile.Parameters.SweatSodium, coachingVal(profile.GoalProfile.SweatSodium, coachingVal(p.SweatSodiumMgL, 900))), Session: f.Session, LostMass: lost, WeightChange: adapt.WeightChange}
		plan, fit := periodization.PlanWithFit(in)
		in.StatusSick = true
		protective, protectiveFit := periodization.PlanWithFit(in)
		state := coachingPlanDay{Plan: plan, Fit: fit, ProtectiveFit: protectiveFit, version: coachingModelVersion,
			goal: profile.Goal, Protective: protective, Load: energy.Load(out.days), Readiness: ready, Reasons: reasons,
			Physiology: phys, Adaptive: adapt, Recovery: recovery, Feedback: f, Source: source, Sport: sport, sexAdjusted: sexAdjusted}
		if saved, ok := frozen[key]; ok && key != today {
			state.sexAdjusted = state.sexAdjusted || saved.sexAdjusted
			state.Plan = saved.plan(withRecovery)
			state.Fit = saved.briefFit(withRecovery, false)
			state.version = saved.version
			state.goal = saved.goal
			// A row from before D332 has no protective variant: the live one stands in.
			if protective := saved.protectivePlan(withRecovery); protective != nil {
				state.Protective = *protective
				state.ProtectiveFit = saved.briefFit(withRecovery, true)
				if brief {
					state.ProtectiveFit = saved.rebuiltFit(state.Protective, state.ProtectiveFit, lastMass, profile.Recreational)
				}
			} else if out.sick[key] {
				state.goal = profile.Goal
			}
			// A row saved without its fit (coaching 1.2.0, X2) gets it rebuilt for the brief's variant only: the
			// capture, the N2R budget and the evaluation (brief false) keep reading the row as saved.
			if brief {
				state.Fit = saved.rebuiltFit(state.Plan, state.Fit, lastMass, profile.Recreational)
			}
		}
		// The status gate decides per date at read time, frozen or live (D332); the
		// live briefing can still describe yesterday, frozen by then.
		if out.sick[key] {
			state.Plan, state.Fit = state.Protective, state.ProtectiveFit
		}
		out.plans[key] = state
	}
	return out, nil
}

// plannedExerciseKcal is the projected exercise of the day's planned session. It stands in for measured exercise
// only while nothing measured exists for the day, and it counts from the session's start on: a plan that dropped
// out at the start would shrink the budget while the fueling card is still active (D344, review). The day closing
// ends it, as does any measured workout.
func plannedExerciseKcal(s *model.PlannedSession, measuredMinutes float64, dayEnd, asOf time.Time, phys energy.Physiology) (float64, bool) {
	if s == nil || measuredMinutes != 0 || s.Class == periodization.Rest || !asOf.Before(dayEnd) {
		return 0, false
	}
	w := wearables.Workout{Sport: s.Sport, Start: s.Start, End: s.Start.Add(time.Duration(s.Minutes * float64(time.Minute)))}
	return energy.Workout(w, phys).NetKcal, true
}

// seedingModelVersions lists the models of known neutral provenance (knownNeutral): their expenditure can seed a
// forecast, enter a weight residual, set a target or a card on a walk that does not use the sex (D375), like
// verifiedN2RExposureVersions. A frozen plan is served as it was captured whatever its version, but an older
// version's learned expenditure (before 1.2.0, shaped by the profile sex) is not carried into new calorie targets:
// the account restarts from the physiological prior and learns again. Review this list when bumping
// coachingModelVersion. 1.2.0 rows are all sex-neutral (no policy version named sex for coaching, D357). From
// 2026-12-17 (model.NamesSexInCoaching, in force with D432) a 1.3.0 row can be sex-adjusted: it records that
// (frozenPlan.SexAdjusted) and informs only a walk that uses the sex too (mayInform), so a withdrawn consent or a
// rolled-back policy does not leave sex in a new target (D375).
var seedingModelVersions = []string{"1.2.0", "1.3.0"}

// countsAsForecast admits a projection to weight residuals only for a reviewed model, for either kind of walk, and
// only a row that may inform the walk.
func (d frozenCoachDay) countsAsForecast(sexUsed bool) bool {
	return slices.Contains(seedingModelVersions, d.version) && d.mayInform(sexUsed)
}

// seedsForecast says a frozen day's learned expenditure may seed the next forecast of a computation that uses the
// profile sex (sexUsed) or not.
func (d frozenCoachDay) seedsForecast(sexUsed bool) bool {
	return d.tdee > 0 && d.countsAsForecast(sexUsed)
}

// latestFrozenTDEE is the most recent positive learned expenditure frozen before day, whatever its age: the rolling
// window does not forget it (D346, review). Days without a forecast, with a zero one, from a model version outside
// seedingModelVersions or sex-adjusted for a computation that does not use the sex (sexUsed false) are skipped.
func latestFrozenTDEE(frozen map[string]frozenCoachDay, day time.Time, sexUsed bool) float64 {
	before, latest, tdee := day.Format(time.DateOnly), "", 0.
	for key, d := range frozen {
		if key < before && key > latest && d.seedsForecast(sexUsed) {
			latest, tdee = key, d.tdee
		}
	}
	return tdee
}

// readEarlierFrozenTDEE reads the latest positive expenditure frozen before day under a seeding model version, for a
// gap longer than the window loadCoaching reads; without sexUsed it passes over sex-adjusted rows (mayInform) as the
// window does. It uses the table's primary key (user_id, day) backwards and stops at the first match. The predicate
// reads plan, a column every coaching role may read (0047, 0100), under the same row-level security.
func readEarlierFrozenTDEE(ctx context.Context, tx pgx.Tx, user uuid.UUID, before string, asOf time.Time, sexUsed bool) (string, frozenCoachDay, error) {
	var day string
	var out frozenCoachDay
	err := tx.QueryRow(ctx, `SELECT day::text,tdee_kcal,model_version,coalesce(plan->'sex_adjusted'='true'::jsonb,false)
		FROM nutrition.daily_energy_states
		WHERE user_id=$1 AND day<$2::date AND tdee_kcal>0 AND model_version=ANY($4::text[]) AND captured_at<=$3
		AND ($5::bool OR plan->'sex_adjusted' IS DISTINCT FROM 'true'::jsonb)
		ORDER BY day DESC LIMIT 1`,
		user, before, asOf, seedingModelVersions, sexUsed).Scan(&day, &out.tdee, &out.version, &out.sexAdjusted)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", frozenCoachDay{}, nil
	}
	return day, out, err
}

func coachingVal(v *float64, fallback float64) float64 {
	if v != nil {
		return *v
	}
	return fallback
}
func maxTimeForCoach(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func minTimeForCoach(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func normalizedCohortSport(s string) string {
	switch wearables.Sport(s) {
	case "cycling", "running", "swimming", "rowing", "strength", "walking", "hiit":
		return wearables.Sport(s)
	}
	return "other"
}
