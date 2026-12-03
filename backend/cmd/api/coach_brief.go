package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const coachBriefPath = "/v1/coach/brief"

func (h *handler) coachBrief(w http.ResponseWriter, r *http.Request) {
	day, explicit := coachBriefDay(r.URL.RawQuery)
	if explicit {
		d, err := time.Parse(dayLayout, day)
		if err != nil || d.Format(dayLayout) != day {
			httpx.WriteError(w, http.StatusBadRequest, "day must be YYYY-MM-DD")
			return
		}
	}
	now := h.coachingNow()
	loc, err := h.location(r)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	today := todayIn(now, loc)
	todayKey := today.Format(dayLayout)
	if explicit && (day < today.AddDate(0, 0, -13).Format(dayLayout) || day > todayKey) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "day is outside the brief window")
		return
	}
	u := userOf(r)
	all, err := h.st.Flags(r.Context())
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	if !flags.Enabled(all, model.FlagTodayRecommendation, u.ID) {
		httpx.NotFound(w, r)
		return
	}
	if !explicit {
		day = todayKey
	}
	brief, err := h.readCoachBrief(r, day, explicit, now.In(loc), all)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, brief)
}

// Keep a malformed day visible to validation even when the query decoder would
// otherwise drop the parameter. Other parameters have no bearing on the brief.
func coachBriefDay(raw string) (string, bool) {
	for field := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(field, "=")
		name, err := url.QueryUnescape(key)
		if err == nil && name == "day" {
			day, err := url.QueryUnescape(value)
			if err != nil {
				return "", true
			}
			return day, true
		}
	}
	return "", false
}

// sqlState is the shape of a Postgres error code (five digits or upper-case letters).
var sqlState = regexp.MustCompile(`^[0-9A-Z]{5}$`)

// coachBriefUnavailable answers a failed stored read with 503 and logs the failure's class (request id from the
// context). The error's text is never logged: a Postgres message can quote the stored value it rejected (a 22P02
// on a cast names the text), and the brief reads health values and free text (D361). The line carries the
// operation and one value from a closed set: the SQLSTATE of a database error, else timeout, canceled or other.
func coachBriefUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	class := slog.String("class", "other")
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && sqlState.MatchString(pgErr.Code):
		class = slog.String("sqlstate", pgErr.Code)
	case errors.Is(err, context.DeadlineExceeded):
		class = slog.String("class", "timeout")
	case errors.Is(err, context.Canceled):
		class = slog.String("class", "canceled")
	}
	slog.Default().ErrorContext(r.Context(), "coach brief read failed", "op", "coach_brief_read", class)
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "coach brief temporarily unavailable")
}

type coachBriefInput struct {
	now                     time.Time
	day                     string
	stale                   bool
	score                   model.DailyScore
	yesterday               *model.DailyScore
	checkins                map[string]int
	checkinsOn              bool
	load, yesterdayLoad     model.TrainingLoad
	status, yesterdayStatus string
	nights                  []scoring.Night
	sleepHistory            []store.History
	sleepBase               int
	nutrition               store.CoachBriefNutrition
	nutritionAccess, adult  bool
}

func (h *handler) readCoachBrief(r *http.Request, day string, explicit bool, now time.Time, all []model.FeatureFlag) (model.CoachBrief, error) {
	ctx, u, loc := r.Context(), userOf(r), now.Location()
	checkinsOn := flags.Enabled(all, model.FlagRecoveryCheckin, u.ID)
	date, _ := time.Parse(dayLayout, day)
	start := date.AddDate(0, 0, -1)
	if !explicit {
		// If we fall back a day, we still need the score and check-in before it.
		start = start.AddDate(0, 0, -1)
	}
	from := start.Format(dayLayout)
	// One snapshot: a check-in is hidden by a wearable night of its day, so scores and check-ins must agree.
	rows, checkins, err := h.st.CoachBriefMorning(ctx, u.ID, from, day, checkinsOn)
	if err != nil {
		return model.CoachBrief{}, err
	}
	scores := make(map[string]model.DailyScore, len(rows))
	for _, row := range rows {
		scores[row.Day] = row
	}
	stale := false
	if !explicit && !briefMorningInput(day, scores, checkins) {
		prev := date.AddDate(0, 0, -1)
		if briefMorningInput(prev.Format(dayLayout), scores, checkins) {
			date, day, stale = prev, prev.Format(dayLayout), true
		}
	}
	prev := date.AddDate(0, 0, -1).Format(dayLayout)
	priorLoadDay := date.AddDate(0, 0, -2).Format(dayLayout)
	inputs, _, firstSession, err := h.trainingLoadInputs(ctx, u.ID, loc, priorLoadDay, prev, false, checkinsOn, nil)
	if err != nil {
		return model.CoachBrief{}, err
	}
	periods, err := h.effectiveStatusPeriods(r, prev, day)
	if err != nil {
		return model.CoachBrief{}, err
	}
	storedNights, err := h.st.StoredNights(ctx, u.ID, date.AddDate(0, 0, -6).Format(dayLayout), day)
	if err != nil {
		return model.CoachBrief{}, err
	}
	nights := make([]scoring.Night, 0, len(storedNights))
	for _, n := range storedNights {
		if night, ok := scoring.ParseNight(n.Day, n.Start, n.End); ok {
			nights = append(nights, night)
		}
	}
	var history []store.History
	if len(nights) >= 3 {
		history, err = h.st.ScoreHistory(ctx, u.ID, sleepPlanHistoryEnd(now), 7)
		if err != nil {
			return model.CoachBrief{}, err
		}
	}
	var grant *model.Consent
	if h.n2rConsented(u) {
		grant = u.Consent
	}
	access := flags.Enabled(all, model.FlagNutrition, u.ID)
	diaryOn := access || flags.Enabled(all, model.FlagNutritionDiary, u.ID)
	adult := u.BirthYear != nil && model.RyftAgeAdult(date.Year(), *u.BirthYear)
	nutrition, err := h.st.ReadCoachBriefNutrition(ctx, u.ID, day, now, loc, grant, access, diaryOn, checkinsOn, h.statusPolicy())
	if err != nil {
		return model.CoachBrief{}, err
	}
	score := scores[day]
	score.Day = day
	in := coachBriefInput{
		now: now, day: day, stale: stale, score: score, checkins: checkins, checkinsOn: checkinsOn,
		load: scoring.TrainingLoadOn(prev, inputs, firstSession), yesterdayLoad: scoring.TrainingLoadOn(priorLoadDay, inputs, firstSession),
		status: statusOnDay(periods, day), yesterdayStatus: statusOnDay(periods, prev),
		nights: nights, sleepHistory: history, sleepBase: u.SleepBaseMin,
		nutrition: nutrition, nutritionAccess: access, adult: adult,
	}
	if score, ok := scores[prev]; ok {
		in.yesterday = &score
	}
	return assembleCoachBrief(in), nil
}

func briefMorningInput(day string, scores map[string]model.DailyScore, checkins map[string]int) bool {
	_, checkin := checkins[day]
	return checkin || scores[day].WearableNight && scores[day].Recovery != nil
}

func statusOnDay(periods []model.StatusPeriod, day string) string {
	for _, period := range periods {
		if period.From <= day && (period.Until == nil || day <= *period.Until) {
			return period.Status
		}
	}
	return ""
}

func assembleCoachBrief(in coachBriefInput) model.CoachBrief {
	recover := scoring.BriefSleepWindow(in.nights, in.sleepBase, in.sleepHistory, in.now)
	plan, previousPlan := in.nutrition.Plan, in.nutrition.Yesterday
	var history [14]scoring.BriefFuelDay
	for i, entry := range in.nutrition.History {
		history[i] = scoring.BriefFuelDay{Day: entry, FrozenEnergy: in.nutrition.FrozenEnergy[i]}
	}
	rules := scoring.BriefInputs{
		Load: in.load, Status: in.status, CheckinsOn: in.checkinsOn, HasSleepWindow: recover != nil,
		BaselineNights: in.score.BaselineDays, FuelGate: scoring.BriefFuelGate(plan != nil, history),
	}
	if value, _, ok := targetRecovery(in.score, in.checkins); ok {
		rules.Recovery, rules.RecoveryShown = &value, &value
	}
	if in.score.WearableNight && in.score.Recovery != nil {
		rules.Wearable, rules.RecoveryShown = true, in.score.Recovery
		rules.ShortHistory = shortRecoveryHistory(in.score)
	}
	// The read supplies evidence for the fuel gate. The fuel signals arrive in A3 (D376).
	result := scoring.EvaluateBrief(rules)
	return model.CoachBrief{
		Day: in.day, AsOf: in.now.UTC(), Stale: in.stale, Setup: briefSetup(in),
		Stance: result.Stance, Train: result.Train, Confidence: result.Confidence, Calibration: result.Calibration,
		Fuel: scoring.BriefFuel(plan, previousPlan), Recover: recover, Reasons: result.Reasons,
		Guardrails: []model.CoachGuardrail{}, Yesterday: briefYesterday(in), Levers: result.Levers,
	}
}

func briefSetup(in coachBriefInput) model.CoachSetup {
	missing := []string{}
	if !in.adult {
		missing = append(missing, "birth_year")
	}
	if !in.nutrition.HasGoal {
		missing = append(missing, "goal", "height")
	}
	if !in.nutrition.HasProfile {
		missing = append(missing, "weight")
	}
	if !in.nutritionAccess {
		missing = append(missing, "nutrition_access")
	}
	if !in.nutrition.Consented {
		missing = append(missing, "consent")
	}
	state := "ready"
	switch {
	case !in.nutrition.HasGoal && !in.nutrition.HasProfile:
		state = "not_started"
	case len(missing) != 0:
		state = "incomplete"
	}
	return model.CoachSetup{State: state, Missing: missing}
}

func briefYesterday(in coachBriefInput) *model.CoachYesterday {
	plan := in.nutrition.Yesterday
	if in.yesterday == nil && plan == nil {
		return nil
	}
	out := &model.CoachYesterday{Effect: []string{}}
	if in.yesterday != nil {
		out.Strain = in.yesterday.Strain
		if value, source, ok := targetRecovery(*in.yesterday, in.checkins); ok && in.yesterdayStatus == "" {
			target := scoring.StrainTarget(value, source, &in.yesterdayLoad)
			out.StrainTarget = &model.CoachRange{Min: target.Min, Max: target.Max}
		}
	}
	if in.nutrition.YesterdayKcal != nil {
		out.EnergyKcal = ptr(scoring.BriefWhole(*in.nutrition.YesterdayKcal))
	}
	if plan != nil {
		out.EnergyTargetKcal = ptr(scoring.BriefWhole(plan.EnergyKcal))
	}
	return out
}
