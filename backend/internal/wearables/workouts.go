package wearables

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// Provider identifies the origin and format of a workout observation.
type Provider string

// Supported origins distinguish native FIT, JSON and HealthKit observations.
const (
	GarminFIT  Provider = "GARMIN_FIT"
	SuuntoFIT  Provider = "SUUNTO_FIT"
	GarminJSON Provider = "GARMIN_JSON"
	SuuntoJSON Provider = "SUUNTO_JSON"
	HealthKit  Provider = "APPLE_HEALTHKIT"
	Manual     Provider = "MANUAL"

	startTolerance     = 5 * time.Minute
	durationTolerance  = .10
	maxWorkoutDuration = 48 * time.Hour
)

// Workout holds provenance and the measurements relevant to coaching.
type Workout struct {
	Provider        Provider           `json:"source_provider"`
	ExternalID      string             `json:"external_id"`
	ParentID        string             `json:"parent_workout_id,omitempty"`
	Source          string             `json:"source,omitempty"`
	Bundle          string             `json:"source_bundle_id,omitempty"`
	UserEntered     bool               `json:"was_user_entered"`
	Start           time.Time          `json:"start_at"`
	End             time.Time          `json:"end_at"`
	OffsetSec       int                `json:"tz_offset_sec"`
	Sport           string             `json:"sport_type"`
	DurationSec     float64            `json:"duration_sec"`
	RawKcal         float64            `json:"active_kcal_raw"`
	WorkKJ          float64            `json:"mechanical_work_kj"`
	DistanceM       float64            `json:"distance_m"`
	AvgHR           float64            `json:"avg_hr"`
	MaxHR           float64            `json:"max_hr"`
	NormalizedPower float64            `json:"normalized_power_w"`
	FTP             float64            `json:"ftp_w"`
	HasRR           bool               `json:"rr_intervals_available"`
	Strain          float64            `json:"strain,omitempty"`
	SuuntoPlus      map[string]float64 `json:"suunto_plus,omitempty"`
	// RPE is the user's session RPE of the workout (D293; 0 = unrated), set by the store from workout_ratings while
	// the flag recovery.checkin is on, never part of a partner payload. Reconcile carries it to the copy it keeps.
	RPE float64 `json:"-"`
	// StrainKnown says Strain was measured even when it is 0: the store sets it for a public.workouts row whose
	// strain is not NULL and that scoring marked as measured from heart rate, a sampled curve or the average
	// (workouts.strain_measured; NULL, a row scored before it, falls back to an average heart rate on the row; D346,
	// D355, D375). A zero without it is a missing value; a positive Strain is always a measurement. It travels with the
	// strain to a replacement copy that has no heart rate.
	StrainKnown bool `json:"-"`
	// Pieces of one session (a recording and those cut around it) share this identity within a Reconcile result
	// (D355); 0 means no reconciliation.
	reconciliationGroup int
	// These Train measurements come from public.workouts and are local to the store.
	MuscularLoad float64    `json:"-"`
	SessionID    *uuid.UUID `json:"-"`
}

func finiteIn(n, lo, hi float64) bool { return n >= lo && n <= hi }

// Valid bounds workout data before it enters calculation or storage.
func (w Workout) Valid() bool {
	wall := w.End.Sub(w.Start)
	return w.ExternalID != "" && len(w.ExternalID) <= 192 && len(w.ParentID) <= 192 &&
		(w.ParentID == "" || w.ParentID != w.ExternalID) && len(w.Sport) <= 64 && w.Sport != "" &&
		!w.Start.IsZero() && wall > 0 && wall <= maxWorkoutDuration && abs(w.OffsetSec) <= 18*3600 &&
		finiteIn(w.DurationSec, 0, wall.Seconds()+1) &&
		finiteIn(w.RawKcal, 0, 50000) && finiteIn(w.WorkKJ, 0, 50000) && finiteIn(w.DistanceM, 0, 2000000) &&
		finiteIn(w.AvgHR, 0, 250) && finiteIn(w.MaxHR, 0, 250) && finiteIn(w.NormalizedPower, 0, 2000) && finiteIn(w.FTP, 0, 1000)
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// Seconds uses moving time when recorded and otherwise uses elapsed time.
func (w Workout) Seconds() float64 {
	if w.DurationSec > 0 {
		return w.DurationSec
	}
	return w.End.Sub(w.Start).Seconds()
}

// Sport maps provider labels to the sport classes shared by the calculators.
func Sport(s string) string {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "cycl"), strings.Contains(s, "bik"):
		return "cycling"
	case strings.Contains(s, "run"), strings.Contains(s, "treadmill"):
		return "running"
	case strings.Contains(s, "row"):
		return "rowing"
	case strings.Contains(s, "swim"):
		return "swimming"
	case strings.Contains(s, "strength"), strings.Contains(s, "weight_training"), strings.Contains(s, "resist"):
		return "strength"
	case strings.Contains(s, "walk"), strings.Contains(s, "hik"):
		return "walking"
	case strings.Contains(s, "hiit"), strings.Contains(s, "interval"):
		return "hiit"
	case strings.Contains(s, "triathlon"), strings.Contains(s, "multisport"):
		return "multisport"
	default:
		return s
	}
}

func native(p Provider) bool {
	return p == GarminFIT || p == GarminJSON || p == SuuntoFIT || p == SuuntoJSON
}
func family(p Provider) string {
	switch p {
	case GarminFIT, GarminJSON:
		return "garmin"
	case SuuntoFIT, SuuntoJSON:
		return "suunto"
	default:
		return string(p)
	}
}

// Priority ranks evidence by its origin and measured cycling work.
func (w Workout) Priority() int {
	switch {
	case w.UserEntered || w.Provider == Manual:
		return 5
	case (w.Provider == GarminFIT || w.Provider == SuuntoFIT) && Sport(w.Sport) == "cycling" && w.WorkKJ > 0:
		return 1
	case native(w.Provider):
		return 2
	case strings.HasPrefix(w.Bundle, "com.apple.") || strings.Contains(strings.ToLower(w.Source), "apple watch"):
		return 3
	default:
		return 4
	}
}

// Slice assigns a proportional share of measurements to the retained interval.
func (w Workout) Slice(start, end time.Time) Workout {
	share := end.Sub(start).Seconds() / w.End.Sub(w.Start).Seconds()
	w.DurationSec, w.RawKcal, w.WorkKJ, w.DistanceM = w.Seconds()*share, w.RawKcal*share, w.WorkKJ*share, w.DistanceM*share
	w.MuscularLoad *= share
	w.Strain = sliceStrain(w.Strain, share)
	w.Start, w.End = start, end
	return w
}

// sliceStrain is the strain of a share of a workout: its TRIMP scales with the share, and strain is
// 21·(1 − e^(−TRIMP/80)) (SCORING.md), so the piece's strain is 21·(1 − (1 − strain/21)^share) whatever the
// scale constant. A piece keeps the workout's load rate, so N2R's intensity weight (D345) does not change.
func sliceStrain(strain, share float64) float64 {
	if strain <= 0 || share >= 1 {
		return strain
	}
	return 21 * (1 - math.Pow(1-min(strain, 20.9)/21, share))
}

// Model adapts a reconciled interval to the existing N2R workout input.
func (w Workout) Model() model.Workout {
	return model.Workout{Activity: Sport(w.Sport), Start: w.Start, End: w.End, Source: w.Source, AvgHR: positive(w.AvgHR),
		MaxHR: positive(w.MaxHR), DistanceM: positive(w.DistanceM), Strain: w.measuredStrain(),
		MuscularLoad: positive(w.MuscularLoad), SessionID: w.SessionID,
		ReconciliationGroup: w.reconciliationGroup, StrainKnown: w.StrainKnown}
}

// hasStrain says the workout carries a strain measurement: a positive value, or a measured 0 (D346).
func (w Workout) hasStrain() bool { return w.StrainKnown || w.Strain > 0 }

// measuredStrain is the strain for the model: nil when unmeasured, a pointer to 0 when 0 was measured.
func (w Workout) measuredStrain() *float64 {
	if !w.hasStrain() {
		return nil
	}
	v := w.Strain
	return &v
}

func positive(v float64) *float64 {
	if v > 0 {
		return &v
	}
	return nil
}

// Reconcile selects the best copy of a session and splits uncovered portions of
// partly overlapping recordings before energy or load is integrated.
func Reconcile(input []Workout) []Workout {
	ordered := slices.Clone(input)
	slices.SortFunc(ordered, func(a, b Workout) int {
		if n := cmp.Compare(a.Priority(), b.Priority()); n != 0 {
			return n
		}
		aFIT := a.Provider == GarminFIT || a.Provider == SuuntoFIT
		bFIT := b.Provider == GarminFIT || b.Provider == SuuntoFIT
		if aFIT != bFIT {
			if aFIT {
				return -1
			}
			return 1
		}
		if n := cmp.Compare(b.Seconds(), a.Seconds()); n != 0 {
			return n
		}
		if n := a.Start.Compare(b.Start); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Provider, b.Provider); n != 0 {
			return n
		}
		return cmp.Compare(a.ExternalID, b.ExternalID)
	})
	children := map[[2]string]bool{}
	for _, w := range ordered {
		if w.Valid() && native(w.Provider) && w.ParentID != "" {
			children[[2]string{family(w.Provider), w.ParentID}] = true
		}
	}
	var chosen, result []Workout
	// parent[g-1] links recording g (chosen index + 1) to a recording it was cut against: a union-find over groups.
	// groupSession[r-1] is the Train session the group with root r carries (nil while none of its recordings has one).
	var parent []int
	var groupSession []*uuid.UUID
	find := func(g int) int {
		for parent[g-1] != g {
			parent[g-1] = parent[parent[g-1]-1]
			g = parent[g-1]
		}
		return g
	}
	// union joins two groups into one session unless each carries a different Train session: two logged sessions
	// that overlap by a minute are cut around each other (their energy and load count once) but stay two sessions,
	// with their own refuel windows. Overlap trimming and session identity are separate questions (D375).
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		lo, hi := min(ra, rb), max(ra, rb)
		if sl, sh := groupSession[lo-1], groupSession[hi-1]; sl != nil && sh != nil && *sl != *sh {
			return
		}
		parent[hi-1] = lo
		if groupSession[lo-1] == nil {
			groupSession[lo-1] = groupSession[hi-1]
		}
	}
	for _, w := range ordered {
		if !w.Valid() || native(w.Provider) && children[[2]string{family(w.Provider), w.ExternalID}] {
			continue
		}
		w.Sport = Sport(w.Sport)
		pieces := []Workout{w}
		for j, hi := range chosen {
			sameProviderID := native(hi.Provider) && native(w.Provider) && family(hi.Provider) == family(w.Provider) && hi.ExternalID == w.ExternalID
			// Train identity comes before the duplicate heuristic: two recordings that carry different Train sessions
			// are two sessions however closely they coincide. They go on to the overlap trimming below, which counts the
			// shared time once and keeps their groups apart (D375).
			otherSession := hi.SessionID != nil && w.SessionID != nil && *hi.SessionID != *w.SessionID
			if sameProviderID || !otherSession && hi.Sport == w.Sport && hi.Start.Before(w.End) && w.Start.Before(hi.End) &&
				math.Abs(hi.Start.Sub(w.Start).Seconds()) <= startTolerance.Seconds() &&
				math.Abs(hi.Seconds()-w.Seconds()) <= durationTolerance*max(hi.Seconds(), w.Seconds()) {
				// The same session: the selected copy keeps its measurements and takes the user's rating of a
				// dropped copy when it has none (D293). Train's load and session link also survive deduplication. Heart rate or
				// power on the selected copy still win over it (energy.RatedWorkout).
				rating := hi.RPE == 0 && w.RPE > 0
				load := hi.MuscularLoad <= 0 && w.MuscularLoad > 0
				session := hi.SessionID == nil && w.SessionID != nil
				// A partner file carries no strain; the dropped Apple copy's strain is the session's intensity
				// (D345), a measured 0 included (D346).
				strain := !hi.hasStrain() && w.hasStrain()
				if rating || load || session || strain {
					if strain {
						hi.Strain, hi.StrainKnown = w.Strain, true
					}
					if rating {
						hi.RPE = w.RPE
					}
					if load {
						hi.MuscularLoad = w.MuscularLoad
					}
					if session {
						hi.SessionID = w.SessionID
						if root := find(j + 1); groupSession[root-1] == nil {
							groupSession[root-1] = w.SessionID
						}
					}
					chosen[j] = hi
					for k := range result {
						if result[k].reconciliationGroup != j+1 {
							continue
						}
						result[k].RPE = hi.RPE
						result[k].SessionID = hi.SessionID
						if load || strain {
							piece := hi.Slice(result[k].Start, result[k].End)
							result[k].MuscularLoad, result[k].Strain, result[k].StrainKnown = piece.MuscularLoad, piece.Strain, piece.StrainKnown
						}
					}
				}
				pieces = nil
				break
			}
		}
		var cutAgainst []int // the recordings (chosen index + 1) whose pieces w's pieces were cut around
		for _, hi := range result {
			if hi.Sport != w.Sport || len(pieces) == 0 {
				continue
			}
			var uncovered []Workout
			for _, piece := range pieces {
				if !piece.Start.Before(hi.End) || !hi.Start.Before(piece.End) {
					uncovered = append(uncovered, piece)
					continue
				}
				cutAgainst = append(cutAgainst, hi.reconciliationGroup)
				if piece.Start.Before(hi.Start) {
					uncovered = append(uncovered, piece.Slice(piece.Start, hi.Start))
				}
				if hi.End.Before(piece.End) {
					uncovered = append(uncovered, piece.Slice(hi.End, piece.End))
				}
			}
			pieces = uncovered
		}
		if len(pieces) > 0 {
			for i := range pieces {
				// Until the end, the group is the owning recording (chosen index + 1); 0 is reserved for workouts
				// without reconciliation provenance (D355).
				pieces[i].reconciliationGroup = len(chosen) + 1
			}
			chosen = append(chosen, w)
			parent = append(parent, len(chosen))
			groupSession = append(groupSession, w.SessionID)
			for _, other := range cutAgainst {
				union(len(chosen), other)
			}
			result = append(result, pieces...)
		}
	}
	// A recording cut around another one of the same sport is the same session (a FIT file covering the first hour
	// of a longer Apple recording leaves its tail): their pieces share one group (D355, the D345 M1 split).
	for k := range result {
		result[k].reconciliationGroup = find(result[k].reconciliationGroup)
	}
	slices.SortStableFunc(result, func(a, b Workout) int { return a.Start.Compare(b.Start) })
	return result
}
