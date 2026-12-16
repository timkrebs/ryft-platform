package main

import (
	"context"
	"time"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

// namesProfileBody is whether the account's current consent is to a policy version that names profile body data
// (model.NamesProfileBody, the list the profile gate and ingest's Fitness gate read). A withdrawn consent is not.
func namesProfileBody(u model.User) bool {
	return u.Consent != nil && model.NamesProfileBody(u.Consent.PolicyVersion)
}

// restingInputs are the profile values the Henry estimate reads. The weight and sex are body data the privacy text
// names from policy 2026-11-28, so they are read only while the account's current consent is to a version that
// names them; otherwise only the birth year is passed, which yields no estimate (D310). current is the newest
// weigh-in the profile serves (h.currentWeighIn): the estimate uses it only when it is the manual one. When a newer
// HealthKit weigh-in exists there is no estimate rather than a stale one, and a HealthKit weight never feeds it: it
// stays behind sync.fitness_types.
func restingInputs(u model.User, current *scoring.WeighIn) scoring.RestingInputs {
	in := scoring.RestingInputs{BirthYear: u.BirthYear}
	if namesProfileBody(u) && current != nil && current.Source == model.WeightSourceManual {
		kg := current.KG
		in.WeightKG, in.Sex = &kg, u.Sex
	}
	return in
}

// energyDayProgress uses the first instant of each local date, including days with
// skipped or repeated midnights (D349). A stored day after local today (the user travelled
// west) has not started here.
func energyDayProgress(day string, now time.Time) (partial bool, elapsed float64) {
	today := now.Format(dayLayout)
	if day > today {
		return true, 0
	}
	if day != today {
		return false, 1
	}
	year, month, dayOfMonth := now.Date()
	loc := now.Location()
	start := scoring.DayStartIn(year, month, dayOfMonth, loc)
	end := scoring.DayStartIn(year, month, dayOfMonth+1, loc)
	return true, float64(now.Sub(start)) / float64(end.Sub(start))
}

// optionalReadTimeout bounds one group of a day route's optional reads together: net energy's, the diary's (the
// flags and its totals) and the weigh-in's (D310; one deadline, Codex round 2), and the Fitness tiles' (D311, Codex
// round 4 on #271), each group under its own deadline. Each is an ordinary indexed read that answers in milliseconds;
// two seconds leaves room for a cold pooled connection and is still far below the app's own request timeout, so
// reads that do not answer cost a day route two seconds at most and the parts they feed, never the route.
const optionalReadTimeout = 2 * time.Second

// diaryIntake reads the diary's energy totals per local date for [from, to] when the account has the diary on
// (nutrition.enabled or nutrition.diary_enabled). ok is false when intake is unknown: the diary is off, or a read
// failed or ran out of time. It never returns an error: the day routes did not touch the nutrition schema before
// net energy and must not fail on it, so a failure is one fixed warn line (the error could carry private database
// values) and intake reads as unknown. It runs after the routes' required reads, under the deadline withDayEnergy sets.
func (h *handler) diaryIntake(ctx context.Context, user model.User, from, to string) (byDay map[string]model.NutritionDaily, ok bool) {
	if !model.NamesFoodDiary(h.beta.PrivacyPolicyVersion) || user.Consent == nil || !model.NamesFoodDiary(user.Consent.PolicyVersion) {
		return nil, false
	}
	all, err := h.st.Flags(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "net energy: diary totals unavailable")
		return nil, false
	}
	if !flags.Enabled(all, model.FlagNutrition, user.ID) && !flags.Enabled(all, model.FlagNutritionDiary, user.ID) {
		return nil, false
	}
	days, err := h.st.NutritionEnergyTotals(ctx, user.ID, from, to)
	if err != nil {
		h.log.WarnContext(ctx, "net energy: diary totals unavailable")
		return nil, false
	}
	byDay = make(map[string]model.NutritionDaily, len(days))
	for _, d := range days {
		byDay[d.LocalDate] = d
	}
	return byDay, true
}

// estimateInputs are the Henry estimate's inputs for rows. The weigh-in is read only when a row has no measured
// resting total and the consent names profile body data; the read runs under the deadline withDayEnergy sets, and a
// failure or a timeout is no estimate (the newest weigh-in cannot be told), with one fixed warn line, never a failed
// route.
func (h *handler) estimateInputs(ctx context.Context, user model.User, rows []model.DailyScore) scoring.RestingInputs {
	needed := false
	for _, row := range rows {
		needed = needed || row.RestingKcal == nil
	}
	if !needed || !namesProfileBody(user) {
		return restingInputs(user, nil)
	}
	current, err := h.currentWeighIn(ctx, user)
	if err != nil {
		h.log.WarnContext(ctx, "net energy: weight unavailable")
		return restingInputs(user, nil)
	}
	return restingInputs(user, current)
}

func (h *handler) withDayEnergy(ctx context.Context, user model.User, from, to string, now time.Time, rows []model.DailyScore) error {
	if len(rows) == 0 {
		return nil
	}
	// One deadline for the optional reads together, so a route waits for them once, not once per read.
	optional, cancel := context.WithTimeout(ctx, optionalReadTimeout)
	byDay, diaryOn := h.diaryIntake(optional, user, from, to)
	inputs := h.estimateInputs(optional, user, rows)
	cancel()
	for i := range rows {
		row := &rows[i]
		partial, elapsed := energyDayProgress(row.Day, now)
		diary := byDay[row.Day]
		total, ok := diary.Nutrients["energy_kcal"]
		in := scoring.EnergyInputs{
			IntakeKcal: total.KnownSubtotal, Meals: diary.Meals, DiaryOn: diaryOn, IntakeComplete: (ok && total.Complete) || diary.Items == 0,
			ActiveKcal: row.ActiveKcal, MeasuredResting: row.RestingKcal, PartialDay: partial,
		}
		if in.MeasuredResting == nil {
			day, err := time.Parse(dayLayout, row.Day)
			if err != nil {
				return err
			}
			in.EstimatedResting = scoring.RestingEstimateKcal(inputs, day, elapsed)
		}
		row.Energy = scoring.DayEnergyOf(in)
	}
	return nil
}
