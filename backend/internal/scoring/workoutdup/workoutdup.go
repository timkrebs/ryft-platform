package workoutdup

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// FoldTolerance bounds D146 candidates. The fingerprint below controls deletion.
const FoldTolerance = 120 * time.Second

// D427: the observed rewrite fingerprint allows second and metre rounding.
const (
	FoldStartTolerance     = time.Second
	FoldEndTolerance       = time.Second
	FoldDistanceToleranceM = 1.0
)

// Copy is what the same-source fold reads of a stored workout. CreatedAt is
// the row's insert time, which the upsert never updates: the most recently
// uploaded copy is the one Health still has.
type Copy struct {
	ID        uuid.UUID
	Source    string
	Activity  string
	Start     time.Time
	End       time.Time
	CreatedAt time.Time
	DistanceM *float64
}

// SameWorkout says whether a and b are D146 candidates: the same
// source, the same activity, |Δstart| ≤ FoldTolerance and |Δend| ≤
// FoldTolerance (inclusive), and an overlap of at least half the shorter one
// (inclusive; integers, so 50 % exactly holds).
// Two copies without duration at the same instant are one. The user is the
// caller's scope. A workout scoring created for a session
// (model.SessionSource) is never a copy of anything.
func SameWorkout(a, b Copy) bool {
	if a.ID == b.ID || a.Source != b.Source || a.Activity != b.Activity || a.Source == model.SessionSource ||
		!timesWithin(a.Start, b.Start, FoldTolerance) || !timesWithin(a.End, b.End, FoldTolerance) {
		return false
	}
	shorter := min(a.End.Sub(a.Start), b.End.Sub(b.Start))
	overlap := minTime(a.End, b.End).Sub(maxTime(a.Start, b.Start))
	return shorter >= 0 && overlap >= shorter/2+shorter%2
}

// Fold is one set of copies: Keep stays, Drop goes. Drop is never empty and is
// ordered by start, then id.
type Fold struct {
	Keep Copy
	Drop []Copy
}

// FoldPlan separates confirmed folds from the number of ambiguous components.
type FoldPlan struct {
	Folds     []Fold
	Ambiguous int
}

// FoldClusters returns only the confirmed folds. Duplicate ids count once.
func FoldClusters(ws []Copy) []Fold {
	folds, _ := FoldClustersCtx(context.Background(), ws)
	return folds
}

// FoldClustersCtx returns confirmed folds and stops when the context is canceled.
func FoldClustersCtx(ctx context.Context, ws []Copy) ([]Fold, error) {
	plan, err := PlanFolds(ctx, ws)
	return plan.Folds, err
}

// PlanFolds finds D146 connected components and checks the D427 fingerprint
// for every pair. A single mismatch leaves the entire component intact.
// Confirmed folds are ordered by the earliest member's start and id.
func PlanFolds(ctx context.Context, ws []Copy) (FoldPlan, error) {
	if err := ctx.Err(); err != nil {
		return FoldPlan{}, err
	}
	xs := slices.Clone(ws)
	slices.SortFunc(xs, func(a, b Copy) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	seen := make(map[uuid.UUID]bool, len(xs))
	xs = slices.DeleteFunc(xs, func(c Copy) bool {
		alreadySeen := seen[c.ID]
		seen[c.ID] = true
		return alreadySeen
	})

	parent := make([]int, len(xs))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		if parent[i] != i {
			parent[i] = find(parent[i])
		}
		return parent[i]
	}
	for i := range xs {
		if i%256 == 255 {
			if err := ctx.Err(); err != nil {
				return FoldPlan{}, err
			}
		}
		// Sorted by start: nothing after j can be within FoldTolerance of i's
		// start once j is not.
		for j := i + 1; j < len(xs) && xs[j].Start.Sub(xs[i].Start) <= FoldTolerance; j++ {
			if SameWorkout(xs[i], xs[j]) {
				if a, b := find(i), find(j); a != b {
					parent[max(a, b)] = min(a, b) // the root is the earliest member
				}
			}
		}
	}

	members := map[int][]Copy{}
	var roots []int
	for i := range xs {
		r := find(i)
		if _, ok := members[r]; !ok {
			roots = append(roots, r) // in start order, as i is
		}
		members[r] = append(members[r], xs[i])
	}
	var plan FoldPlan
	for _, r := range roots {
		m := members[r]
		if len(m) < 2 {
			continue
		}
		match, err := allMatchFingerprint(ctx, m)
		if err != nil {
			return FoldPlan{}, err
		}
		if !match {
			plan.Ambiguous++
			continue
		}
		keep := 0
		for k := 1; k < len(m); k++ {
			if newer(m[k], m[keep]) {
				keep = k
			}
		}
		f := Fold{Keep: m[keep]}
		for k, c := range m {
			if k != keep {
				f.Drop = append(f.Drop, c)
			}
		}
		plan.Folds = append(plan.Folds, f)
	}
	if err := ctx.Err(); err != nil {
		return FoldPlan{}, err
	}
	return plan, nil
}

// D146 components already share source and activity. The numeric tolerances
// still require a pairwise check.
func allMatchFingerprint(ctx context.Context, members []Copy) (bool, error) {
	for i, a := range members {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		for _, b := range members[i+1:] {
			if !timesWithin(a.Start, b.Start, FoldStartTolerance) || !timesWithin(a.End, b.End, FoldEndTolerance) ||
				!sameDistance(a.DistanceM, b.DistanceM) {
				return false, nil
			}
		}
	}
	return true, nil
}

func sameDistance(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Abs(*a-*b) <= FoldDistanceToleranceM
}

// newer: the higher CreatedAt, ties to the higher id.
func newer(a, b Copy) bool {
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c > 0
	}
	return bytes.Compare(a.ID[:], b.ID[:]) > 0
}

// Cross-source rule (U3, D147).
const (
	// OverlapNum and OverlapDen are the fraction (4/5, 80 %) of the shorter
	// recording that two recordings of different sources must overlap by to be
	// one workout. A
	// watch and a chest-strap app started a minute apart and stopped a minute
	// apart overlap by > 95 % on a 30-min run; an evening walk that only
	// touches the end of a run does not reach 80 %. Integers, so the boundary
	// is exact (no float rounding at 80 %).
	OverlapNum = 4
	// OverlapDen: see OverlapNum.
	OverlapDen = 5
	// MinOwnHR is how many heart-rate samples a recording's own source must
	// have written inside its window to "have heart rate": one sample is a
	// spot reading, two make a curve (Strain needs two points as well).
	MinOwnHR = 2
	// ActivityOther matches every activity: a source that does not know the
	// sport writes "other" (API.md → Workout.activity).
	ActivityOther = "other"
)

// CrossSourceMatch says whether a and b are one workout recorded by two
// sources: different sources, the same activity (or either is "other"), and
// an overlap of at least 80 % of the shorter one's duration. Workouts scoring
// created for a session and workouts without a positive duration never match.
func CrossSourceMatch(a, b model.Workout) bool {
	if a.ID == b.ID || a.Source == b.Source || a.Source == model.SessionSource || b.Source == model.SessionSource {
		return false
	}
	if a.Activity != b.Activity && a.Activity != ActivityOther && b.Activity != ActivityOther {
		return false
	}
	shorter := min(a.End.Sub(a.Start), b.End.Sub(b.Start))
	if shorter <= 0 {
		return false
	}
	overlap := minTime(a.End, b.End).Sub(maxTime(a.Start, b.Start))
	// overlap ≥ 4/5 · shorter, in nanoseconds: 5 · 10 years still fits an int64.
	return OverlapDen*int64(overlap) >= OverlapNum*int64(shorter)
}

// OwnSourceHR counts the heart-rate samples of w's own source that start
// inside w's window [Start, End] (End inclusive, as the workout's load window).
// hr is raw: before DedupSources, which would hand an hour to the denser
// source and so decide nothing between two overlapping recordings.
func OwnSourceHR(w model.Workout, hr []model.Sample) int {
	n := 0
	for _, s := range hr {
		if s.Source == w.Source && !s.Start.Before(w.Start) && !s.Start.After(w.End) {
			n++
		}
	}
	return n
}

// HasCrossSourceMatch says whether w matches any other workout of ws, so the
// caller loads heart rate only for the workouts the decision needs it for.
func HasCrossSourceMatch(w model.Workout, ws []model.Workout) bool {
	for _, x := range ws {
		if CrossSourceMatch(w, x) {
			return true
		}
	}
	return false
}

// CrossSourceDuplicates decides which recordings are hidden behind which
// primary. It returns duplicate id → primary id; primaries and workouts
// without a match are absent. ownHR is OwnSourceHR per workout id (missing
// counts as 0).
//
// The rank of a recording (U3b): a specific activity before "other" (it
// says what was done: a Watch "strength" workout and a tracker's "other" of the
// same hour keep the strength one, and a session can attach to it), then at
// least MinOwnHR samples of its own heart rate (the one that was worn), then
// the longer one, then the lower id. "other" still matches anything, but it can
// only be hidden behind a specific activity, never hide one; two "other"s rank
// by the rest. The
// best-ranked recording not yet decided becomes a primary and every undecided
// recording that matches it directly points at it; repeat. So every duplicate
// points at a primary (no chains), a primary is never a duplicate, and a
// recording is hidden only behind one it overlaps itself: a watch that split a
// run in two halves behind one long tracker recording hides both halves when
// the tracker ranks first, but when one half ranks first only the tracker is
// hidden behind it and the other half stays.
func CrossSourceDuplicates(ws []model.Workout, ownHR map[uuid.UUID]int) map[uuid.UUID]uuid.UUID {
	xs := slices.Clone(ws)
	xs = slices.DeleteFunc(xs, func(w model.Workout) bool { return !HasCrossSourceMatch(w, ws) })
	slices.SortFunc(xs, func(a, b model.Workout) int {
		if sa, sb := a.Activity != ActivityOther, b.Activity != ActivityOther; sa != sb {
			if sa {
				return -1
			}
			return 1
		}
		ha, hb := ownHR[a.ID] >= MinOwnHR, ownHR[b.ID] >= MinOwnHR
		if ha != hb {
			if ha {
				return -1
			}
			return 1
		}
		if da, db := a.End.Sub(a.Start), b.End.Sub(b.Start); da != db {
			return cmp.Compare(db, da) // longer first
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	xs = slices.CompactFunc(xs, func(a, b model.Workout) bool { return a.ID == b.ID })

	out := map[uuid.UUID]uuid.UUID{}
	decided := map[uuid.UUID]bool{}
	for i, p := range xs {
		if decided[p.ID] {
			continue
		}
		decided[p.ID] = true // p is a primary (or alone by now)
		for _, d := range xs[i+1:] {
			if !decided[d.ID] && CrossSourceMatch(p, d) {
				out[d.ID] = p.ID
				decided[d.ID] = true
			}
		}
	}
	return out
}

func timesWithin(a, b time.Time, tolerance time.Duration) bool {
	difference := a.Sub(b)
	return difference >= -tolerance && difference <= tolerance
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
