package store

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/localday"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/nutrition/score"
)

const n2rLookback = 13

type n2rProfile struct {
	model.N2RProfile
	Location          *time.Location
	Calibrated        float64
	LastCalibratedDay *time.Time
}

// readN2RProfile reads the account's settings. The learned half-life and its watermark count only when they were
// stamped by a verified version (calibration_version in verifiedN2RExposureVersions) and the watermark that write
// set is still the row's (calibration_verified_through = last_calibrated_day); learned by an older version (NULL or
// another stamp: pairs that may be partial subtotals) or moved by an old pod during the rollout (it writes the
// watermark and leaves the stamp), both read as absent, so the account starts from the prior and learns again from
// verified pairs on the normal live path (D375).
func readN2RProfile(ctx context.Context, tx pgx.Tx, user uuid.UUID, lock bool) (*n2rProfile, error) {
	stmt := `SELECT p.body_mass_kg,p.sex,p.sweat_rate_l_per_h,p.sweat_na_mg_per_l,p.caffeine_half_life_h,
		coalesce(to_char(p.expected_bedtime,'HH24:MI'),''),p.next_workout_start_at,u.tz,
		CASE WHEN v.ok THEN coalesce(p.calibrated_half_life_h,0) ELSE 0 END,
		CASE WHEN v.ok THEN p.last_calibrated_day END
		FROM nutrition.n2r_profiles p JOIN users u ON u.id=p.user_id
		CROSS JOIN LATERAL (SELECT coalesce(p.calibration_version = ANY($2::text[]) AND
			p.calibration_verified_through IS NOT DISTINCT FROM p.last_calibrated_day, false) AS ok) v
		WHERE p.user_id=$1`
	if lock {
		stmt += ` FOR UPDATE OF p`
	}
	var p n2rProfile
	var zone string
	err := tx.QueryRow(ctx, stmt, user, verifiedN2RExposureVersions).Scan(&p.BodyMassKG, &p.Sex, &p.SweatRateLPH, &p.SweatSodiumMgL, &p.CaffeineHalfH,
		&p.ExpectedBedtime, &p.NextWorkoutAt, &zone, &p.Calibrated, &p.LastCalibratedDay)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Location, err = time.LoadLocation(zone)
	return &p, err
}

// N2RProfile reads the account's settings if they have enrolled.
func (s *Store) N2RProfile(ctx context.Context, user uuid.UUID) (*model.N2RProfile, error) {
	var result *model.N2RProfile
	err := s.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if p != nil {
			result = &p.N2RProfile
		}
		return err
	})
	return result, err
}

func validN2RSetting(v *float64, low, high float64) bool { return v == nil || *v >= low && *v <= high }

// PutN2RProfile enrolls the account or replaces its settings. Changing the caffeine half-life setting clears the
// learned half-life but, as before, keeps the watermark, and with it the calibration_version stamp and
// calibration_verified_through that say who wrote the watermark (D375): they still match, the half-life reads as absent.
func (s *Store) PutN2RProfile(ctx context.Context, user uuid.UUID, grant *model.Consent, p model.N2RProfile) (model.N2RProfile, error) {
	if p.Sex == "" {
		p.Sex = "unspecified"
	}
	if !validN2RSetting(&p.BodyMassKG, 25, 350) || !slices.Contains([]string{"female", "male", "unspecified"}, p.Sex) ||
		!validN2RSetting(p.SweatRateLPH, 0, 5) || !validN2RSetting(p.SweatSodiumMgL, 0, 5000) || !validN2RSetting(p.CaffeineHalfH, 1, 12) {
		return model.N2RProfile{}, nutrition.ErrInvalid
	}
	if p.ExpectedBedtime != "" {
		clock, err := time.Parse("15:04", p.ExpectedBedtime)
		if err != nil || clock.Format("15:04") != p.ExpectedBedtime {
			return model.N2RProfile{}, nutrition.ErrInvalid
		}
	}
	if p.NextWorkoutAt != nil && (p.NextWorkoutAt.Year() < 1900 || p.NextWorkoutAt.Year() > 2200) {
		return model.N2RProfile{}, nutrition.ErrInvalid
	}
	err := s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO nutrition.n2r_profiles AS p
			(user_id,body_mass_kg,sex,sweat_rate_l_per_h,sweat_na_mg_per_l,caffeine_half_life_h,expected_bedtime,next_workout_start_at)
			VALUES ($1,$2,$3,$4,$5,$6,nullif($7,'')::time,$8)
			ON CONFLICT (user_id) DO UPDATE SET body_mass_kg=excluded.body_mass_kg,sex=excluded.sex,
				sweat_rate_l_per_h=excluded.sweat_rate_l_per_h,sweat_na_mg_per_l=excluded.sweat_na_mg_per_l,
				caffeine_half_life_h=excluded.caffeine_half_life_h,expected_bedtime=excluded.expected_bedtime,next_workout_start_at=excluded.next_workout_start_at,
				calibrated_half_life_h=CASE WHEN p.caffeine_half_life_h IS NOT DISTINCT FROM excluded.caffeine_half_life_h
				THEN p.calibrated_half_life_h END,updated_at=now()`, user, p.BodyMassKG, p.Sex, p.SweatRateLPH, p.SweatSodiumMgL, p.CaffeineHalfH, p.ExpectedBedtime, p.NextWorkoutAt)
		return err
	})
	return p, err
}

// DeleteN2RProfile removes settings and their derived night records.
func (s *Store) DeleteN2RProfile(ctx context.Context, user uuid.UUID) error {
	return s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM nutrition.n2r_profiles WHERE user_id=$1`, user)
		return err
	})
}

type n2rHistory struct {
	served   bool
	Profile  n2rProfile
	Meals    map[string][]model.NutritionMeal
	Workouts []model.Workout
	Bedtimes map[string]*time.Time
	// BedSource says whose bedtime Bedtimes holds for a date: model.N2RBedtimeWearable or N2RBedtimeCheckin (D293).
	BedSource map[string]string
	Omega     map[string]float64
	Glucose   map[uuid.UUID]model.NutritionMealGlucoseScore
	BaseKcal  float64
	Coaching  coachingData
}

func parseN2RDay(date string, loc *time.Location) time.Time {
	day, _ := time.ParseInLocation(time.DateOnly, date, loc)
	return day
}

// civilDay is a date key as midnight UTC: calendar arithmetic with no zone in it. An instant parsed in the account's
// zone (parseN2RDay) lands on the day before where the zone skips midnight (America/Santiago, 2026-09-06), and
// stepping from it then drifts a day. Wake and intake dates, their neighbours and the stored pairs use this (D375).
func civilDay(date string) time.Time {
	day, _ := time.Parse(time.DateOnly, date)
	return day
}

// addCivilDays is the date key n days from date.
func addCivilDays(date string, n int) string {
	return civilDay(date).AddDate(0, 0, n).Format(time.DateOnly)
}

// Read-only plans use civil dates. Forecast capture, check-in scoring and
// calibration keep their original local instants so their stored results stay stable.
type n2rCalendar struct {
	loc    *time.Location
	served bool
}

func (c n2rCalendar) date(key string) time.Time {
	if c.served {
		day, _ := time.Parse(time.DateOnly, key)
		return day
	}
	return parseN2RDay(key, c.loc)
}

func (c n2rCalendar) dateLocation() *time.Location {
	if c.served {
		return time.UTC
	}
	return c.loc
}

func (c n2rCalendar) start(day time.Time, offset int) time.Time {
	if c.served {
		return localday.DayStartIn(day.Year(), day.Month(), day.Day()+offset, c.loc)
	}
	if offset == 0 {
		return day
	}
	return day.AddDate(0, 0, offset)
}

func (c n2rCalendar) expectedBedtime(day time.Time, clockText string) *time.Time {
	return c.expectedBedtimeOn(day.Format(time.DateOnly), clockText)
}

// expectedBedtimeOn is the expected bedtime of the night after the date key. It steps from the civil date, never
// from an instant parsed in the account's zone (which is the day before where midnight is skipped, D375).
func (c n2rCalendar) expectedBedtimeOn(date, clockText string) *time.Time {
	clock, err := time.Parse("15:04", clockText)
	if err != nil {
		return nil
	}
	day := civilDay(date)
	if clock.Hour() < 12 {
		day = day.AddDate(0, 0, 1)
	}
	y, m, d := day.Date()
	if c.served {
		bed := localday.ClockIn(y, m, d, clock.Hour(), clock.Minute(), c.loc)
		return &bed
	}
	bed := time.Date(y, m, d, clock.Hour(), clock.Minute(), 0, 0, c.loc)
	return &bed
}

// n2rMeals is the meals of the intake dates from..to by the date they were logged under (the daily nutrients), and
// every meal logged under a later date but consumed by lastBedtime, whatever zone the phone was in (the last night's
// caffeine window is instants, D354, D375: a 00:45 Honolulu coffee logged in Pacific/Kiritimati is dated two days
// after the intake date). The bedtime is before noon of the next date and zones are at most 26 hours apart, so such a
// meal is dated at most two days after to. The caller keys them by local_date and windows caffeine by consumed_at.
func n2rMeals(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string, asOf time.Time, lastBedtime *time.Time) ([]model.NutritionMeal, error) {
	rows, err := tx.Query(ctx, `SELECT `+mealFields+` FROM nutrition.meals
		WHERE user_id=$1 AND consumed_at <= $4 AND (local_date BETWEEN $2::date AND $3::date
			OR local_date BETWEEN $3::date+1 AND $3::date+2 AND consumed_at <= $5) ORDER BY consumed_at,id`, user, from, to, asOf, lastBedtime)
	if err != nil {
		return nil, err
	}
	meals, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.NutritionMeal, error) { return scanNutritionMeal(r) })
	if err != nil || len(meals) == 0 {
		return meals, err
	}
	return meals, nutritionMealItems(ctx, tx, user, meals)
}

// readN2RHistory is the history a reader shows: namesStatus is the status gate's policy list (sickStatusDays,
// D332), so a sick date's plan is the protective one, live or frozen.
func readN2RHistory(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, from, to string, asOf time.Time, policy string, namesStatus func(string) bool) (n2rHistory, error) {
	on, err := recoveryOn(ctx, tx, user)
	if err != nil {
		return n2rHistory{}, err
	}
	return readN2RHistoryFor(ctx, tx, user, p, from, to, asOf, on, true, policy, namesStatus)
}

// readN2RHistoryWith is the status-independent history (the freeze, the evaluation, the calibration) with the flag
// recovery.checkin decided by the caller: with recovery off no check-in bedtime, no check-in readiness and no rating
// counts (the kill switch, D295).
func readN2RHistoryWith(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, from, to string, asOf time.Time, recovery bool, policy string) (n2rHistory, error) {
	return readN2RHistoryFor(ctx, tx, user, p, from, to, asOf, recovery, false, policy, nil)
}

func readN2RHistoryFor(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, from, to string, asOf time.Time, recovery, served bool, policy string, namesStatus func(string) bool) (n2rHistory, error) {
	if p.NextWorkoutAt != nil && p.NextWorkoutAt.Before(asOf) {
		p.NextWorkoutAt = nil
	}
	h := n2rHistory{Profile: p, served: served, Meals: map[string][]model.NutritionMeal{}, Omega: map[string]float64{}}
	calendar := n2rCalendar{loc: p.Location, served: served}
	// Every step between dates is on the date keys (D375): stepping instants parsed in the account's zone drifts a
	// day across a skipped midnight.
	historyKey := addCivilDays(from, -n2rLookback)
	startKey := addCivilDays(historyKey, -1)
	start, last := calendar.date(startKey), calendar.date(to)
	// One night earlier than the range: the first date's caffeine window starts at the night before's bedtime.
	var err error
	h.Bedtimes, h.BedSource, err = nutritionBedtimesWith(ctx, tx, user, addCivilDays(from, -1), to, recovery)
	if err != nil {
		return h, err
	}
	// The last intake date can have an expected or measured bedtime on the next
	// local date (D354). Load through the later candidate, then select per input.
	lastBedtime := calendar.expectedBedtimeOn(to, p.ExpectedBedtime)
	if actual := h.Bedtimes[to]; actual != nil && (lastBedtime == nil || actual.After(*lastBedtime)) {
		lastBedtime = actual
	}
	meals, err := n2rMeals(ctx, tx, user, startKey, to, asOf, lastBedtime)
	if err != nil {
		return h, err
	}
	for _, m := range meals {
		h.Meals[m.LocalDate] = append(h.Meals[m.LocalDate], m)
	}
	goals, err := readNutritionGoals(ctx, tx, user)
	if err != nil {
		return h, err
	}
	h.BaseKcal = goals.Targets["energy_kcal"]
	h.Workouts, err = listWorkoutsBetween(ctx, tx, user, calendar.start(start, 0), calendar.start(last, 2), false, false)
	if err != nil {
		return h, err
	}
	h.Workouts = slices.DeleteFunc(h.Workouts, func(w model.Workout) bool { return w.End.After(asOf) })
	coaching, err := readCoachingState(ctx, tx, user, false)
	if err != nil {
		return h, err
	}
	if coaching != nil {
		consent, err := currentConsent(ctx, tx, user)
		if err != nil {
			return h, err
		}
		sexUse := coachingSex(consent, namedUse(policy, coachingNamesSex), p.Sex)
		h.Coaching, err = loadCoaching(ctx, tx, user, p, historyKey, to, asOf, coaching, recovery,
			namedUse(policy, namesStatus), calendar, sexUse, false)
		if err != nil {
			return h, err
		}
		if coaching.SweatRate != nil {
			h.Profile.SweatRateLPH = coaching.SweatRate
		}
		if coaching.Parameters.SweatSodium != nil {
			h.Profile.SweatSodiumMgL = coaching.Parameters.SweatSodium
		} else if coaching.GoalProfile.SweatSodium != nil {
			h.Profile.SweatSodiumMgL = coaching.GoalProfile.SweatSodium
		}
		h.Workouts = nil
		for _, w := range h.Coaching.workouts {
			if w.End.After(calendar.start(start, 0)) {
				m := w.Model()
				if state, ok := h.Coaching.plans[w.Start.In(p.Location).Format(time.DateOnly)]; ok {
					net := energy.Workout(w, state.Physiology).NetKcal
					m.EnergyKcal = &net
				}
				h.Workouts = append(h.Workouts, m)
			}
		}
	}
	for civil, end := civilDay(historyKey), civilDay(to); !civil.After(end); civil = civil.AddDate(0, 0, 1) {
		key := civil.Format(time.DateOnly)
		d := calendar.date(key)
		target := score.EnergyTarget(h.BaseKcal, h.Workouts, calendar.start(d, 0), calendar.start(d, 1))
		if plan := h.Coaching.n2rPlan(key); plan != nil {
			target = plan.EnergyKcal
		}
		if v := score.EPAIntake(h.Meals[key], target); v != nil {
			h.Omega[key] = *v
		}
	}
	current := slices.DeleteFunc(slices.Clone(meals), func(m model.NutritionMeal) bool { return m.LocalDate < from || m.LocalDate > to })
	if len(current) > 0 {
		neighbors, samples, err := nutritionGlucoseInputs(ctx, tx, user, current[0].ConsumedAt, current[len(current)-1].ConsumedAt)
		if err != nil {
			return h, err
		}
		samples = slices.DeleteFunc(samples, func(g model.NutritionGlucoseSample) bool { return g.Timestamp.After(asOf) })
		neighbors = slices.DeleteFunc(neighbors, func(t time.Time) bool { return t.After(asOf) })
		h.Glucose = score.GlucoseByMeal(current, neighbors, samples)
	}
	return h, nil
}

// n2rPlan is the target eligible for a new calculation (an N2R budget, its omega history, a card, a fuel target):
// nil for a day without a plan and for a plan that may not inform this walk (coachingPlanDay.mayInform), so the
// calculation falls back to what a day without a plan uses. Showing the saved plan as it was captured does not
// go through here.
func (d coachingData) n2rPlan(day string) *model.CoachingPlan {
	state, ok := d.plans[day]
	if !ok || !state.mayInform(d.sexAdjusted) {
		return nil
	}
	return &state.Plan
}

func (h n2rHistory) input(date string, measuredBed bool) score.N2RInput {
	in, _ := h.inputSource(date, measuredBed)
	return in
}

// n2r is the score of a day with the bedtime it used named in BedtimeSource (D293).
func (h n2rHistory) n2r(date string, measuredBed bool) model.N2RScore {
	in, source := h.inputSource(date, measuredBed)
	result := score.N2R(in)
	result.BedtimeSource = source
	return result
}

// inputSource is input and which bedtime it holds: the night's measured sleep start (wearable), else the next
// morning's check-in (checkin), else the profile's expected bedtime (expected); empty without any. Only a night
// that has passed (measuredBed) takes a measured or reported one.
func (h n2rHistory) inputSource(date string, measuredBed bool) (score.N2RInput, string) {
	calendar := n2rCalendar{loc: h.Profile.Location, served: h.served}
	day := calendar.date(date)
	bed, source := h.bedtime(calendar, date, measuredBed)
	var history []score.OmegaDay
	for age := 1; age <= n2rLookback; age++ {
		if mg, ok := h.Omega[addCivilDays(date, -age)]; ok {
			history = append(history, score.OmegaDay{Age: age, Mg: mg})
		}
	}
	input := score.N2RInput{Profile: h.Profile.N2RProfile, BaseKcal: h.BaseKcal, Start: calendar.start(day, 0), End: calendar.start(day, 1),
		Bedtime: bed, Meals: h.Meals[date], PriorMeals: h.Meals[addCivilDays(date, -1)],
		Workouts: h.Workouts, Glucose: h.Glucose, Omega: history, CalibratedHalfH: h.Profile.Calibrated}
	// Caffeine evidence is its own window, not the calendar date (D354, D375). Daily nutrient totals keep theirs.
	if bed != nil {
		input.CaffeineMeals = h.caffeineWindow(calendar, date, *bed)
	}
	input.Coaching = h.Coaching.n2rPlan(date)
	if state, ok := h.Coaching.plans[date]; ok {
		input.Profile.BodyMassKG = state.Physiology.MassKG
	}
	return input, source
}

// bedtime is the bedtime of the night after the date and whose it is: the measured one (or the check-in's) when the
// caller takes measured ones and there is one, else the profile's expected bedtime; nil without either.
func (h n2rHistory) bedtime(calendar n2rCalendar, date string, measured bool) (*time.Time, string) {
	if actual := h.Bedtimes[date]; measured && actual != nil {
		return actual, h.BedSource[date]
	}
	if bed := calendar.expectedBedtimeOn(date, h.Profile.ExpectedBedtime); bed != nil {
		return bed, model.N2RBedtimeExpected
	}
	return nil, ""
}

// caffeineWindow is the meal evidence of the night that ends at bed: every meal consumed after the previous night's
// bedtime and through this one, whichever date it was logged under, in consumption order. Consecutive nights'
// windows share no instant, so one coffee after midnight supplies one night, and an item of unknown caffeine
// disqualifies only the night it falls in (D375). The same slice feeds the bedtime subtotal and the completeness
// check of the exposure (score.N2RInput.BedtimeMeals). The previous bedtime is the measured one when the history
// has it, else the expected one (a night that has passed is measured whenever a measurement exists); without
// either, or when it is not before this bedtime, the window opens at the start of the intake date: that night has no
// bedtime of its own to claim evidence. The slice is never nil.
func (h n2rHistory) caffeineWindow(calendar n2rCalendar, date string, bed time.Time) []model.NutritionMeal {
	after, _ := h.caffeineFloor(calendar, date, bed)
	window := []model.NutritionMeal{}
	for _, meals := range h.Meals {
		for _, m := range meals {
			if m.ConsumedAt.After(after) && !m.ConsumedAt.After(bed) {
				window = append(window, m)
			}
		}
	}
	slices.SortFunc(window, func(a, b model.NutritionMeal) int {
		if c := a.ConsumedAt.Compare(b.ConsumedAt); c != 0 {
			return c
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return window
}

// caffeineFloor is where the night's caffeine window opens (exclusive) and the previous night's bedtime that set it:
// nil when the window opens at the start of the intake date instead. A saved night records it so that the nights on
// either side can be checked against each other when one of them is rewritten (refreshN2RNightTx, D375).
func (h n2rHistory) caffeineFloor(calendar n2rCalendar, date string, bed time.Time) (time.Time, *time.Time) {
	if previous, _ := h.bedtime(calendar, addCivilDays(date, -1), true); previous != nil && previous.Before(bed) {
		return *previous, previous
	}
	return calendar.start(calendar.date(date), 0), nil
}

func addN2RDays(ctx context.Context, tx pgx.Tx, user uuid.UUID, days []model.NutritionDaily, now time.Time, policy string) error {
	p, err := readN2RProfile(ctx, tx, user, false)
	if err != nil || p == nil {
		return err
	}
	return addN2RDaysForProfile(ctx, tx, user, *p, days, now, policy)
}

func addN2RDaysForProfile(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, days []model.NutritionDaily, now time.Time, policy string) error {
	today := now.In(p.Location).Format(time.DateOnly)
	// The Nutrition sick mode (D332): a sick date's plan, which feeds n2r.budget, is
	// protective exactly as the briefing's is, today's live one and a past day's
	// frozen one alike, while the status gate allows that date. Inert until a
	// privacy version names the status.
	h, err := readN2RHistory(ctx, tx, user, p, days[0].LocalDate, days[len(days)-1].LocalDate, now, policy, namesAthleteStatus)
	if err != nil {
		return err
	}
	for i := range days {
		value := h.n2r(days[i].LocalDate, days[i].LocalDate < today)
		days[i].N2R = &value
	}
	return nil
}
