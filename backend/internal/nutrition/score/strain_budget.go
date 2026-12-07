package score

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

const (
	moderateLoadMinutes   = 30
	highLoadMinutes       = 75
	ultraLoadMinutes      = 150
	highIntensityStrain   = 12.0
	highStrengthLoad      = 12.0
	strengthMinutes       = 45
	enduranceMinutes      = 60
	longEnduranceMinutes  = 120
	quickTurnaround       = 10 * time.Hour
	standardRefuel        = 2 * time.Hour
	quickRefuel           = 4 * time.Hour
	defaultSweatRate      = 0.8
	defaultSweatSodium    = 900.0
	meaningfulSodium      = 400.0
	lowCarbGPerKG         = 3.5
	moderateCarbGPerKG    = 5.0
	highCarbGPerKG        = 8.0
	ultraCarbGPerKG       = 10.0
	strengthRefuelGPerKG  = 0.5
	enduranceRefuelGPerKG = 1.0
	longRefuelGPerKG      = 1.5
	quickRefuelGPerKGH    = 1.2

	strainCeiling     = 21.0
	maxInvertedStrain = 20.9
	strainTRIMPScale  = 80.0
	// At 60% heart-rate reserve, i = (0.60 - 0.25) / 0.75. The RYFT model's
	// i × 0.64 × exp(1.92 × i) gives 0.7317 TRIMP/min at that boundary.
	moderateToVigorousTRIMPPerMinute = 0.7317
	unknownIntensityWeight           = 0.5
	// Nearby pieces of one reconciled recording form a session (D355).
	sessionJoinGap = time.Minute
)

type refuelWindow struct {
	start, end, glucoseEnd time.Time
	remaining              float64
}

func orDefault(p *float64, fallback float64) float64 {
	if p != nil && validAmount(*p) {
		return *p
	}
	return fallback
}

// SweatLossLiters estimates sweat volume using the N2R rate and workout minutes (D394).
func SweatLossLiters(rateLPH *float64, workoutMinutes float64) float64 {
	return orDefault(rateLPH, defaultSweatRate) * workoutMinutes / 60
}

func strength(w model.Workout) bool {
	a := strings.ToLower(w.Activity)
	return w.SessionID != nil || strings.Contains(a, "strength") || strings.Contains(a, "weight") || a == "functional_training"
}

func endurance(w model.Workout) bool {
	a := strings.ToLower(w.Activity)
	return slices.Contains([]string{"run", "running", "cycle", "cycling", "ride", "swim", "swimming", "rowing", "rower", "hiking", "endurance", "cross_country_skiing", "xc_skiing", "skiing", "elliptical", "bike", "biking", "triathlon"}, a)
}

func intense(w model.Workout) bool {
	return orDefault(w.Strain, 0) >= highIntensityStrain || strength(w) && orDefault(w.MuscularLoad, 0) >= highStrengthLoad
}

func intervalTraining(w model.Workout) bool {
	return w.Activity == "hiit" || w.Activity == "high_intensity_interval_training"
}

// qualifies says whether a workout opens a refuel window (doc 10): a high-load or HIIT session over 45 minutes, or an
// endurance session over 60 minutes.
func qualifies(w model.Workout) bool {
	mins := w.End.Sub(w.Start).Minutes()
	return mins > strengthMinutes && (intense(w) || intervalTraining(w)) || mins > enduranceMinutes && endurance(w)
}

// measuredStrain accepts a zero backed by heart rate or by the original
// recording's measurement carried through reconciliation (D355).
func measuredStrain(w model.Workout) (float64, bool) {
	if w.Strain == nil || !validAmount(*w.Strain) {
		return 0, false
	}
	return *w.Strain, *w.Strain > 0 || w.StrainKnown || w.AvgHR != nil && *w.AvgHR > 0
}

func workoutIntensityWeight(w model.Workout, minutes float64) float64 {
	if strain, ok := measuredStrain(w); ok {
		trimp := -strainTRIMPScale * math.Log1p(-min(strain, maxInvertedStrain)/strainCeiling)
		return min(1, trimp/minutes/moderateToVigorousTRIMPPerMinute)
	}
	if intervalTraining(w) || intense(w) {
		return 1
	}
	return unknownIntensityWeight
}

type loadEdge struct {
	at     time.Time
	weight float64
	delta  int
}

// loadMinutes integrates the highest active workout weight between consecutive time boundaries (D345).
func loadMinutes(edges []loadEdge) float64 {
	slices.SortFunc(edges, func(a, b loadEdge) int { return a.at.Compare(b.at) })
	counts := make(map[float64]int)
	var previous time.Time
	var minutes, highest float64
	for _, edge := range edges {
		if highest > 0 {
			minutes += edge.at.Sub(previous).Minutes() * highest
		}
		previous = edge.at
		counts[edge.weight] += edge.delta
		if counts[edge.weight] > 0 {
			highest = max(highest, edge.weight)
			continue
		}
		delete(counts, edge.weight)
		if edge.weight == highest {
			highest = 0
			for weight := range counts {
				highest = max(highest, weight)
			}
		}
	}
	return minutes
}

func workoutBudget(p model.N2RProfile, base float64, workouts []model.Workout, start, end time.Time) (model.N2RBudget, []refuelWindow, bool) {
	work := slices.DeleteFunc(slices.Clone(workouts), func(w model.Workout) bool {
		return w.DuplicateOf != nil || !w.Start.Before(w.End)
	})
	slices.SortFunc(work, func(a, b model.Workout) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return cmp.Compare(a.ID.String(), b.ID.String())
	})
	var windows []refuelWindow
	var quick, strengthDay, highEndurance, qualified bool
	var b model.N2RBudget
	var edges []loadEdge
	var wallEnd time.Time
	// Load, energy and wall-clock minutes sum over the reconciled pieces.
	for _, w := range work {
		belongs := !w.Start.Before(start) && w.Start.Before(end)
		from, to := maxTime(w.Start, start), minTime(w.End, end)
		if from.Before(to) {
			weight := workoutIntensityWeight(w, w.End.Sub(w.Start).Minutes())
			edges = append(edges, loadEdge{from, weight, 1}, loadEdge{to, weight, -1})
			if to.After(wallEnd) {
				b.WorkoutMinutes += to.Sub(maxTime(from, wallEnd)).Minutes()
				wallEnd = to
			}
		}
		if belongs {
			b.WorkoutEnergy += orDefault(w.EnergyKcal, 0)
			strengthDay = strengthDay || strength(w)
		}
	}
	// Qualification, refuel windows and turnaround judge sessions, not pieces.
	sessions := joinSessions(work)
	for i, w := range sessions {
		belongs := !w.Start.Before(start) && w.Start.Before(end)
		mins := w.End.Sub(w.Start).Minutes()
		highEndurance = highEndurance || belongs && endurance(w) && intense(w) && mins >= strengthMinutes
		if !qualifies(w) {
			continue
		}
		qualified = qualified || belongs
		// A turnaround is two demanding sessions less than ten hours apart: a later completed workout counts only
		// when it qualifies too; a planned next session (`next_workout_start_at`) counts as the user declared it.
		fast := p.NextWorkoutAt != nil && !p.NextWorkoutAt.Before(w.End) && p.NextWorkoutAt.Sub(w.End) < quickTurnaround
		for _, next := range sessions[i+1:] {
			if fast || !next.Start.Before(w.End.Add(quickTurnaround)) {
				break
			}
			fast = !next.Start.Before(w.End) && qualifies(next)
		}
		quick = quick || belongs && fast
		period, kg := standardRefuel, strengthRefuelGPerKG
		if endurance(w) {
			kg = enduranceRefuelGPerKG
			if mins >= longEnduranceMinutes {
				kg = longRefuelGPerKG
			}
		}
		if fast {
			period, kg = quickRefuel, quickRefuelGPerKGH*quickRefuel.Hours()
		}
		until := w.End.Add(period)
		if until.Before(start) || !w.Start.Before(end) {
			continue
		}
		budget := p.BodyMassKG * kg
		b.CarbAllowance += budget
		windows = append(windows, refuelWindow{w.Start, until, w.End.Add(standardRefuel), budget})
	}
	load := loadMinutes(edges)
	kg := lowCarbGPerKG
	b.Strain = "low"
	switch {
	// Ultra needs a qualifying session on the day, however long the aggregate load; the turnaround raises a day that
	// is already high, never a lighter one (D345).
	case load > ultraLoadMinutes && qualified || quick && (load >= highLoadMinutes || highEndurance):
		kg, b.Strain = ultraCarbGPerKG, "ultra"
	case load >= highLoadMinutes || highEndurance:
		kg, b.Strain = highCarbGPerKG, "high"
	case load >= moderateLoadMinutes:
		kg, b.Strain = moderateCarbGPerKG, "moderate"
	}
	b.CarbTarget = p.BodyMassKG * kg
	if base > 0 && validAmount(base) {
		b.EnergyTarget = base + b.WorkoutEnergy
	}
	b.SweatSodium = SweatLossLiters(p.SweatRateLPH, b.WorkoutMinutes) * orDefault(p.SweatSodiumMgL, defaultSweatSodium)
	if b.SweatSodium >= meaningfulSodium {
		b.SodiumExemption = b.SweatSodium
	}
	slices.SortStableFunc(windows, func(a, b refuelWindow) int { return a.end.Compare(b.end) })
	return b, windows, strengthDay
}

// joinSessions merges nearby pieces of the same reconciled recording for
// qualification and turnaround (D355). Energy and load stay with the pieces.
// Pieces that carry different Train sessions are never one session, whatever
// group they share (D375). work must be sorted by start.
func joinSessions(work []model.Workout) []model.Workout {
	var sessions []model.Workout
	open := make(map[int]int)
	for _, w := range work {
		if group := w.ReconciliationGroup; group != 0 {
			if i, ok := open[group]; ok && !w.Start.After(sessions[i].End.Add(sessionJoinGap)) && sameTrainSession(sessions[i], w) {
				sessions[i] = joinPiece(sessions[i], w)
				continue
			}
			open[group] = len(sessions)
		}
		sessions = append(sessions, w)
	}
	return sessions
}

// sameTrainSession is false only when both carry a Train session and they differ.
func sameTrainSession(a, b model.Workout) bool {
	return a.SessionID == nil || b.SessionID == nil || *a.SessionID == *b.SessionID
}

// joinPiece adds a piece to its session. Strain combines the way reconciliation slices it: the pieces' TRIMP shares
// add, so 1 - strain/21 multiplies; muscular load adds.
func joinPiece(s, w model.Workout) model.Workout {
	s.End = maxTime(s.End, w.End)
	s.Strain = joinAmounts(s.Strain, w.Strain, func(a, b float64) float64 {
		return strainCeiling * (1 - (1-min(a, maxInvertedStrain)/strainCeiling)*(1-min(b, maxInvertedStrain)/strainCeiling))
	})
	s.MuscularLoad = joinAmounts(s.MuscularLoad, w.MuscularLoad, func(a, b float64) float64 { return a + b })
	if s.AvgHR == nil {
		s.AvgHR = w.AvgHR
	}
	if s.SessionID == nil {
		s.SessionID = w.SessionID
	}
	return s
}

func joinAmounts(a, b *float64, f func(a, b float64) float64) *float64 {
	switch {
	case a == nil || !validAmount(*a):
		return b
	case b == nil || !validAmount(*b):
		return a
	}
	v := f(*a, *b)
	return &v
}

// EnergyTarget applies the same day attribution used by the full strain budget.
func EnergyTarget(base float64, workouts []model.Workout, start, end time.Time) float64 {
	if base <= 0 || !validAmount(base) {
		return 0
	}
	for _, w := range workouts {
		if w.DuplicateOf == nil && w.Start.Before(w.End) && !w.Start.Before(start) && w.Start.Before(end) {
			base += orDefault(w.EnergyKcal, 0)
		}
	}
	return base
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func inside(at, start, end time.Time) bool { return !at.Before(start) && !at.After(end) }
