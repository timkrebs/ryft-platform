package coach

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// fakeStore is an in-memory Store: it answers from its fields the way the database would
// (scores and check-ins limited to the asked range, no Nutrition evidence without a grant)
// and records what was asked. Every test builds its own, so tests share no state.
type fakeStore struct {
	flags        []model.FeatureFlag
	subject      model.User
	scores       []model.DailyScore
	checkins     map[string]int
	loadDays     []store.TrainingLoadDay
	workouts     []store.TrainingLoadWorkout
	firstSession *time.Time
	periods      []model.StatusPeriod
	nights       []store.StoredNight
	history      []store.History
	nutrition    store.CoachBriefNutrition
	nutritionOn  map[string]store.CoachBriefNutrition // by day, instead of nutrition
	decision     *model.CoachDecision
	// fail maps a method name to the error it returns.
	fail map[string]error

	calls          map[string]int
	morning        []morningCall
	loadDaysArgs   [][2]string
	workoutsArgs   [][2]time.Time
	periodsArgs    []periodsCall
	nightsArgs     [][2]string
	historyEnd     []string
	nutritionArgs  []nutritionCall
	decisionDays   []string
	decisionGrants []*model.Consent
}

type morningCall struct {
	from, to string
	checkins bool
}

type periodsCall struct{ from, to, version string }

type nutritionCall struct {
	day                string
	grant              *model.Consent
	pilot, diary, chk  bool
	namesStatusWasNil  bool
	namesStatusAllowed bool
}

func (f *fakeStore) enter(name string) error {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
	return f.fail[name]
}

func (f *fakeStore) Flags(context.Context) ([]model.FeatureFlag, error) {
	return f.flags, f.enter("Flags")
}

func (f *fakeStore) HealthGrantCurrent(_ context.Context, _ uuid.UUID, grant *model.Consent) (bool, error) {
	return grant != nil && f.subject.Consent == grant, f.enter("HealthGrantCurrent")
}

func (f *fakeStore) CoachSubject(context.Context, uuid.UUID) (model.User, error) {
	if err := f.enter("CoachSubject"); err != nil {
		return model.User{}, err
	}
	return f.subject, nil
}

func (f *fakeStore) CoachBriefMorning(_ context.Context, _ uuid.UUID, from, to string, checkinsOn bool, _ func(store.CheckinFacts) int) ([]model.DailyScore, map[string]int, error) {
	f.morning = append(f.morning, morningCall{from, to, checkinsOn})
	if err := f.enter("CoachBriefMorning"); err != nil {
		return nil, nil, err
	}
	var rows []model.DailyScore
	for _, s := range f.scores {
		if s.Day >= from && s.Day <= to {
			rows = append(rows, s)
		}
	}
	checkins := map[string]int{}
	if checkinsOn {
		for day, v := range f.checkins {
			if day >= from && day <= to {
				checkins[day] = v
			}
		}
	}
	return rows, checkins, nil
}

func (f *fakeStore) TrainingLoadDays(_ context.Context, _ uuid.UUID, from, to string) ([]store.TrainingLoadDay, error) {
	f.loadDaysArgs = append(f.loadDaysArgs, [2]string{from, to})
	return f.loadDays, f.enter("TrainingLoadDays")
}

func (f *fakeStore) TrainingLoadWorkouts(_ context.Context, _ uuid.UUID, from, to time.Time) ([]store.TrainingLoadWorkout, error) {
	f.workoutsArgs = append(f.workoutsArgs, [2]time.Time{from, to})
	return f.workouts, f.enter("TrainingLoadWorkouts")
}

func (f *fakeStore) FirstCompletedSessionStart(context.Context, uuid.UUID) (*time.Time, error) {
	return f.firstSession, f.enter("FirstCompletedSessionStart")
}

func (f *fakeStore) ConsentedStatusPeriods(_ context.Context, _ uuid.UUID, from, to, version string) ([]model.StatusPeriod, error) {
	f.periodsArgs = append(f.periodsArgs, periodsCall{from, to, version})
	return f.periods, f.enter("ConsentedStatusPeriods")
}

func (f *fakeStore) StoredNights(_ context.Context, _ uuid.UUID, from, to string) ([]store.StoredNight, error) {
	f.nightsArgs = append(f.nightsArgs, [2]string{from, to})
	return f.nights, f.enter("StoredNights")
}

func (f *fakeStore) ScoreHistory(_ context.Context, _ uuid.UUID, end string, _ int) ([]store.History, error) {
	f.historyEnd = append(f.historyEnd, end)
	return f.history, f.enter("ScoreHistory")
}

func (f *fakeStore) ReadCoachBriefNutrition(_ context.Context, _ uuid.UUID, day string, _ time.Time, _ *time.Location,
	grant *model.Consent, pilot, diary, checkins bool, names func(string) bool) (store.CoachBriefNutrition, error) {
	call := nutritionCall{day: day, grant: grant, pilot: pilot, diary: diary, chk: checkins, namesStatusWasNil: names == nil}
	if names != nil {
		call.namesStatusAllowed = names(testVersion)
	}
	f.nutritionArgs = append(f.nutritionArgs, call)
	if err := f.enter("ReadCoachBriefNutrition"); err != nil {
		return store.CoachBriefNutrition{}, err
	}
	out := f.nutrition
	if v, ok := f.nutritionOn[day]; ok {
		out = v
	}
	if grant == nil {
		// Without a current grant the store reads profile presence only.
		return store.CoachBriefNutrition{HasGoal: out.HasGoal, HasProfile: out.HasProfile}, nil
	}
	out.Consented = true
	return out, nil
}

func (f *fakeStore) CoachDecision(_ context.Context, _ uuid.UUID, day string, grant *model.Consent) (*model.CoachDecision, error) {
	f.decisionDays = append(f.decisionDays, day)
	f.decisionGrants = append(f.decisionGrants, grant)
	return f.decision, f.enter("CoachDecision")
}

// fixedNow returns a clock that always answers t.
func fixedNow(t time.Time) func() time.Time { return func() time.Time { return t } }

func flagOn(key string) model.FeatureFlag {
	return model.FeatureFlag{Key: key, Enabled: true, RolloutPct: 100}
}
