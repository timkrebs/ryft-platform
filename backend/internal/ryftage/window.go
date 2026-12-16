package ryftage

import (
	"math"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// D333–D336 window sizes and display thresholds.
const (
	windowWeeks    = 13
	WindowDays     = windowWeeks * 7
	BackfillWeeks  = 12
	HistoryWeeks   = 52
	preliminaryMin = 2
	fullMin        = 5
)

// RescoreDays is how many local dates, counted back from today, a rescore must cover so that every stored week has
// a rescored window (D339). The read ends yesterday, the newest closed week is the Sunday on or before it (up to
// 6 days earlier), the oldest kept week ends 7*(HistoryWeeks-1) days before that, and its window starts
// WindowDays-1 days before its end. Counted from today (the read's end plus one) the worst case is
// (HistoryWeeks-1)*7 + WindowDays + 7 = 455 dates.
const RescoreDays = 7*(HistoryWeeks-1) + WindowDays + 7

// FirstZoneModel is the floor for the day inputs RYFT Age admits: reliable heart-zone keys and provenance of resting
// HR and device sleep. Models before model.RyftAgeInputModel may store unknown zeroes, overlapping minutes and
// unmarked estimates (D339); 2026.12.3 moved the resting-HR fallback behind the zone minutes (D341's calendar
// window). A day row of an older model is unrescored, so a stored week is held until its whole window is rescored
// and never mixes the two fallbacks.
const FirstZoneModel = "2026.12.3"

// Day contains only the inputs the read admitted, indexed by civil date.
type Day struct {
	Steps       int
	RestingHR   *float64
	Night       *Night
	ZoneMinutes *int
	AwakeHR     int
	AllHR       int
}

// Night holds the main night’s duration and clock times.
type Night struct {
	Minutes   int
	Start     time.Time
	End       time.Time
	OffsetSec int
	CheckIn   bool
	InBedOnly bool
}

// Midpoint returns the night midpoint in minutes on the noon-to-noon axis (D333).
func (n Night) Midpoint() float64 {
	mid := n.Start.Add(n.End.Sub(n.Start) / 2)
	seconds := (mid.Unix() + int64(n.OffsetSec) + 43200) % 86400
	if seconds < 0 {
		seconds += 86400
	}
	return float64(seconds / 60)
}

// Profile contains the gated account inputs to the model.
type Profile struct {
	BirthYear   int
	BodyConsent bool
	Sex         string
	WeightKG    *float64
}

// Reading is a fitness reading with a local day and exact measurement time.
type Reading struct {
	Day   string
	At    time.Time
	Value float64
}

// Inputs combines the gated days, fitness readings and profile.
type Inputs struct {
	Days    map[string]Day
	Profile Profile
	VO2     []Reading
}

// CivilDate takes the local calendar fields onto a uniform axis for date arithmetic.
func CivilDate(local time.Time) time.Time {
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

// WithinHeartZoneWindow admits today and the preceding 400 local calendar dates (D432).
// day and today supply their calendar fields in the account's zone.
func WithinHeartZoneWindow(day, today time.Time) bool {
	d, end := CivilDate(day), CivilDate(today)
	return !d.Before(end.AddDate(0, 0, -400)) && !d.After(end)
}

// ClosedWeek returns the latest Sunday ending on or before the finished local day.
func ClosedWeek(end time.Time) time.Time {
	return end.AddDate(0, 0, -int(end.Weekday()))
}

func windowStart(end time.Time, weeks int) time.Time { return end.AddDate(0, 0, 1-7*weeks) }

type window struct {
	description model.RyftAgeWindow
	blocks      [][]Day
	counted     []Day
}

func collect(days map[string]Day, end time.Time, weeks int) window {
	from := windowStart(end, weeks)
	w := window{description: model.RyftAgeWindow{
		From: from.Format(time.DateOnly), To: end.Format(time.DateOnly), Days: 7 * weeks, Weeks: weeks,
	}}
	for block := range weeks {
		var complete []Day
		for i := range 7 {
			day := days[from.AddDate(0, 0, 7*block+i).Format(time.DateOnly)]
			if day.Steps > 0 && day.Night != nil {
				complete = append(complete, day)
			}
		}
		if len(complete) >= 2 {
			w.blocks = append(w.blocks, complete)
			w.counted = append(w.counted, complete...)
		}
	}
	w.description.ValidWeeks, w.description.CountedDays = len(w.blocks), len(w.counted)
	return w
}

func (in Inputs) latestVO2(w model.RyftAgeWindow) *Reading {
	var latest *Reading
	if in.Profile.BodyConsent {
		for _, r := range in.VO2 {
			if r.Day < w.From || r.Day > w.To || !(r.Value >= 10 && r.Value <= 100) {
				continue
			}
			if latest == nil || r.At.After(latest.At) || r.At.Equal(latest.At) && r.Value > latest.Value {
				latest = &r
			}
		}
	}
	return latest
}

type summary struct {
	steps, sleep, rhr, zone, sd                                  float64
	nights, checkIn, estimatedNights, rhrDays, zoneDays, covered int
	// hrDays counts the days with any heart rate (a zone value, or heart-rate minutes on a day scored without the
	// grant): it tells "no heart rate" (daytime_heart_rate) from "not scored under the consent yet" (more_days), D339.
	hrDays int
}

// summarize also handles repeated days in a bootstrap draw. Welford's method
// computes the sample variance in the same pass as the daily means.
func summarize(days []Day) summary {
	var s summary
	var midpoint, m2 float64
	for _, d := range days {
		s.steps += float64(d.Steps)
		s.sleep += float64(d.Night.Minutes)
		s.nights++
		if d.Night.CheckIn {
			s.checkIn++
		}
		if d.Night.CheckIn || d.Night.InBedOnly {
			s.estimatedNights++
		}
		x := d.Night.Midpoint()
		diff := x - midpoint
		midpoint += diff / float64(s.nights)
		m2 += diff * (x - midpoint)
		if d.RestingHR != nil {
			s.rhrDays++
			s.rhr += *d.RestingHR
		}
		if d.ZoneMinutes != nil || d.AllHR > 0 {
			s.hrDays++
		}
		if d.ZoneMinutes != nil {
			s.zoneDays++
			s.zone += float64(*d.ZoneMinutes)
			if d.AwakeHR >= 300 {
				s.covered++
			}
		}
	}
	if s.nights > 0 {
		s.steps /= float64(s.nights)
		s.sleep /= float64(s.nights)
	}
	if s.nights > 1 {
		s.sd = math.Sqrt(m2 / float64(s.nights-1))
	}
	if s.rhrDays > 0 {
		s.rhr /= float64(s.rhrDays)
	}
	if s.zoneDays > 0 {
		s.zone *= 7 / float64(s.zoneDays)
	}
	return s
}

// Locked builds the response for an account still waiting for an age.
func Locked(reason string, w *model.RyftAgeWindow) model.RyftAge {
	out := model.RyftAge{
		Status: "locked", Window: w, Locked: &model.RyftAgeLocked{Reason: reason},
		Components: []model.RyftAgeComponent{}, Options: []model.RyftAgeOption{}, History: []model.RyftAgeWeek{},
	}
	if w != nil {
		out.Locked.Progress = &model.RyftAgeProgress{
			ValidWeeks: w.ValidWeeks, WeeksForPreliminary: preliminaryMin, WeeksForFull: fullMin,
		}
	}
	return out
}

func components(s summary, p Profile, chronological int, reading *Reading) []model.RyftAgeComponent {
	out := []model.RyftAgeComponent{
		component("resting_hr", "bpm"), component("steps", "steps_per_day"),
		component("sleep_duration", "min"), component("heart_zone_minutes", "min_per_week"),
		component("vo2max", "ml_kg_min"), component("sleep_regularity", "min"),
	}
	const health = "apple_health"
	if s.rhrDays >= 4 {
		setValue(&out[restingHR], s.rhr, health, years(restingHR, AgeRHR(s.rhr)))
	} else {
		out[restingHR].Needs = []string{"watch_resting_hr"}
	}
	setValue(&out[steps], s.steps, health, years(steps, AgeSteps(s.steps)))
	source := health
	switch {
	case s.checkIn == s.nights:
		source = "check_in"
	case s.checkIn > 0:
		source = "both"
	}
	setValue(&out[sleep], s.sleep, source, years(sleep, AgeSleep(s.sleep/60)))
	if s.nights >= 7 {
		setValue(&out[regularity], s.sd, source, years(regularity, AgeRegularity(s.sd)))
	} else {
		out[regularity].Needs = []string{"more_nights"}
	}
	if 4*s.estimatedNights >= s.nights {
		for _, i := range []int{sleep, regularity} {
			if out[i].Value != nil {
				out[i].Quality = "estimated"
				out[i].Needs = []string{"watch_sleep"}
			}
		}
	}
	switch {
	case s.zoneDays < 4 && s.hrDays < 4:
		// A day without any heart rate has no value (D339): an iPhone-only window needs a watch, not more days.
		out[zone].Needs = []string{"daytime_heart_rate"}
	case s.zoneDays < 4:
		out[zone].Needs = []string{"more_days"}
	default:
		setValue(&out[zone], s.zone, health, years(zone, AgeZone(s.zone)))
		if 2*s.covered < s.zoneDays {
			out[zone].State = "limited"
			out[zone].Needs = []string{"daytime_heart_rate"}
		}
	}
	out[vo2max] = fitness(p, chronological, reading)
	return out
}

// fitness is the VO₂max component from the profile, the calendar age and the window's latest reading (D333).
func fitness(p Profile, chronological int, reading *Reading) model.RyftAgeComponent {
	c := component("vo2max", "ml_kg_min")
	if !p.BodyConsent {
		c.Needs = []string{"consent"}
		return c
	}
	if p.Sex != "female" && p.Sex != "male" {
		c.Needs = append(c.Needs, "sex")
	}
	if p.WeightKG == nil {
		c.Needs = append(c.Needs, "weight")
	}
	if reading == nil {
		c.Needs = append(c.Needs, "vo2max_reading")
	}
	if len(c.Needs) == 0 {
		female := p.Sex == "female"
		expected := expectedVO2(chronological, female, *p.WeightKG)
		c.Expected = &expected
		setValue(&c, reading.Value, "apple_health", years(vo2max, AgeVO2(reading.Value, chronological, female, *p.WeightKG)))
	}
	return c
}

// Fitness is the unrounded VO₂max component the window ending at end gets under the current profile. The digest
// holds no profile field (D336), so the api recomputes a stored week whose fitness component differs from this one
// (SameFitness): a HealthKit weight or sync.fitness_types that changed without a PATCH. Cheap: no bootstrap.
func (in Inputs) Fitness(end time.Time) model.RyftAgeComponent {
	w := model.RyftAgeWindow{From: windowStart(end, windowWeeks).Format(time.DateOnly), To: end.Format(time.DateOnly)}
	return fitness(in.Profile, end.Year()-in.Profile.BirthYear, in.latestVO2(w))
}

// SameFitness reports whether two VO₂max components carry the same stored values (a stored row's, read back from
// jsonb, against Fitness). Numbers compare to 1e-9 years or ml/kg/min, far below the shown tenth.
func SameFitness(a, b model.RyftAgeComponent) bool {
	near := func(x, y *float64) bool {
		return (x == nil) == (y == nil) && (x == nil || math.Abs(*x-*y) <= 1e-9)
	}
	return a.Input == b.Input && a.State == b.State && a.Quality == b.Quality && math.Abs(a.Years-b.Years) <= 1e-9 &&
		near(a.Value, b.Value) && near(a.Expected, b.Expected) && slices.Equal(a.Needs, b.Needs) &&
		(a.Source == nil) == (b.Source == nil) && (a.Source == nil || *a.Source == *b.Source)
}

func component(input, unit string) model.RyftAgeComponent {
	return model.RyftAgeComponent{Input: input, Unit: unit, State: "missing", Quality: "missing", Needs: []string{}}
}

func setValue(c *model.RyftAgeComponent, value float64, source string, years float64) {
	c.Value, c.Source, c.Years = &value, &source, years
	c.State, c.Quality = "ok", "measured"
}

func confidence(status string, parts []model.RyftAgeComponent) *string {
	if status != "ok" && status != "preliminary" {
		return nil
	}
	points := 0
	if status == "preliminary" {
		points++
	}
	for _, c := range parts[:zone+1] {
		if c.Quality != "measured" || c.State == "limited" {
			points++
		}
	}
	label := [...]string{"high", "medium", "low"}[min(2, points)]
	return &label
}
