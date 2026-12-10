package coach

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const dayLayout = time.DateOnly

// Store reads the stored evidence used to assemble a brief.
type Store interface {
	Flags(context.Context) ([]model.FeatureFlag, error)
	CoachSubject(context.Context, uuid.UUID) (model.User, error)
	HealthGrantCurrent(context.Context, uuid.UUID, *model.Consent) (bool, error)
	CoachBriefMorning(context.Context, uuid.UUID, string, string, bool, func(store.CheckinFacts) int) ([]model.DailyScore, map[string]int, error)
	TrainingLoadStore
	StatusStore
	StoredNights(context.Context, uuid.UUID, string, string) ([]store.StoredNight, error)
	ScoreHistory(context.Context, uuid.UUID, string, int) ([]store.History, error)
	ReadCoachBriefNutrition(context.Context, uuid.UUID, string, time.Time, *time.Location, *model.Consent, bool, bool, bool, func(string) bool) (store.CoachBriefNutrition, error)
	CoachDecision(context.Context, uuid.UUID, string, *model.Consent) (*model.CoachDecision, error)
}

// Policy gates Nutrition, status and decision-log evidence.
type Policy struct {
	Pilot                 store.PilotPolicy
	Version               string
	NamesStatus, NamesLog func(string) bool
}

// Coach assembles briefs for readers and notification producers.
type Coach struct {
	St     Store
	Policy Policy
	Now    func() time.Time
}

// Result holds the wire brief and the plan and consent context used by its producers.
type Result struct {
	Brief           model.CoachBrief
	Plan            *model.CoachingPlan
	CoachingVersion string
	ModelVersion    string
	YesterdayStatus string
	GuardrailOpen   bool
	NutritionGrant  *model.Consent
	// Availability is the complete-day availability of the served day the brief acted on (GREEN, YELLOW, RED or
	// UNKNOWN; "" without the Nutrition grant). The guardrail's period tracking reads it: GREEN ends a period (D380).
	Availability string
	// LastGreen is the latest GREEN day of the 14-day complete-day window ending on the served day ("" for none or
	// without the grant): a GREEN day without a brief of its own still ends the period (code review R1 on #324).
	LastGreen string
}

func ptr[T any](v T) *T { return &v }

// LastGreen is the latest GREEN day of the 14-day window ending on day (window[13] is day itself), "" for none.
func LastGreen(day string, window [14]model.Availability) string {
	for i := len(window) - 1; i >= 0; i-- {
		if window[i].State == periodization.AvailabilityGreen {
			return civilDate(day).AddDate(0, 0, i-(len(window)-1)).Format(dayLayout)
		}
	}
	return ""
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
	previousDecision        *model.CoachDecision
}

// BriefGrantValid reports whether the current grant matches a serving policy that covers the daily brief.
func BriefGrantValid(grant *model.Consent, version string) bool {
	return model.NamesCoachBrief(version) && grant != nil && grant.PolicyVersion == version
}

// Day assembles the requested day or selects a stale day for an implicit read.
func (c Coach) Day(ctx context.Context, u model.User, all []model.FeatureFlag, day string, explicit bool) (Result, error) {
	if !BriefGrantValid(u.Consent, c.Policy.Version) {
		return Result{}, store.ErrConsentRequired
	}
	current, err := c.St.HealthGrantCurrent(ctx, u.ID, u.Consent)
	if err != nil {
		return Result{}, err
	}
	if !current {
		return Result{}, store.ErrConsentRequired
	}
	loc, err := Location(u.TZ)
	if err != nil {
		return Result{}, err
	}
	now := c.Now().In(loc)
	checkinsOn := flags.Enabled(all, model.FlagRecoveryCheckin, u.ID)
	date, _ := time.Parse(dayLayout, day)
	start := date.AddDate(0, 0, -1)
	if !explicit {
		// If we fall back a day, we still need the score and check-in before it.
		start = start.AddDate(0, 0, -1)
	}
	from := start.Format(dayLayout)
	// One snapshot: a check-in is hidden by a wearable night of its day, so scores and check-ins must agree.
	rows, checkins, err := c.St.CoachBriefMorning(ctx, u.ID, from, day, checkinsOn, scoring.CheckinRecoveryWithoutN2R)
	if err != nil {
		return Result{}, err
	}
	scores := make(map[string]model.DailyScore, len(rows))
	for _, row := range rows {
		scores[row.Day] = row
	}
	stale := false
	if !explicit && !MorningInput(day, scores, checkins) {
		prev := date.AddDate(0, 0, -1)
		if MorningInput(prev.Format(dayLayout), scores, checkins) {
			date, day, stale = prev, prev.Format(dayLayout), true
		}
	}
	prev := date.AddDate(0, 0, -1).Format(dayLayout)
	priorLoadDay := date.AddDate(0, 0, -2).Format(dayLayout)
	inputs, _, firstSession, err := TrainingLoadInputs(ctx, c.St, u.ID, loc, priorLoadDay, prev, false, checkinsOn, nil)
	if err != nil {
		return Result{}, err
	}
	namesStatus := c.Policy.NamesStatus
	if !flags.Enabled(all, model.FlagTodayRecommendation, u.ID) {
		namesStatus = nil
	}
	periods, err := StatusPeriods(ctx, c.St, u, prev, day, namesStatus)
	if err != nil {
		return Result{}, err
	}
	storedNights, err := c.St.StoredNights(ctx, u.ID, date.AddDate(0, 0, -6).Format(dayLayout), day)
	if err != nil {
		return Result{}, err
	}
	nights := make([]scoring.Night, 0, len(storedNights))
	for _, n := range storedNights {
		if night, ok := scoring.ParseNight(n.Day, n.Start, n.End); ok {
			nights = append(nights, night)
		}
	}
	var history []store.History
	if len(nights) >= 3 {
		history, err = c.St.ScoreHistory(ctx, u.ID, SleepPlanHistoryEnd(now), 7)
		if err != nil {
			return Result{}, err
		}
	}
	grant := c.Policy.Pilot.Grant(u.Consent, c.Policy.Version)
	access := flags.Enabled(all, model.FlagNutrition, u.ID)
	diaryOn := access || flags.Enabled(all, model.FlagNutritionDiary, u.ID)
	adult := u.BirthYear != nil && model.RyftAgeAdult(date.Year(), *u.BirthYear)
	nutrition, err := c.St.ReadCoachBriefNutrition(ctx, u.ID, day, now, loc, grant, access, diaryOn, checkinsOn, namesStatus)
	if err != nil {
		return Result{}, err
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
	if nutrition.Consented && c.Policy.NamesLog != nil && c.Policy.NamesLog(grant.PolicyVersion) {
		in.previousDecision, err = c.St.CoachDecision(ctx, u.ID, prev, grant)
		if err != nil {
			return Result{}, err
		}
	}
	out := assembleCoachBrief(in)
	if nutrition.Consented {
		out.NutritionGrant = grant
	}
	return out, nil
}

// MorningInput reports whether the day has wearable recovery or a current check-in.
func MorningInput(day string, scores map[string]model.DailyScore, checkins map[string]int) bool {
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

func assembleCoachBrief(in coachBriefInput) Result {
	recover := scoring.BriefSleepWindow(in.nights, in.sleepBase, in.sleepHistory, in.now)
	plan, previousPlan := in.nutrition.Plan, in.nutrition.Yesterday
	result, term := evaluateDay(in.score, in.checkins, in.checkinsOn, in.load, in.status, recover != nil, plan, in.nutrition.TodayEvidence)
	served, decision := variant(plan, result, term)
	var previous *store.CoachBriefPlan
	var previousDecision scoring.BriefPlanDecision
	if previousPlan != nil {
		score := model.DailyScore{Day: civilDate(in.day).AddDate(0, 0, -1).Format(dayLayout)}
		if in.yesterday != nil {
			score = *in.yesterday
		}
		rules, fuel := evaluateDay(score, in.checkins, in.checkinsOn, in.yesterdayLoad, in.yesterdayStatus, false, previousPlan, in.nutrition.YesterdayEvidence)
		previous, previousDecision = variant(previousPlan, rules, fuel)
	}
	out := Result{YesterdayStatus: in.yesterdayStatus, CoachingVersion: store.CoachingVersion, ModelVersion: scoring.ModelVersion}
	if in.score.ModelVersion != nil {
		out.ModelVersion = *in.score.ModelVersion
	}
	if served != nil {
		out.Plan, out.CoachingVersion = &served.CoachingPlan, served.Version
	}
	guardrails, open := guardrails(in, result, term, plan, decision)
	out.GuardrailOpen = open
	if in.nutrition.Consented {
		out.Availability = in.nutrition.TodayEvidence.Availability.State
		out.LastGreen = LastGreen(in.day, in.nutrition.Availability)
	}
	out.Brief = model.CoachBrief{
		Day: in.day, AsOf: in.now.UTC(), Stale: in.stale, Setup: briefSetup(in),
		Stance: result.Stance, Train: result.Train, Confidence: result.Confidence, Calibration: result.Calibration,
		Fuel: scoring.BriefFuelDecided(served, previous, decision, previousDecision), Recover: recover, Reasons: result.Reasons,
		Guardrails: guardrails, Yesterday: briefYesterday(in, previous, result, decision, served), Levers: result.Levers,
	}
	return out
}

func civilDate(key string) time.Time {
	date, _ := time.Parse(dayLayout, key)
	return date
}

func evaluateDay(score model.DailyScore, checkins map[string]int, checkinsOn bool, load model.TrainingLoad,
	status string, sleepWindow bool, plan *store.CoachBriefPlan, evidence store.CoachFuelEvidence) (scoring.BriefRules, scoring.BriefFuelTerm) {
	rules := scoring.BriefInputs{Load: load, Status: status, CheckinsOn: checkinsOn, HasSleepWindow: sleepWindow, BaselineNights: score.BaselineDays}
	if value, _, ok := TargetRecovery(score, checkins); ok {
		rules.Recovery, rules.RecoveryShown = &value, &value
	}
	if score.WearableNight && score.Recovery != nil {
		rules.Wearable, rules.RecoveryShown = true, score.Recovery
		rules.ShortHistory = ShortRecoveryHistory(score)
	}
	term := scoring.EvaluateBriefFuel(plan != nil, evidence.History, evidence.Tagged, evidence.Availability)
	term.Inputs(&rules)
	return scoring.EvaluateBrief(rules), term
}

func variant(plan *store.CoachBriefPlan, result scoring.BriefRules, term scoring.BriefFuelTerm) (*store.CoachBriefPlan, scoring.BriefPlanDecision) {
	if plan == nil {
		return plan, scoring.BriefPlanDecision{}
	}
	if plan.Fit.Mass <= 0 && plan.Fit.Maintenance <= 0 {
		// Neither a fit nor a validated maintenance (a frozen row whose projected_kcal does not reproduce its deficit,
		// X2, Y4): the signals need the maintenance and are skipped, but a complete-day availability RED still pauses a
		// running deficit (D360 row 2, the owner's rule of 2026-12-03), at the plan's energy plus the smallest deficit
		// it can run, never above its maintenance.
		if !term.AvailRED {
			return plan, scoring.BriefPlanDecision{}
		}
		decision := periodization.DecideDeficit(plan.CoachingPlan, plan.Goal, true, result.DeficitSignals)
		if !decision.Moved {
			return plan, scoring.BriefPlanDecision{}
		}
		served := *plan
		served.CoachingPlan = periodization.PauseWithoutFit(plan.CoachingPlan, decision)
		return &served, scoring.BriefPlanDecision{Deficit: decision}
	}
	decision := periodization.DecideDeficit(plan.CoachingPlan, plan.Goal, term.AvailRED, result.DeficitSignals)
	class := ""
	if plan.Fit.Mass > 0 {
		// A held fit (a legacy row without a reliable mass, Y4) keeps the plan's own class: the class from the target
		// raises a mass-dependent ceiling.
		class = periodization.ClassFromTarget(plan.SessionClass, plan.PlannedSession, result.Train.StrainTarget)
	}
	served := *plan
	served.CoachingPlan = periodization.Variant(plan.CoachingPlan, plan.Fit, decision, class)
	return &served, scoring.BriefPlanDecision{Deficit: decision, FromTarget: class != ""}
}

func guardrails(in coachBriefInput, result scoring.BriefRules, term scoring.BriefFuelTerm,
	plan *store.CoachBriefPlan, decision scoring.BriefPlanDecision) ([]model.CoachGuardrail, bool) {
	out := []model.CoachGuardrail{}
	if term.Guardrail == "" {
		return out, false
	}
	var states [14]string
	for i, entry := range in.nutrition.Availability {
		states[i] = entry.State
	}
	states[13] = term.Guardrail
	index, open := scoring.GuardrailPeriod(states)
	return append(out, scoring.BriefGuardrail(term.Guardrail, civilDate(in.day).AddDate(0, 0, index-13).Format(dayLayout), result.Train, plan, decision)), open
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

func briefYesterday(in coachBriefInput, plan *store.CoachBriefPlan, rules scoring.BriefRules, decision scoring.BriefPlanDecision, served *store.CoachBriefPlan) *model.CoachYesterday {
	if in.yesterday == nil && plan == nil && in.previousDecision == nil && in.nutrition.YesterdayKcal == nil {
		return nil
	}
	out := &model.CoachYesterday{Effect: []string{}}
	if in.yesterday != nil {
		out.Strain = in.yesterday.Strain
		if value, source, ok := TargetRecovery(*in.yesterday, in.checkins); ok && in.yesterdayStatus == "" {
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
	if previous := in.previousDecision; previous != nil {
		out.Stance = &previous.Brief.Stance
		out.StrainTarget = previous.Brief.Train.StrainTarget
		out.Effect = scoring.BriefYesterdayEffect(rules.Train, in.nutrition.Plan, served, decision)
	}
	return out
}
