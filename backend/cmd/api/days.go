package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const dayLayout = "2006-01-02"

// userOf is the authenticated caller's user row (loaded by the auth middleware).
func userOf(r *http.Request) model.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

// location is the caller's timezone; every day boundary the API uses is local to it.
func (h *handler) location(r *http.Request) (*time.Location, error) {
	return loadLocation(userOf(r).TZ)
}

// locations caches parsed timezones; there are only a few distinct ones.
var locations sync.Map

func loadLocation(name string) (*time.Location, error) {
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location), nil
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("user tz %q: %w", name, err)
	}
	locations.Store(name, l)
	return l, nil
}

// dateRange parses ?from=&to= (YYYY-MM-DD) with a default of the last 30 days.
func (h *handler) dateRange(r *http.Request) (string, string, error) {
	loc, err := h.location(r)
	if err != nil {
		return "", "", err
	}
	return dateRangeAt(r, time.Now().In(loc))
}

func dateRangeAt(r *http.Request, now time.Time) (string, string, error) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if to == "" {
		to = now.Format(dayLayout)
	}
	if from == "" {
		// 30 days ending today (API.md), stepped on the civil date: now − 29 days at the same wall clock can
		// land in a skipped hour and on the day before (D352).
		today, _ := time.Parse(dayLayout, now.Format(dayLayout))
		from = today.AddDate(0, 0, -29).Format(dayLayout)
	}
	for _, d := range []string{from, to} {
		if _, err := time.Parse(dayLayout, d); err != nil {
			return "", "", errBadDate
		}
	}
	if from > to {
		return "", "", errFromAfterTo
	}
	return from, to, nil
}

var (
	errBadDate     = errors.New("from/to must be YYYY-MM-DD")
	errFromAfterTo = errors.New("from must be <= to")
)

// writeRangeError maps a dateRange error to its status: 422 for an inverted
// range, 400 for a malformed date, 500 for anything else (the user lookup).
func writeRangeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errFromAfterTo):
		httpx.WriteError(w, 422, err.Error())
	case errors.Is(err, errBadDate):
		httpx.WriteError(w, 400, err.Error())
	default:
		httpx.Fail(w, r, err)
	}
}

func (h *handler) days(w http.ResponseWriter, r *http.Request) {
	ctx, user := r.Context(), userOf(r)
	loc, err := h.location(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	now := time.Now().In(loc)
	from, to, err := dateRangeAt(r, now)
	if err != nil {
		writeRangeError(w, r, err)
		return
	}
	rows, err := h.st.DailyScores(ctx, user.ID, from, to)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if rows == nil {
		rows = []model.DailyScore{}
	}
	if err := h.withScoringStates(ctx, user.ID, now, rows); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := h.withTrainingLoad(r, loc, rows); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := h.withFitnessTiles(r, loc, rows); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := h.withDayEnergy(ctx, user, from, to, now, rows); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, 200, rows)
}

// withTrainingLoad fills scored rows (oldest first, as DailyScores returns them)
// from one shared lookback: 27 days before the first row, or 28 while
// today.recommendation uses the load of the preceding day, through the last
// (docs/API.md → Training load; SCORING.md → Training load (Fitness); D308).
// The span follows the rows, not the request, so a wide ?from= reads no more
// than the scored days need. A fixed number of queries per request: the day
// values (with each row's hr_workouts), the flag, the workouts (with rating
// and stored trimp) and the first completed session.
//
// A workout's average-heart-rate load or rating is its fallback (D324), added
// only when no score row's trimp holds its curve: no row read lists it in
// hr_workouts, the workouts whose window that rollup integrated (scoring's
// HRCoveredWorkouts), and no row from before 0075 might hold it
// (scoring.HRCoverage).
// The day values are read through the day after the last row, so a workout
// across midnight sees the next date's list whatever the requested end
// (D321).
func (h *handler) withTrainingLoad(r *http.Request, loc *time.Location, rows []model.DailyScore) error {
	if len(rows) == 0 {
		return nil
	}
	ctx, user := r.Context(), userOf(r)
	todayOn, err := h.st.TodayRecommendationEnabled(ctx, user.ID)
	if err != nil {
		return err
	}
	ratingsOn, err := h.st.RecoveryEnabled(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("read training load rating flag: %w", err)
	}
	inputs, firstDay, firstSessionDay, err := h.trainingLoadInputs(ctx, user.ID, loc, rows[0].Day, rows[len(rows)-1].Day, todayOn, ratingsOn, scoring.StrainSex(user))
	if err != nil {
		return err
	}
	for i := range rows {
		load := scoring.TrainingLoadOn(rows[i].Day, inputs, firstSessionDay)
		rows[i].TrainingLoad = &load
	}
	if todayOn {
		return h.withTodayRecommendation(r, rows, firstDay, ratingsOn, inputs, firstSessionDay)
	}
	return nil
}

// trainingLoadInputs reads the Fitness evidence shared by the day and brief reads.
// includePrevious extends the lookback to compute a target from the preceding day's load.
func (h *handler) trainingLoadInputs(ctx context.Context, userID uuid.UUID, loc *time.Location, from, to string,
	includePrevious, ratingsOn bool, strainSex *string) (map[string]scoring.TrainingLoadDay, string, string, error) {
	// Stored days are valid dates. Step in UTC before turning the bounds into
	// local midnights, independent of the length of a local day.
	first, err := time.Parse(dayLayout, from)
	if err != nil {
		return nil, "", "", fmt.Errorf("training load first day: %w", err)
	}
	last, err := time.Parse(dayLayout, to)
	if err != nil {
		return nil, "", "", fmt.Errorf("training load last day: %w", err)
	}
	// Postgres has no year 0: the lookback of a row in year 1 starts at 0001-01-01.
	minDay := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	lookbackDays := 1 - scoring.TrainingLoadWindowDays
	if includePrevious {
		lookbackDays--
	}
	first = first.AddDate(0, 0, lookbackDays)
	if first.Before(minDay) {
		first = minDay
	}
	firstDay := first.Format(dayLayout)
	// The workout read is padded by a day on each side, so no timezone or DST
	// transition can cut off an edge date; the local date key decides below.
	start := time.Date(first.Year(), first.Month(), first.Day()-1, 0, 0, 0, 0, loc)
	end := time.Date(last.Year(), last.Month(), last.Day()+2, 0, 0, 0, 0, loc)
	// Through the day after the last row: its hr_workouts decides for a workout
	// of the last date that crosses midnight. Its load is not summed: the rows
	// below take only dates up to their own (TrainingLoadOn).
	stored, err := h.st.TrainingLoadDays(ctx, userID, firstDay, last.AddDate(0, 0, 1).Format(dayLayout))
	if err != nil {
		return nil, "", "", fmt.Errorf("read training load days: %w", err)
	}
	workouts, err := h.st.TrainingLoadWorkouts(ctx, userID, start, end)
	if err != nil {
		return nil, "", "", fmt.Errorf("read training load workouts: %w", err)
	}
	firstSession, err := h.st.FirstCompletedSessionStart(ctx, userID)
	if err != nil {
		return nil, "", "", fmt.Errorf("read first completed session: %w", err)
	}
	firstSessionDay := ""
	if firstSession != nil {
		firstSessionDay = firstSession.In(loc).Format(dayLayout)
	}
	inputs := make(map[string]scoring.TrainingLoadDay, len(stored))
	rolled := make([]scoring.HRCoverageDay, 0, len(stored))
	for _, d := range stored {
		if d.Day <= to {
			inputs[d.Day] = scoring.TrainingLoadDay{
				CardioTRIMP: d.TRIMP, HasHR: d.HRMin > 0, MuscularTRIMP: d.MuscularTRIMP,
			}
		}
		rolled = append(rolled, scoring.HRCoverageDay{Day: d.Day, TRIMP: d.TRIMP, Listed: d.HRListed, Workouts: d.HRWorkouts})
	}
	cov := scoring.NewHRCoverage(rolled)
	// The workouts whose load depends on their heart rate: the visible, non-Train
	// ones with an avg_hr (its stored load counts when no rollup integrated its
	// curve) and the rated ones without (the rating counts then). A Train
	// session's workout carries its load in the muscular part (its sets), so
	// neither adds cardio (D308).
	for _, workout := range workouts {
		if workout.SessionID != nil || workout.Source == model.SessionSource {
			continue
		}
		day := workout.Start.In(loc).Format(dayLayout)
		if day < firstDay || day > to {
			continue
		}
		rated := ratingsOn && workout.SessionRPE != nil && scoring.ValidWorkoutRPE(*workout.SessionRPE)
		if workout.AvgHR == nil && !rated {
			continue
		}
		// A workout counts on its local date whether or not the date has a score
		// row: a phone-only day is exactly the case the rating is for.
		input := inputs[day]
		if rated {
			input.HasRating = true
		}
		// No rollup integrated a curve for it: its load is the average-heart-rate
		// one scoring stored (null: not scored yet), or the rating's.
		if !cov.Covers(workout.Workout, loc) {
			switch {
			case workout.AvgHR != nil:
				if workout.TRIMP != nil {
					input.CardioTRIMP += *workout.TRIMP
				}
				input.HasHR = true
			case rated:
				input.RatedTRIMP += scoring.RatedWorkoutTRIMP(workout.End.Sub(workout.Start).Minutes(), *workout.SessionRPE, strainSex)
			}
		}
		inputs[day] = input
	}
	return inputs, firstDay, firstSessionDay, nil
}

// withFitnessTiles attaches the Fitness tiles to stored scores (oldest day first, D304, D311).
//
// VO₂ max and its 7-day change, recovery and active time are served only while the caller's current consent is to
// a policy version that covers them: model.NamesProfileBody, the list ingest's Fitness gate reads, whatever
// CONSENT_ENFORCE says. Otherwise the four are null and no VO₂ max or recovery sample is read. The 7-day change is
// also null unless day − 7 has a stored score, the one place the tiles are attached: without one the user was never
// shown a value for it. The stored days come from one extra read, ScoredDaysAfter over the span first − 7 to
// last − 7, so the query count stays fixed. active_min is served only from rows of scoring.ActiveMinModel or later:
// a rollback's older image leaves the column as a newer pass wrote it.
func (h *handler) withFitnessTiles(r *http.Request, loc *time.Location, rows []model.DailyScore) error {
	if len(rows) == 0 {
		return nil
	}
	u := userOf(r)
	h.applyHeartZone(u, rows)
	covered := u.Consent != nil && h.profilePolicy()(u.Consent.PolicyVersion)
	if !covered {
		for i := range rows {
			rows[i].VO2Max, rows[i].VO2MaxDelta7D, rows[i].HRRBpm, rows[i].ActiveMin = nil, nil, nil, nil
		}
		return nil
	}
	for i := range rows {
		if rows[i].ModelVersion == nil || !scoring.ModelAtLeast(*rows[i].ModelVersion, scoring.ActiveMinModel) {
			rows[i].ActiveMin = nil
		}
	}
	// Bounded reads (Codex round 3 on #271): PostgreSQL returns at most one number per local day the tiles need, the
	// newest plausible VO₂ max of each day in day − 36 … day of every row (the windows of the day and of day − 7) and
	// the mean of the plausible recovery readings of each row's day, rounded once in SQL. Both reads use the
	// same civil day bounds (D349, D352).
	var vo2Days, hrrDays []store.DayRange
	dates := make([]time.Time, len(rows))
	needed := map[time.Time]bool{}
	for i, row := range rows {
		d, err := time.Parse(dayLayout, row.Day)
		if err != nil {
			return err
		}
		dates[i] = d
		hrrDays = append(hrrDays, store.DayRange{From: dayStartOffset(d, 0, loc), To: dayStartOffset(d, 1, loc)})
		for back := 36; back >= 0; back-- {
			key := d.AddDate(0, 0, -back)
			if !needed[key] {
				needed[key] = true
				vo2Days = append(vo2Days, store.DayRange{From: dayStartOffset(key, 0, loc), To: dayStartOffset(key, 1, loc)})
			}
		}
	}
	// The tile reads are optional (Codex round 4 on #271, D311): one shared deadline for the three, like net energy's
	// (optionalReadTimeout), so a slow scan of a dense history holds a pooled connection two seconds at most and never
	// fails the route. On a timeout or an error the response carries VO₂ max, its 7-day change and recovery as null,
	// with one fixed warn line (the error could carry database values). active_min comes from the stored row, not
	// from these reads, and stays.
	ctx, cancel := context.WithTimeout(r.Context(), optionalReadTimeout)
	defer cancel()
	vo2, hrr, scored, err := h.fitnessTileReads(ctx, u.ID, vo2Days, hrrDays, dates[0], dates[len(dates)-1])
	if err != nil {
		reason := "read_error"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = "deadline"
		}
		h.log.WarnContext(r.Context(), "fitness tiles unavailable", "reason", reason)
		for i := range rows {
			rows[i].VO2Max, rows[i].VO2MaxDelta7D, rows[i].HRRBpm = nil, nil, nil
		}
		return nil
	}

	// The sample reader orders by start. Search just the relevant days' readings
	// for each score, even when the request spans years.
	between := func(readings []model.Sample, from, to time.Time) []model.Sample {
		byStart := func(s model.Sample, t time.Time) int { return s.Start.Compare(t) }
		i, _ := slices.BinarySearchFunc(readings, from, byStart)
		j, _ := slices.BinarySearchFunc(readings, to, byStart)
		return readings[i:j]
	}
	for i := range rows {
		row, d := &rows[i], dates[i]
		bounds := hrrDays[i]
		weekAgoScored := scored[d.AddDate(0, 0, -7).Format(dayLayout)]
		row.VO2Max, row.VO2MaxDelta7D = scoring.VO2MaxOn(row.Day, loc, between(vo2, dayStartOffset(d, -36, loc), bounds.To), weekAgoScored)
		row.HRRBpm = meanAtDayStart(hrr, bounds.From)
	}
	return nil
}

// dayStartOffset resolves a civil date after applying the offset to its day.
func dayStartOffset(day time.Time, offset int, loc *time.Location) time.Time {
	return scoring.DayStartIn(day.Year(), day.Month(), day.Day()+offset, loc)
}

// meanAtDayStart finds the day’s rounded SQL mean in the ordered rows.
func meanAtDayStart(means []model.Sample, start time.Time) *float64 {
	i, ok := slices.BinarySearchFunc(means, start, func(s model.Sample, t time.Time) int { return s.Start.Compare(t) })
	if !ok {
		return nil
	}
	return &means[i].Value
}

// fitnessTileReads are withFitnessTiles' three reads under ctx: the newest plausible VO₂ max of each of vo2Days, the
// mean plausible recovery of each of hrrDays (the plausible ranges are scoring's, applied in SQL), and the stored
// scores in first − 7 … last − 7, the days the 7-day change may compare with.
func (h *handler) fitnessTileReads(ctx context.Context, userID uuid.UUID, vo2Days, hrrDays []store.DayRange, first, last time.Time) (vo2, hrr []model.Sample, scored map[string]bool, err error) {
	vo2Lo, vo2Hi := scoring.VO2MaxBounds()
	if vo2, err = h.st.LatestSamplePerDay(ctx, userID, model.SampleVO2Max, vo2Days, vo2Lo, vo2Hi); err != nil {
		return nil, nil, nil, err
	}
	hrrLo, hrrHi := scoring.HRRBounds()
	if hrr, err = h.st.MeanSamplePerDay(ctx, userID, model.SampleHeartRateRecovery, hrrDays, hrrLo, hrrHi); err != nil {
		return nil, nil, nil, err
	}
	// At most one stored score per day.
	span := int(last.Sub(first).Hours()/24) + 2
	stored, err := h.st.ScoredDaysAfter(ctx, userID, first.AddDate(0, 0, -8).Format(dayLayout), last.AddDate(0, 0, -7).Format(dayLayout), span)
	if err != nil {
		return nil, nil, nil, err
	}
	scored = make(map[string]bool, len(stored))
	for _, day := range stored {
		scored[day] = true
	}
	return vo2, hrr, scored, nil
}

// day is the Today / Sleep "Day" / Strain view: the score, last night in
// detail with its stage timeline, the day's heart-rate load and its workouts.
func (h *handler) day(w http.ResponseWriter, r *http.Request) {
	ctx, user := r.Context(), userOf(r)
	day := r.PathValue("day")
	loc, err := h.location(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	now := time.Now().In(loc)
	start, end, err := scoring.DayBoundsIn(day, loc)
	if err != nil {
		httpx.WriteError(w, 400, "day must be YYYY-MM-DD")
		return
	}
	scores, err := h.st.DailyScores(ctx, user.ID, day, day)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	nights, err := h.st.SleepNights(ctx, user.ID, day, day)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	workouts, err := h.st.RatedWorkoutsBetween(ctx, user.ID, start, end)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if workouts == nil {
		workouts = []model.Workout{}
	}
	out := model.DayDetail{Workouts: workouts,
		Score: model.DailyScore{Day: day, State: model.StateCalibrating, Details: map[string]any{}}}
	if len(scores) > 0 {
		if err := h.withTrainingLoad(r, loc, scores); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if err := h.withFitnessTiles(r, loc, scores); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		out.Score = scores[0]
		load, err := h.st.DayLoadOf(ctx, user.ID, day)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		out.Strain = scoring.DayStrainFrom(load)
		if out.Strain != nil {
			// The sessions behind the stored muscular load: the scoring engine's legacy day (from midnight as
			// time.ParseInLocation answers it), as for the hypnogram below, not the civil day (D352).
			d, _ := time.ParseInLocation(dayLayout, day, loc)
			sessions, err := h.st.SessionSummaries(ctx, user.ID, d, d.AddDate(0, 0, 1), model.SessionCompleted, true)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			scoring.DayStrainSessions(out.Strain, sessions)
		}
	}
	if len(nights) > 0 {
		if s, ok := scoring.NightSummary(nights[0]); ok {
			// Keep the scoring engine’s legacy midnight so the hypnogram matches the stored night.
			d, _ := time.ParseInLocation(dayLayout, day, loc)
			from, to := scoring.DaySleepWindow(d)
			segs, err := h.st.SleepEndingBetween(ctx, user.ID, from, to)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			night, _ := scoring.SplitDay(segs, d)
			out.Sleep = &model.SleepDetail{SleepSummary: s, Need: scoring.NeedOf(out.Score), Segments: scoring.Hypnogram(night)}
		}
	}
	// Muscle freshness (D309): today at the request time, any other day at its end.
	at := end
	if clock := h.coachingNow(); day == clock.In(loc).Format(dayLayout) {
		at = clock
	}
	hist, err := h.st.MuscleHistory(ctx, user.ID, at.Add(-scoring.FreshnessLookback), at.Add(-scoring.FreshnessWindow), at)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if hist.HasCompletedSession {
		out.Muscles = scoring.MuscleFreshnessAt(hist.Sets, hist.Last, at)
	}
	states := []model.DailyScore{out.Score}
	if err := h.withScoringStates(ctx, user.ID, now, states); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out.Score.ScoringState = states[0].ScoringState
	if len(scores) > 0 {
		// Net energy last: its diary read runs after every required read of the route (D310).
		energy := []model.DailyScore{out.Score}
		if err := h.withDayEnergy(ctx, user, day, day, now, energy); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		out.Score.Energy = energy[0].Energy
	}
	httpx.WriteJSON(w, 200, out)
}

// sleepPlan is the Sleep Planner: bedtimes for a wake time, from tonight's need.
func (h *handler) sleepPlan(w http.ResponseWriter, r *http.Request) {
	loc, err := h.location(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	now := time.Now().In(loc)
	wake, err := scoring.NextWake(r.URL.Query().Get("wake"), now)
	if err != nil {
		httpx.WriteError(w, 422, err.Error())
		return
	}
	today := now.Format(dayLayout)
	tomorrow := sleepPlanHistoryEnd(now)
	hist, err := h.st.ScoreHistory(r.Context(), userOf(r).ID, tomorrow, 7)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, 200, scoring.TonightPlan(userOf(r).SleepBaseMin, today, hist, wake))
}

func sleepPlanHistoryEnd(now time.Time) string {
	return todayIn(now, now.Location()).AddDate(0, 0, 1).Format(dayLayout)
}

// sleepRanges are the Sleep screen's Week / Month tabs, in days ending at `to`.
var sleepRanges = map[string]int{"week": 7, "month": 30}

func (h *handler) sleepRange(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "week"
	}
	n, ok := sleepRanges[rng]
	if !ok {
		httpx.WriteError(w, 422, "range must be week or month")
		return
	}
	loc, err := h.location(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	to, err := endDay(r, loc)
	if err != nil {
		httpx.WriteError(w, 400, err.Error())
		return
	}
	from := to.AddDate(0, 0, -(n - 1)).Format(dayLayout)
	nights, err := h.st.SleepNights(r.Context(), userOf(r).ID, from, to.Format(dayLayout))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, 200, scoring.SleepRangeSummary(rng, from, to.Format(dayLayout), nights))
}

// endDay parses the optional ?to=YYYY-MM-DD that anchors a range, default
// today; the result is a civil date in UTC.
func endDay(r *http.Request, loc *time.Location) (time.Time, error) {
	v := r.URL.Query().Get("to")
	if v == "" {
		return todayIn(time.Now(), loc), nil
	}
	t, err := time.Parse(dayLayout, v)
	if err != nil {
		return t, fmt.Errorf("to must be YYYY-MM-DD")
	}
	return t, nil
}

// applyHeartZone serves the two detail keys and their typed fields on both day routes. It requires a current
// consent naming RYFT Age (D336) and a model with reliable zone keys (D339). A missing or invalid whole number
// yields an absent key and a null typed field.
func (h *handler) applyHeartZone(u model.User, rows []model.DailyScore) {
	covered := u.Consent != nil && h.agePolicy()(u.Consent.PolicyVersion)
	for i := range rows {
		row := &rows[i]
		row.HeartZoneMinutes, row.HRMinutesAwake = nil, nil
		if covered && row.ModelVersion != nil && scoring.ModelAtLeast(*row.ModelVersion, scoring.HeartZoneModel) {
			row.HeartZoneMinutes = wholeMinutes(row.Details["heart_zone_minutes"])
			row.HRMinutesAwake = wholeMinutes(row.Details["hr_minutes_awake"])
		}
		if row.HeartZoneMinutes == nil {
			delete(row.Details, "heart_zone_minutes")
		}
		if row.HRMinutesAwake == nil {
			delete(row.Details, "hr_minutes_awake")
		}
	}
}

// wholeMinutes reads a details number back as the whole minutes it was stored as; nil for anything else.
func wholeMinutes(v any) *int {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || f < 0 || f > math.MaxInt32 {
		return nil
	}
	n := int(f)
	return &n
}
