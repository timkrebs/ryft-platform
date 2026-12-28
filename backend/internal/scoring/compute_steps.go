package scoring

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The steps of computeDay, in its order. The Engine methods among them read
// and write the store; the functions take what those loaded and return values
// (compute_steps_test.go pins each, compute_steps_engine_test.go the stored
// result).

// dayScore is a day as its steps leave it, for the row (scoreRow).
type dayScore struct {
	day                      string
	loc                      *time.Location
	night                    overnight
	base                     baselineSet
	sleep                    sleepScores
	rec                      RecoveryResult
	strain                   strainDay
	steps, kcal, restingKcal *int
	// activeGrant is the consent strain.active was computed under (activeGrant); nil: not computed.
	activeGrant *model.Consent
	// heartZoneGrant is the consent the two D334 keys were computed under (heartZoneGrants: it names RYFT Age and the
	// birth year passes model.RyftAgeAdult for the day); nil: not computed, the keys are absent.
	heartZoneGrant *model.Consent
	heartZoneKeep  *model.Consent // outside the computation window
	admissionGrant *model.Consent // health-processing grant required by enforced admission
	strainSexGrant *model.Consent // the grant for sex-specific Banister coefficients; nil for midpoint
	// restingGrant is the consent restingKcal was computed under (restingGrant); nil: not computed.
	restingGrant *model.Consent
}

// admitted loads the user and refuses one without consent (ErrNoConsent,
// D78). In warn mode the day is scored and the refusal it would have been is
// counted (D87).
func (e *Engine) admitted(ctx context.Context, userID uuid.UUID) (model.User, *time.Location, error) {
	user, loc, err := e.st.GetUser(ctx, userID)
	if err != nil {
		return user, nil, err
	}
	if !e.Admits(user) {
		return user, nil, ErrNoConsent
	}
	if user.Consent == nil && e.consent == config.ModeWarn {
		metrics.GateRefusals.WithLabelValues(model.CodeConsentRequired, string(config.ModeWarn), "scoring").Inc()
	}
	return user, loc, nil
}

// localDay runs from the start of d through the start of the next local date.
// Those starts can be 23 or 25 hours apart at a DST transition (D22).
func localDay(d time.Time) (start, end time.Time) {
	return d, scoringDayOffset(d, 1)
}

// scoringDayOffset finds the start of the neighbouring local calendar day.
func scoringDayOffset(d time.Time, days int) time.Time {
	return DayStartIn(d.Year(), d.Month(), d.Day()+days, d.Location())
}

// overnight is what loadNight read for a day: its night from one source
// (SplitDay), the nap credits of the day and the day before, and the
// overnight signals (one source per signal, D342).
type overnight struct {
	sleep                SleepTotals
	sleepSource          *string
	napMin, napYesterday int
	hrv, resp, spo2, rhr *float64
	rhrCarried           bool
}

// hasNight: the day has a night of data from the user's device (HasNight).
func (n overnight) hasNight() bool { return HasNight(n.sleep, n.hrv, n.resp) }

// NightHRVType is the one sample type the night's HRV (hrv_ms, the HRV baseline, Recovery's HRV input) is read
// from. Only SDNN until D468 step 4 brings RMSSD in per metric (D257): a hrv_rmssd sample (a direct connection's)
// is stored and moves no score. TestGarminRMSSDDoesNotMoveRecoveryWhileSDNNPath pins it.
const NightHRVType = model.SampleHRVSDNN

// OvernightSpan is the sleep loadNight reads for the day that starts at d: the segments ending from the start of
// yesterday's sleep window to the end of today's. Yesterday's naps lower last night's need (D66), so both days'.
func OvernightSpan(d time.Time) (from, to time.Time) {
	from, _ = DaySleepWindow(scoringDayOffset(d, -1))
	_, to = DaySleepWindow(d)
	return from, to
}

// OvernightOf is loadNight's window for the overnight signals of the day that starts at d and the night's source
// (nil without a night), from the segments OvernightSpan(d) holds, in start order. The garmin-replay inventory
// reads a day's signals through it and OvernightSource, the same path as the stored score.
func OvernightOf(segs []model.SleepSegment, d time.Time) (from, to time.Time, sleepSource *string) {
	n := splitSleep(segs, d)
	from, to = overnightWindow(n.sleep, d)
	return from, to, n.sleepSource
}

// loadNight reads the sleep ending in yesterday's and today's sleep windows,
// the HRV, respiratory rate and SpO2 around the night (overnightWindow), and
// the day's last resting HR or its carry from yesterday.
func (e *Engine) loadNight(ctx context.Context, userID uuid.UUID, d time.Time) (overnight, error) {
	from, to := OvernightSpan(d)
	segs, err := e.st.SleepEndingBetween(ctx, userID, from, to)
	if err != nil {
		return overnight{}, err
	}
	n := splitSleep(segs, d)
	from, to = overnightWindow(n.sleep, d)
	n.hrv = e.mean(ctx, userID, NightHRVType, from, to, n.sleepSource)
	n.resp = e.mean(ctx, userID, model.SampleRespiratoryRate, from, to, n.sleepSource)
	n.spo2 = e.mean(ctx, userID, model.SampleSpO2, from, to, n.sleepSource)
	n.rhr, n.rhrCarried = e.restingHR(ctx, userID, d)
	return n, nil
}

// restingHR is the last positive resting HR of the day that starts at d, else of the
// day before. It reports whether the value came from the day before.
func (e *Engine) restingHR(ctx context.Context, userID uuid.UUID, d time.Time) (rhr *float64, carried bool) {
	dayStart, dayEnd := localDay(d)
	if rhr := e.latestRestingHR(ctx, userID, dayStart, dayEnd); rhr != nil {
		return rhr, false
	}
	// A watch writes the resting HR later in the day (SCORING.md →
	// Calibrating and its reason), so a morning score takes yesterday's
	// last. Yesterday by the calendar, which is 23 or 25 h around DST.
	rhr = e.latestRestingHR(ctx, userID, scoringDayOffset(dayStart, -1), dayStart)
	return rhr, rhr != nil
}

// splitSleep is the night of the day that starts at d and its nap credit, and
// yesterday's nap credit, from both days' segments (SplitDay).
func splitSleep(segs []model.SleepSegment, d time.Time) overnight {
	nightSegs, napMin := SplitDay(segs, d)
	_, napYesterday := SplitDay(segs, scoringDayOffset(d, -1))
	n := overnight{sleep: SummarizeSleep(nightSegs), napMin: napMin, napYesterday: napYesterday}
	if len(nightSegs) > 0 {
		source := nightSegs[0].Source
		n.sleepSource = &source
	}
	return n
}

// overnightWindow is where the overnight signals are averaged: the night as
// slept, from an hour before it to two hours after, not the whole night window
// (20:00 to 13:00), which also holds the evening before a late night. Without
// a sleep, the night window.
func overnightWindow(sleep SleepTotals, d time.Time) (from, to time.Time) {
	if sleep.Start.IsZero() {
		return NightWindow(d)
	}
	return sleep.Start.Add(-1 * time.Hour), sleep.End.Add(2 * time.Hour)
}

// baselineSet is what the stored days before a day contribute.
type baselineSet struct {
	lnHRV, rhrs                  []float64 // the values behind the baselines
	lnHRVBase, rhrBase, respBase Baseline
	yesterdayStrain              float64
	window                       int       // the days with any data: calibrating_reason's W
	bedtimes                     []Bedtime // the consistency week, this night first
}

// baselines draws the personal baselines from hist (ScoreHistory: the stored
// rows in the 30 calendar days before d, newest first), with yesterday's strain
// and the bedtimes of the last 7 nights; sleep is the day's own night.
func baselines(hist []store.History, sleep SleepTotals, d time.Time) baselineSet {
	var b baselineSet
	var resps []float64
	yesterday := scoringDayOffset(d, -1).Format(dayLayout)
	// Consistency: the last 7 nights, this one included.
	firstNight := scoringDayOffset(d, -(consistencyDays - 1)).Format(dayLayout)
	if sleep.AsleepMin > 0 {
		b.bedtimes = append(b.bedtimes, Bedtime{Bed: sleep.Start, Wake: sleep.End})
	}
	for _, h := range hist {
		if h.Day >= firstNight && h.SleepStart != nil && h.SleepEnd != nil {
			b.bedtimes = append(b.bedtimes, Bedtime{Bed: *h.SleepStart, Wake: *h.SleepEnd})
		}
		if h.HRV != nil && *h.HRV > 0 {
			b.lnHRV = append(b.lnHRV, math.Log(*h.HRV))
		}
		// A resting HR carried from the day before (details.rhr_carried) is that
		// day's again: it is shown, but it is not a second night of the baseline
		// (D434). HasData leaves it out of the window likewise.
		if h.RHR != nil && *h.RHR > 0 && !h.RHRCarried {
			b.rhrs = append(b.rhrs, *h.RHR)
		}
		if h.RespRate != nil && *h.RespRate > 0 {
			resps = append(resps, *h.RespRate)
		}
		if h.Day == yesterday && h.Strain != nil {
			b.yesterdayStrain = *h.Strain
		}
		if h.HasData {
			b.window++
		}
	}
	b.lnHRVBase, b.rhrBase = NewBaseline(b.lnHRV, fallbackSDlnHRV), NewBaseline(b.rhrs, fallbackSDRHR)
	b.respBase = NewBaseline(resps, fallbackSDResp)
	return b
}

// sleepScores is the night's need, and how the night measured up to it.
type sleepScores struct {
	need                              NeedParts
	debt                              int
	performance, quality, consistency *int
}

// sleepNeed is the night's need term by term (SCORING.md → Sleep) and, for a
// night with sleep, its performance against that need and its quality; the
// consistency needs 5 of the last 7 nights (SleepConsistency).
func sleepNeed(baseMin int, hist []store.History, b baselineSet, n overnight, day time.Time) sleepScores {
	s := sleepScores{debt: SleepDebtFrom(day.Format(dayLayout), hist)}
	s.need = SleepNeedParts(baseMin, b.yesterdayStrain, s.debt, n.napYesterday)
	if n.sleep.AsleepMin > 0 {
		p := SleepPerformance(n.sleep.AsleepMin, s.need.Total())
		q, _ := NightQuality(n.sleep.AsleepMin, InBedMinutes(n.sleep), n.sleep.DeepMin, n.sleep.REMMin, n.sleep.HasStages, p)
		s.performance, s.quality = &p, &q
	}
	if c, ok := SleepConsistency(b.bedtimes, day.Location()); ok {
		s.consistency = &c
	}
	return s
}

// measuredSleepPerformance is the sleep input shared by Recovery and Readiness (D340).
func measuredSleepPerformance(sleep SleepTotals, performance *int) *int {
	if sleep.InBedOnly {
		return nil
	}
	return performance
}

// recoveryOf scores the night's signals against their baselines (Recovery).
// A day without a night (HasNight) has no recovery, so no readiness either:
// Score 0, no components, whatever resting HR the day has (D434). Calibrating
// still follows the baselines, as it does for any day.
func recoveryOf(n overnight, b baselineSet, sleepPerf *int) RecoveryResult {
	if !n.hasNight() {
		return Recovery(RecoveryInputs{LnHRVBase: b.lnHRVBase, RHRBase: b.rhrBase, RespBase: b.respBase})
	}
	return Recovery(RecoveryInputs{
		HRVms: n.hrv, RHR: n.rhr, RespRate: n.resp,
		LnHRVBase:        b.lnHRVBase,
		RHRBase:          b.rhrBase,
		RespBase:         b.respBase,
		SleepPerformance: measuredSleepPerformance(n.sleep, sleepPerf),
	})
}

// strainRHR is the resting HR the day's heart-rate reserve starts from: the
// day's (loadNight's, so possibly yesterday's), else the baseline's mean, else
// 60, so a day without any resting HR still has a strain.
func strainRHR(rhr *float64, b baselineSet) float64 {
	switch {
	case rhr != nil:
		return *rhr
	case len(b.rhrs) > 0:
		return b.rhrBase.Mean
	}
	return 60.0
}

// strainRHROn is the resting HR computeDay's strain step starts from on the
// day that starts at d (day, YYYY-MM-DD): strainRHR of loadNight's resting HR
// and the baselines of the stored days before it (the resting-HR part of
// baselines reads no sleep). For a workout of that day stored again from the
// next one (crossingLoads).
func (e *Engine) strainRHROn(ctx context.Context, userID uuid.UUID, day string, d time.Time) (float64, error) {
	if rhr, _ := e.restingHR(ctx, userID, d); rhr != nil {
		return *rhr, nil
	}
	hist, err := e.st.ScoreHistory(ctx, userID, day, baselineDays)
	if err != nil {
		return 0, err
	}
	return strainRHR(nil, baselines(hist, SleepTotals{}, d)), nil
}

// strainDay is the day's load: its heart rate, its strength sessions, and its
// workouts with the cross-source duplicates among them.
type strainDay struct {
	hr                 StrainResult
	active             *int
	heartZone, hrAwake int
	hasHeartRate       bool
	dups               map[uuid.UUID]uuid.UUID // the day's hidden duplicate → primary
	strength           strengthDay
	workouts           []model.Workout // hidden duplicates included
	// hrWorkouts are the workouts, of this date or reaching into it from the day
	// before, whose window hr's curve covers (HRCoveredWorkouts, D321).
	hrWorkouts   []uuid.UUID
	workoutLoads []store.WorkoutLoad
}

// strain scores the day's heart rate, decides its cross-source duplicates,
// scores its strength sessions and computes every workout's load, in that order.
// Active time only when granted (p.activeGrant != nil): otherwise it stays nil. The heart-zone minutes and
// hr_minutes_awake (D334) only under p.heartZoneGrant, from the same points, rhr and maxHR as Strain.
func (e *Engine) strain(ctx context.Context, userID uuid.UUID, day string, d time.Time, rhr, maxHR float64, sex *string, p *dayScore) (strainDay, error) {
	var out strainDay
	dayStart, dayEnd := localDay(d)
	hrSamples, err := e.st.SamplesBetween(ctx, userID, model.SampleHeartRate, dayStart, dayEnd)
	if err != nil {
		return out, err
	}
	hr := collapseHeartRate(DedupSources(hrSamples))
	points := hrPoints(hr)
	out.hr = Strain(points, rhr, maxHR, sex)

	// Cross-source duplicates before the sessions: a session attaches to a
	// workout the user sees, so the hiding must be decided first (D147, D60;
	// TestEngineAttachesSessionsToTheVisibleWorkout and the golden files fail
	// the other order). Day strain above is unaffected (de-duplicated heart rate).
	if out.dups, err = e.workoutDuplicates(ctx, userID, day, dayStart, dayEnd); err != nil {
		return out, fmt.Errorf("workout duplicates: %w", err)
	}
	// Strength sessions next: they may create the workouts the loop below scores.
	if out.strength, err = e.strength(ctx, userID, dayStart, dayEnd, p.admissionGrant); err != nil {
		return out, fmt.Errorf("strength: %w", err)
	}
	// Every workout of the day, hidden duplicates included: each keeps a load
	// from its own window (GET /v1/workouts/{id} still answers for a hidden one).
	if out.workouts, err = e.st.WorkoutsBetween(ctx, userID, dayStart, dayEnd); err != nil {
		return out, err
	}
	if p.activeGrant != nil || p.heartZoneGrant != nil {
		workouts, err := e.visibleOverlappingWorkouts(ctx, userID, out, dayStart)
		if err != nil {
			return out, err
		}
		if p.activeGrant != nil {
			var windows [][2]time.Time
			for _, w := range workouts {
				windows = append(windows, [2]time.Time{w.Start, w.End})
			}
			out.active = ActiveMinutes(points, rhr, maxHR, windows, dayStart, dayEnd)
		}
		if p.heartZoneGrant != nil {
			out.heartZone, out.hrAwake, out.hasHeartRate = heartZoneMinutes(points, workouts, rhr, maxHR, dayStart, dayEnd, p.night.sleep)
		}
	}
	// Which workouts the curve above covers, from the same de-duplicated samples
	// Strain integrated: this date's, and the day before's that reach past
	// midnight (a 23:20–00:40 run's minutes after midnight are in this row's
	// trimp). The lookback is for this list and crossingLoads only (D321):
	// out.workouts, the details' count and the sessions stay this date's.
	before, err := e.st.WorkoutsBetween(ctx, userID, scoringDayOffset(dayStart, -1), dayStart)
	if err != nil {
		return out, err
	}
	out.hrWorkouts = HRCoveredWorkouts(hr, append(before, out.workouts...))
	if out.workoutLoads, err = e.workoutLoads(ctx, userID, out.workouts, rhr, maxHR, sex); err != nil {
		return out, err
	}
	crossing, err := e.crossingLoads(ctx, userID, day, d, before, maxHR, sex)
	out.workoutLoads = append(out.workoutLoads, crossing...)
	return out, err
}

// crossingLoads recomputes the load of the day before's workouts whose
// window reaches past this date's midnight (WorkoutWindowEnd after it). A
// sample added or deleted after midnight rescores this date only (ingest
// touches a sample's own date), and the training load's fallback adds a
// workout's stored trimp when no row lists it (D321): without this, a
// 23:50/00:10 pair whose 00:10 sample is deleted kept the two-sample curve as
// its stored load instead of the average heart rate's. Each workout keeps the
// resting HR of its own start date (strainRHROn), so the number is the one
// that date's rollup stores, whichever of the two is scored last.
func (e *Engine) crossingLoads(ctx context.Context, userID uuid.UUID, day string, d time.Time, before []model.Workout, maxHR float64, sex *string) ([]store.WorkoutLoad, error) {
	dayStart, _ := localDay(d)
	var crossing []model.Workout
	for _, w := range before {
		if WorkoutWindowEnd(w).After(dayStart) {
			crossing = append(crossing, w)
		}
	}
	if len(crossing) == 0 {
		return nil, nil
	}
	rhr, err := e.strainRHROn(ctx, userID, addDays(day, -1), scoringDayOffset(d, -1))
	if err != nil {
		return nil, err
	}
	return e.workoutLoads(ctx, userID, crossing, rhr, maxHR, sex)
}

// workoutLoads prepares the loads to be written in the daily score transaction.
func (e *Engine) workoutLoads(ctx context.Context, userID uuid.UUID, workouts []model.Workout, rhr, maxHR float64, sex *string) ([]store.WorkoutLoad, error) {
	var loads []store.WorkoutLoad
	for _, w := range workouts {
		// Each workout loads its own window rather than filtering the day's
		// samples (D22): a 23:20–00:40 run must count its minutes after midnight too,
		// and match the curve GET /v1/workouts/{id} draws (same whole-hour
		// window, same source per hour).
		from, to := SampleWindow(w.Start, WorkoutWindowEnd(w))
		around, err := e.st.SamplesBetween(ctx, userID, model.SampleHeartRate, from, to)
		if err != nil {
			return nil, err
		}
		load, measured := workoutLoadMeasured(w, around, rhr, maxHR, sex)
		loads = append(loads, store.WorkoutLoad{ID: w.ID, Strain: strainOf(load, w), TRIMP: load.TRIMP,
			Zones: load.ZoneMinutes, Measured: measured || loadFromSession(w)})
	}
	return loads, nil
}

// workoutLoad is a workout's load from the heart-rate samples around it (cut
// to its window, WorkoutSamples). Without a usable interval inside it there is no
// curve to integrate, so the load comes from the workout's average heart rate
// over its whole duration (D9); without either it is zero.
func workoutLoad(w model.Workout, around []model.Sample, rhr, maxHR float64, sex *string) StrainResult {
	load, _ := workoutLoadMeasured(w, around, rhr, maxHR, sex)
	return load
}

// workoutLoadMeasured is workoutLoad with its provenance: measured is true when the load came from heart rate, a
// sampled interval or the workout's average (a positive one: a stored 0 bpm is no measurement), and false for the
// zero of a workout with neither. A measured load can be 0 (a walk below the heart-rate-reserve floor); coaching
// reads that apart from a missing one (workouts.strain_measured, D375).
func workoutLoadMeasured(w model.Workout, around []model.Sample, rhr, maxHR float64, sex *string) (load StrainResult, measured bool) {
	inWindow := hrPoints(WorkoutSamples(w, around))
	switch {
	case hasHeartRateInterval(inWindow):
		return Strain(inWindow, rhr, maxHR, sex), true
	case w.AvgHR != nil:
		return LoadFromAverage(*w.AvgHR, rhr, maxHR, w.End.Sub(w.Start), sex), *w.AvgHR > 0
	}
	return StrainResult{}, false
}

// loadFromSession says the stored strain also carries an attached Train session's muscular load (strainOf), which is
// a measurement whatever the heart rate says.
func loadFromSession(w model.Workout) bool { return w.MuscularLoad != nil && *w.MuscularLoad > 0 }

// activity sums the day's steps and active and basal energy over the local calendar day
// with one source per hour (DayTotal), so a phone and a watch that both count
// are not counted twice (SCORING.md → Steps and active energy); nil without
// samples, not 0, so "no data" stays apart from a day without steps.
//
// The resting total is read only when restingGranted: basal energy is scored under a consent whose policy version
// names it (restingGrant), not because a sample happens to be stored (D310).
func (e *Engine) activity(ctx context.Context, userID uuid.UUID, d time.Time, restingGranted bool) (steps, kcal, restingKcal *int, err error) {
	dayStart, dayEnd := localDay(d)
	if steps, err = e.dayTotal(ctx, userID, model.SampleSteps, dayStart, dayEnd); err != nil {
		return nil, nil, nil, err
	}
	if kcal, err = e.dayTotal(ctx, userID, model.SampleActiveEnergy, dayStart, dayEnd); err != nil {
		return nil, nil, nil, err
	}
	if restingGranted {
		if restingKcal, err = e.restingTotal(ctx, userID, dayStart, dayEnd); err != nil {
			return nil, nil, nil, err
		}
	}
	return steps, kcal, restingKcal, nil
}

// restingGrant is the consent the day's measured resting total may be scored under: the user's current one when its
// policy version names basal energy (model.NamesProfileBody, the list ingest's Fitness gate reads), else nil. It
// does not depend on CONSENT_ENFORCE: a missing or older consent scores no resting energy in any mode (D310).
func restingGrant(u model.User) *model.Consent {
	if u.Consent == nil || !model.NamesProfileBody(u.Consent.PolicyVersion) {
		return nil
	}
	return u.Consent
}

// restingTotal is the day's basal_energy total in kcal with DayTotal's one source per hour; nil when there is
// none or it is implausible (PlausibleRestingKcal). Samples in another unit than kcal are left out before
// the sources are compared, so a kJ source cannot win an hour from a kcal one (ingest drops them too, D310).
func (e *Engine) restingTotal(ctx context.Context, userID uuid.UUID, from, to time.Time) (*int, error) {
	xs, err := e.st.SamplesBetween(ctx, userID, model.SampleBasalEnergy, from, to)
	if err != nil {
		return nil, err
	}
	xs = slices.DeleteFunc(xs, func(x model.Sample) bool { return x.Unit != "kcal" })
	if len(xs) == 0 {
		return nil, nil
	}
	n := DayTotal(xs)
	return PlausibleRestingKcal(&n), nil
}

// readinessOf is the Today headline, its penalty for yesterday's strain and
// the state it shows. It needs a recovery score; without a night of sleep it
// falls back to recovery alone (the sleep weight renormalises away, as in
// Recovery).
func readinessOf(rec RecoveryResult, sleepPerf *int, yesterdayStrain float64) (readiness *int, penalty int, state string) {
	if rec.Score > 0 {
		sp := rec.Score
		if sleepPerf != nil {
			sp = *sleepPerf
		}
		r := Readiness(rec.Score, sp, yesterdayStrain)
		readiness, penalty = &r, ReadinessPenalty(rec.Score, yesterdayStrain)
	}
	return readiness, penalty, ReadinessState(readiness, rec.Calibrating)
}

// strainScore is the day's strain and the load stored with it; nil without
// heart-rate minutes or a strength session.
func strainScore(hr StrainResult, strength strengthDay) (*float64, store.DayLoad) {
	var score *float64
	var load store.DayLoad
	if hr.Minutes > 0 {
		score = &hr.Score
		trimp, hrMin := hr.TRIMP, int(math.Round(hr.Minutes))
		load = store.DayLoad{TRIMP: &trimp, HRMin: &hrMin, ZoneMinutes: hr.ZoneMinutes[:]}
	}
	// Muscular load joins the heart-rate TRIMP before the compression, so a day
	// with only a logged session has a strain too (SCORING.md → Strength).
	if strength.TRIMP > 0 {
		s, m := StrainFromTRIMP(hr.TRIMP+strength.TRIMP), strength.TRIMP
		score, load.MuscularTRIMP = &s, &m
	}
	return score, load
}

// dayDetails is the row's details. The keys the app reads are frozen (D20);
// its baseline_days counts the HRV nights only, the typed column both signals.
func dayDetails(p dayScore, penalty int) map[string]any {
	sleep, hr, strength := p.night.sleep, p.strain.hr, p.strain.strength
	details := map[string]any{
		"recovery":          p.rec.Components,
		"trimp":             math.Round(hr.TRIMP),
		"hr_minutes":        math.Round(hr.Minutes),
		"zone_minutes":      hr.ZoneMinutes,
		"sleep_stages":      map[string]int{"deep": sleep.DeepMin, "rem": sleep.REMMin, "core": sleep.CoreMin, "awake": sleep.AwakeMin, "inbed": sleep.InBedMin},
		"sleep_has_stages":  sleep.HasStages,
		"yesterday_strain":  p.base.yesterdayStrain,
		"readiness_penalty": penalty,
		"baseline_days":     len(p.base.lnHRV),
		"workouts":          visibleCount(p.strain.workouts, p.strain.dups),
		"muscular_trimp":    math.Round(strength.TRIMP),
		"strength_week":     strength.Week,
	}
	if p.night.rhrCarried {
		details["rhr_carried"] = true
	}
	if !p.night.hasNight() {
		details[noNightKey] = true // read back as recovery_missing "no_night" (D434)
	}
	if sleep.InBedOnly {
		details["sleep_in_bed_only"] = true
		// RYFT Age's minutes for this night: the in-bed records' union, not their sum (D339).
		details["sleep_in_bed_union_min"] = sleep.InBedUnionMin
	}
	if p.heartZoneGrant != nil && p.strain.hasHeartRate {
		details["heart_zone_minutes"] = p.strain.heartZone
		details["hr_minutes_awake"] = p.strain.hrAwake
	}
	if !sleep.Start.IsZero() {
		details["sleep_start"] = sleep.Start.In(p.loc).Format(time.RFC3339)
		details["sleep_end"] = sleep.End.In(p.loc).Format(time.RFC3339)
	}
	return details
}

// sleepNight is the night as the sleep columns store it; zero without sleep.
func sleepNight(day string, sleep SleepTotals, perf *int) store.SleepNight {
	if sleep.AsleepMin <= 0 {
		return store.SleepNight{}
	}
	start, end, inBed := sleep.Start.UTC(), sleep.End.UTC(), InBedMinutes(sleep)
	return store.SleepNight{Day: day, Start: &start, End: &end, TotalMin: &sleep.AsleepMin,
		InBedMin: &inBed, DeepMin: &sleep.DeepMin, LightMin: &sleep.CoreMin, REMMin: &sleep.REMMin,
		AwakeMin: &sleep.AwakeMin, HasStages: sleep.HasStages, InBedOnly: sleep.InBedOnly, Performance: perf}
}

// calibration is the counts behind baseline_days, and why the day calibrates.
// The window counts rows in the previous 30 calendar dates that hold any
// data, not the nights with a value: a phone-only month is 30 days of steps
// without an HRV; a new account has none, even after a range stored empty days
// for it. The day's own signals count too: the first night of a new source is
// not "no HRV".
func calibration(n overnight, b baselineSet) (hrvDays, rhrDays int, reason *string) {
	hrvDays, rhrDays = b.lnHRVBase.N, b.rhrBase.N
	if r := CalibratingReason(Calibration{Window: b.window, HRVDays: hrvDays, RHRDays: rhrDays,
		// A carried resting HR is the day before's, not the day's own signal (D434).
		DayHRV: n.hrv != nil && *n.hrv > 0, DayRHR: n.rhr != nil && *n.rhr > 0 && !n.rhrCarried}); r != "" {
		reason = &r
	}
	return hrvDays, rhrDays, reason
}

// scoreRow is everything UpsertDailyScore stores for the day.
func scoreRow(p dayScore) store.ScoreRow {
	sleep, s := p.night.sleep, p.sleep
	var recovery *int
	if p.rec.Score > 0 {
		recovery = &p.rec.Score
	}
	readiness, penalty, state := readinessOf(p.rec, measuredSleepPerformance(sleep, s.performance), p.base.yesterdayStrain)
	strain, load := strainScore(p.strain.hr, p.strain.strength)
	var actual *int
	if sleep.AsleepMin > 0 {
		actual = &sleep.AsleepMin
	}
	need := s.need.Total()
	hrvDays, rhrDays, reason := calibration(p.night, p.base)
	version := ModelVersion
	row := model.DailyScore{
		Day: p.day, Readiness: readiness, State: state, Recovery: recovery, Strain: strain, Steps: p.steps, ActiveKcal: p.kcal,
		ActiveMin:        p.strain.active,
		RestingKcal:      p.restingKcal,
		SleepPerformance: s.performance, SleepEstimated: sleep.InBedOnly,
		SleepNeedMin: &need, SleepActualMin: actual, SleepDebtMin: &s.debt,
		HRVms: p.night.hrv, RHR: p.night.rhr, RespRate: p.night.resp, SpO2: p.night.spo2,
		HRVBaselineMS: HRVBaselineMS(p.base.lnHRVBase), RHRBaseline: RHRBaseline(p.base.rhrBase),
		BaselineDays: min(hrvDays, rhrDays), BaselineHRVDays: &hrvDays, BaselineRHRDays: &rhrDays,
		Calibrating: p.rec.Calibrating, CalibratingReason: reason, Details: dayDetails(p, penalty),
		SleepNeedBaseMin: &s.need.Base, SleepNeedStrainMin: &s.need.Strain, SleepNeedDebtMin: &s.need.Debt,
		SleepNeedNapMin: &s.need.Nap, NapMin: &p.night.napMin, SleepQuality: s.quality, SleepConsistency: s.consistency,
		ModelVersion: &version,
	}
	if st := p.strain.strength; st.Sessions > 0 {
		minutes, volume := st.Minutes, math.Round(st.VolumeKG*10)/10
		row.StrengthMin, row.VolumeKG = &minutes, &volume
	}
	return store.ScoreRow{DailyScore: row, Sleep: sleepNight(p.day, sleep, s.performance), Load: load,
		WorkoutLoads: p.strain.workoutLoads, ResetWorkoutLoads: p.strain.strength.movedWorkouts,
		AdmissionGrant: p.admissionGrant, StrainSexGrant: p.strainSexGrant, HeartZoneKeep: p.heartZoneKeep,
		HRWorkouts: p.strain.hrWorkouts, ActiveGrant: p.activeGrant, HeartZoneGrant: p.heartZoneGrant, RestingGrant: p.restingGrant}
}

// persist stores the day's row and reports whether its history inputs changed
// (store.ScoreWrite.InputsChanged).
func (e *Engine) persist(ctx context.Context, userID uuid.UUID, p dayScore) (bool, error) {
	row := scoreRow(p)
	// One local today for the coach marker the write stores and the push below (D379).
	today := e.st.ScoringNow().In(p.loc).Format(dayLayout)
	row.LocalToday = today
	written, err := e.st.UpsertDailyScore(ctx, userID, row)
	if err != nil {
		return false, err
	}
	// The morning push (OnScored): the first recovery of the user's local
	// today after a night with sleep; a re-score or a past day announces nothing.
	// The event names the day only: notify reads the score when it sends.
	asleep := p.night.sleep.AsleepMin
	if written.FirstRecovery && asleep > 0 && e.onScored != nil && p.day == today {
		e.onScored(ctx, model.ScoredEvent{UserID: userID, Day: p.day})
	}
	// Which day, by which model, and whether it moves the days after it: no
	// score, input or state (docs/OPERATIONS.md → Data protection (logs)). The
	// values are in daily_scores and the admin view, the counts in the metrics.
	e.log.InfoContext(ctx, "scored day", "day", p.day, "model_version", *row.ModelVersion, "inputs_changed", written.InputsChanged)
	return written.InputsChanged, nil
}
