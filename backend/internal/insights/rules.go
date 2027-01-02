package insights

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/timkrebs/ryft/internal/model"
)

// Thresholds, in one place so a tweak is a one-line change.
const (
	hrvLowNights      = 3   // consecutive nights below baseline
	rhrElevatedBPM    = 5.0 // above baseline
	sleepDebtMin      = 90
	highStrain        = 14.0
	greenRecovery     = 67
	highStrainDays    = 3
	bedtimeSpreadMin  = 90 // max − min over the week
	bedtimeMinNights  = 5  // of the last 7, to judge consistency
	readinessUpPerDay = 1.0
	readinessMinDays  = 5 // of the last 7, to fit a trend
	bestHRVMinNights  = 14
	consistencyLow    = 60 // sleep consistency below this
	napCreditMin      = 45 // a nap worth a card
	learnedRescore    = 7  // days scoring rescores when a learned baseline is applied
	maxHRMarginBPM    = 3  // a workout this far above max_hr, on two days, is no glitch
)

// hrvBelowBaseline: HRV under the 30-day baseline for 3+ consecutive nights.
func hrvBelowBaseline(h History) *model.Insight {
	has := func(d Day) bool { return d.HRV != nil && d.HRVBase != nil && !d.Calibrating }
	n, last := h.Streak(has, func(d Day) bool { return *d.HRV < *d.HRVBase })
	if n < hrvLowNights {
		return nil
	}
	return &model.Insight{ID: "hrv-low-3d", Severity: model.SeverityWarn, Metric: model.MetricHRV, Day: last.Day,
		Title: fmt.Sprintf("HRV below your baseline for %d nights", n),
		Body: fmt.Sprintf("Your overnight HRV has been under your 30-day baseline of %.0f ms for %d nights in a row "+
			"(%.0f ms last night). That usually means accumulated stress, a cold coming on or too little recovery — "+
			"keep today's strain moderate and protect tonight's sleep.", *last.HRVBase, n, *last.HRV)}
}

// rhrElevated: last night's resting HR ≥ 5 bpm above baseline.
func rhrElevated(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return d.RHR != nil && d.RHRBase != nil && !d.Calibrating })
	if !ok || *d.RHR-*d.RHRBase < rhrElevatedBPM {
		return nil
	}
	delta := *d.RHR - *d.RHRBase
	return &model.Insight{ID: "rhr-elevated", Severity: model.SeverityWarn, Metric: model.MetricRHR, Day: d.Day,
		Title: fmt.Sprintf("Resting heart rate up %.0f bpm", delta),
		Body: fmt.Sprintf("Your resting heart rate was %.0f bpm, %.0f bpm above your 30-day baseline of %.0f. "+
			"An elevated resting HR often follows hard training, alcohol or a late meal, and can precede illness.",
			*d.RHR, delta, *d.RHRBase)}
}

// sleepDebt: accumulated sleep debt ≥ 90 min.
func sleepDebt(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return d.SleepDebtMin != nil })
	if !ok || *d.SleepDebtMin < sleepDebtMin {
		return nil
	}
	return &model.Insight{ID: "sleep-debt", Severity: model.SeverityNotice, Metric: model.MetricSleep, Day: d.Day,
		Title: "Sleep debt: " + hm(*d.SleepDebtMin),
		Body: fmt.Sprintf("You have built up %s of sleep debt over the past week. Part of it is added to tonight's "+
			"sleep need — an earlier bedtime pays it down fastest.", hm(*d.SleepDebtMin))}
}

// strainWithoutRecovery: three or more days at strain ≥ 14 in the last 14 days
// with no green recovery (≥ 67) since the first of them. A day's recovery is
// the morning's, so a green recovery resets the count before that day's strain.
func strainWithoutRecovery(h History) *model.Insight {
	count, last := 0, ""
	for _, d := range h.Last(14) {
		if d.Recovery != nil && *d.Recovery >= greenRecovery {
			count = 0
		}
		if d.Strain != nil && *d.Strain >= highStrain {
			count, last = count+1, d.Day
		}
	}
	if count < highStrainDays {
		return nil
	}
	return &model.Insight{ID: "strain-no-recovery", Severity: model.SeverityWarn, Metric: model.MetricStrain, Day: last,
		Title: fmt.Sprintf("%d hard days without recovering", count),
		Body: fmt.Sprintf("You have logged %d days at strain 14+ since your last green recovery. Stacking load "+
			"without recovering raises injury and illness risk — plan a lighter day until recovery is back above 67 %%.",
			count)}
}

// bedtimeConsistency: bedtime spread (latest − earliest) > 90 min over the last
// 7 nights, judged on at least 5 nights.
func bedtimeConsistency(h History) *model.Insight {
	var mins []int
	var last string
	for _, d := range h.Last(7) {
		if d.Bedtime != nil {
			mins, last = append(mins, minutesAfterNoon(d)), d.Day
		}
	}
	if len(mins) < bedtimeMinNights {
		return nil
	}
	lo, hi := mins[0], mins[0]
	for _, m := range mins {
		lo, hi = min(lo, m), max(hi, m)
	}
	if hi-lo <= bedtimeSpreadMin {
		return nil
	}
	return &model.Insight{ID: "bedtime-irregular", Severity: model.SeverityNotice, Metric: model.MetricSleep, Day: last,
		Title: "Irregular bedtime this week",
		Body: fmt.Sprintf("Your bedtime varied by %s over the last %d nights (earliest %s, latest %s). "+
			"Going to bed within the same hour each night improves sleep quality and recovery.",
			hm(hi-lo), len(mins), clock(lo), clock(hi))}
}

// readinessTrendingUp: least-squares slope of readiness over the last 7 days ≥ 1
// point per day, fitted on at least 5 days.
func readinessTrendingUp(h History) *model.Insight {
	var xs, ys []float64
	var last string
	for k, d := range h.Last(7) {
		if d.Readiness != nil {
			xs, ys, last = append(xs, float64(k)), append(ys, float64(*d.Readiness)), d.Day
		}
	}
	if len(xs) < readinessMinDays {
		return nil
	}
	slope, intercept := linearFit(xs, ys)
	if slope < readinessUpPerDay {
		return nil
	}
	from, to := intercept+slope*xs[0], intercept+slope*xs[len(xs)-1]
	return &model.Insight{ID: "readiness-up", Severity: model.SeverityInfo, Metric: model.MetricReadiness, Day: last,
		Title: "Readiness trending up",
		Body: fmt.Sprintf("Your readiness climbed about %.0f points this week, from around %.0f to %.0f. "+
			"Whatever you changed is working — keep it up.", to-from, from, to)}
}

// bestHRV30d: last night's HRV is the highest of the last 30 days, judged on at
// least 14 nights so an early-days high does not count. Only nights of the same
// method count (D257: SDNN and RMSSD are never compared).
func bestHRV30d(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return d.HRV != nil && !d.Calibrating })
	if !ok {
		return nil
	}
	nights := 0
	for _, x := range h.Last(Window) {
		if x.HRV == nil || hrvMethod(x) != hrvMethod(d) {
			continue
		}
		nights++
		if x.Day != d.Day && *x.HRV >= *d.HRV {
			return nil
		}
	}
	if nights < bestHRVMinNights {
		return nil
	}
	return &model.Insight{ID: "hrv-best-30d", Severity: model.SeverityInfo, Metric: model.MetricHRV, Day: d.Day,
		Title: "Best HRV in 30 days",
		Body: fmt.Sprintf("Last night's HRV of %.0f ms is your highest in 30 days — your body is well recovered. "+
			"A good day for a harder session.", *d.HRV)}
}

// ---- helpers -----------------------------------------------------------------

// hrvMethod is the day's HRV method; a day without the label is SDNN.
func hrvMethod(d Day) string {
	if d.HRVMetric == "" {
		return model.HRVSDNN
	}
	return d.HRVMetric
}

// minutesAfterNoon places a bedtime on a noon-to-noon axis so 23:30 and 00:30
// are 60 minutes apart, not 23 hours.
func minutesAfterNoon(d Day) int {
	t := *d.Bedtime
	m := t.Hour()*60 + t.Minute() - 12*60
	if m < 0 {
		m += 24 * 60
	}
	return m
}

// clock formats minutes after noon as a wall-clock time.
func clock(minAfterNoon int) string {
	m := (minAfterNoon + 12*60) % (24 * 60)
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

// hm formats minutes as "1h 35m" / "50m".
func hm(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %02dm", minutes/60, minutes%60)
}

// linearFit is ordinary least squares y = intercept + slope·x.
func linearFit(xs, ys []float64) (slope, intercept float64) {
	n := float64(len(xs))
	var sx, sy, sxx, sxy float64
	for k := range xs {
		sx, sy, sxx, sxy = sx+xs[k], sy+ys[k], sxx+xs[k]*xs[k], sxy+xs[k]*ys[k]
	}
	den := n*sxx - sx*sx
	if math.Abs(den) < 1e-9 {
		return 0, sy / n
	}
	slope = (n*sxy - sx*sy) / den
	return slope, (sy - slope*sx) / n
}

// personalRecord: a record set today or yesterday (the newest; an estimated
// 1RM before the other kinds).
func personalRecord(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return len(d.PRs) > 0 })
	if !ok {
		return nil
	}
	p := d.PRs[0]
	for _, x := range d.PRs {
		if x.Kind == model.PRE1RM {
			p = x
			break
		}
	}
	var body string
	switch p.Kind {
	case model.PRE1RM:
		body = fmt.Sprintf("Your estimated one-rep max on %s is now %s kg.", p.Exercise, kg(p.Value))
	case model.PRMaxWeight:
		body = fmt.Sprintf("%s kg on %s, the heaviest you have logged.", kg(p.Value), p.Exercise)
	case model.PRMaxReps:
		body = fmt.Sprintf("%.0f reps of %s in one set, your most yet.", p.Value, p.Exercise)
	default:
		body = fmt.Sprintf("%s kg in one set of %s (reps × kg), your best yet.", kg(p.Value), p.Exercise)
	}
	if n := len(d.PRs); n > 1 {
		body += fmt.Sprintf(" %d records in all.", n)
	}
	return &model.Insight{ID: "pr", Severity: model.SeverityInfo, Metric: model.MetricVolumeKG, Day: d.Day,
		Title: "New personal record: " + p.Exercise, Body: body}
}

// kg formats a weight: whole kilograms without a decimal, else one.
func kg(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

// sleepConsistencyLow: sleep consistency (bed and wake times over the last 7
// nights) below 60.
func sleepConsistencyLow(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return d.Consistency != nil })
	if !ok || *d.Consistency >= consistencyLow {
		return nil
	}
	return &model.Insight{ID: "sleep-consistency-low", Severity: model.SeverityNotice, Metric: model.MetricSleepCons, Day: d.Day,
		Title: fmt.Sprintf("Sleep consistency %d", *d.Consistency),
		Body: fmt.Sprintf("Your bedtimes and wake times moved around a lot over the last 7 nights (consistency %d of 100). "+
			"Going to bed and getting up within about half an hour of the same time each day helps you fall asleep "+
			"faster and recover better.", *d.Consistency)}
}

// napCredit: a nap of 45 minutes or more today (yesterday, before today syncs);
// it lowers the next night's sleep need by as much.
func napCredit(h History) *model.Insight {
	d, ok := h.Latest(func(d Day) bool { return d.NapMin != nil })
	if !ok || *d.NapMin < napCreditMin {
		return nil
	}
	night := "tonight's"
	if d.Day != h.Days[len(h.Days)-1].Day {
		night = "last night's"
	}
	return &model.Insight{ID: "nap-credit", Severity: model.SeverityInfo, Metric: model.MetricNapMin, Day: d.Day,
		Title: hm(*d.NapMin) + " nap",
		Body: fmt.Sprintf("Your naps added up to %s, so %s sleep need is %s lower. Naps late in the afternoon can make "+
			"it harder to fall asleep at your usual time.", hm(*d.NapMin), night, hm(*d.NapMin))}
}

// baselineLearned: the weekly estimate became the baseline in use today or
// yesterday. A weekly estimate equal to the one already in use changes
// nothing, which shows in the day before the rescored week: it was scored with
// the same baseline.
func baselineLearned(h History) *model.Insight {
	b := h.Baseline
	if b == nil || b.Source != model.BaseLearned || b.LearnedAt == nil || len(h.Days) < freshDays {
		return nil
	}
	day := b.LearnedAt.Format("2006-01-02")
	at := -1
	for k := len(h.Days) - freshDays; k < len(h.Days); k++ {
		if h.Days[k].Day == day {
			at = k
		}
	}
	if at < 0 {
		return nil
	}
	if k := at - learnedRescore; k >= 0 && h.Days[k].SleepBase != nil && *h.Days[k].SleepBase == b.Min {
		return nil
	}
	return &model.Insight{ID: "baseline-learned", Severity: model.SeverityInfo, Metric: model.MetricSleepMin, Day: day,
		Title: "Your sleep need: " + hm(b.Min),
		Body: fmt.Sprintf("RYFT now plans with a baseline of %s, learned from the nights after which you woke up "+
			"recovered after an easy day. Strain, sleep debt and naps still move each night's need. You can set your "+
			"own baseline in Settings.", hm(b.Min))}
}

// behaviorImpact: a behavior logged for yesterday whose effect on the morning
// after is unlocked, significant and negative (the largest such).
func behaviorImpact(h History) *model.Insight {
	var pick *BehaviorSignal
	for k, b := range h.Behaviors {
		if b.Recovery == nil || !b.Recovery.Significant || b.Recovery.Delta >= 0 {
			continue
		}
		if pick == nil || b.Recovery.Delta < pick.Recovery.Delta {
			pick = &h.Behaviors[k]
		}
	}
	if pick == nil || len(h.Days) < 2 {
		return nil
	}
	e := pick.Recovery
	return &model.Insight{ID: "behavior-impact", Severity: model.SeverityNotice, Metric: model.MetricRecovery,
		Day:   h.Days[len(h.Days)-2].Day,
		Title: pick.Name + " yesterday",
		Body: fmt.Sprintf("On mornings after it your recovery is typically %.0f points lower (90 %% interval %.0f to %.0f; "+
			"%d days with it, %d without). Today's score may show it.", -e.Delta, e.CILo, e.CIHi, e.NYes, e.NNo)}
}

// maxHRObserved: workouts on two different days went at least 3 bpm above the
// max HR in use (D81). One day can be a strap glitch; two are a pattern. The
// card suggests the lower of the two highest days and changes nothing itself.
func maxHRObserved(h History) *model.Insight {
	m := h.MaxHR
	if m == nil || len(m.Peaks) < 2 {
		return nil
	}
	days := slices.Collect(maps.Keys(m.Peaks))
	slices.SortFunc(days, func(a, b string) int {
		return cmp.Or(cmp.Compare(m.Peaks[b], m.Peaks[a]), strings.Compare(b, a))
	})
	second := m.Peaks[days[1]]
	if second < float64(m.Current+maxHRMarginBPM) {
		return nil
	}
	likely := int(math.Round(second))
	return &model.Insight{ID: "max-hr-observed", Severity: model.SeverityInfo, Metric: model.MetricStrain,
		Day: max(days[0], days[1]), Title: fmt.Sprintf("Your max heart rate may be %d", likely),
		Body: fmt.Sprintf("On two days in the last %d your heart rate went above the %d bpm RYFT uses as your "+
			"maximum, up to %d bpm. A maximum set too low makes strain and heart-rate zones read high. If %d bpm is "+
			"closer to your real maximum, set it in Settings.", MaxHRWindow, m.Current, likely, likely)}
}

// noHeartRateSource: data arrived this week, heart rate did not. Strain,
// recovery and readiness all start from heart rate, so an iPhone alone (or a
// tracker that does not share it) gives steps and time in bed and nothing
// else. Fixed copy (D82).
func noHeartRateSource(h History) *model.Insight {
	if len(h.SourceKinds) == 0 || h.SourceKinds[model.KindHR] || len(h.Days) == 0 {
		return nil
	}
	return &model.Insight{ID: "no-heart-rate-source", Severity: model.SeverityInfo, Metric: model.MetricStrain,
		Day: h.Days[len(h.Days)-1].Day, Title: "No heart rate from Apple Health",
		Body: "RYFT received data from Apple Health this week, but no heart rate. Strain, recovery and readiness " +
			"need a watch or ring that writes heart rate to Apple Health. Check that it syncs with the Health app " +
			"and that RYFT may read heart rate in the Health settings."}
}
