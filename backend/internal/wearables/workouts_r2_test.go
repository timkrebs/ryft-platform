package wearables

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Codex r2 F3 (#314): two strength recordings 08:00–09:00 and 08:04–09:04 that carry different Train sessions are
// within the duplicate heuristic's tolerances (start 4 min apart, same length). Train identity is checked first: they
// are two sessions, both ids survive in separate groups, and the overlap still counts once (the second keeps only
// its uncovered four minutes).
func TestReconcileNearCoincidentTrainSessionsKeepBothIDs(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	first, second := uuid.New(), uuid.New()
	a := Workout{Provider: HealthKit, ExternalID: "a", Sport: "strength", Start: start, End: start.Add(time.Hour), MuscularLoad: 20, SessionID: &first}
	b := Workout{Provider: HealthKit, ExternalID: "b", Sport: "strength", Start: start.Add(4 * time.Minute), End: start.Add(64 * time.Minute),
		MuscularLoad: 20, SessionID: &second}
	groups := map[uuid.UUID]int{}
	var minutes float64
	for _, w := range Reconcile([]Workout{a, b}) {
		m := w.Model()
		if m.SessionID == nil {
			t.Fatalf("a piece lost its Train session: %+v", m)
		}
		if g, ok := groups[*m.SessionID]; ok && g != m.ReconciliationGroup {
			t.Fatalf("one session in two groups: %+v", m)
		}
		groups[*m.SessionID] = m.ReconciliationGroup
		minutes += m.End.Sub(m.Start).Minutes()
	}
	if len(groups) != 2 || groups[first] == groups[second] {
		t.Fatalf("Train sessions after reconciliation: %v, want both ids in their own groups", groups)
	}
	if minutes != 64 {
		t.Fatalf("reconciled minutes %g, want 64 (the overlap counts once)", minutes)
	}
	// The same pair with one Train session stays one deduplicated recording (the heuristic still applies).
	b.SessionID = &first
	if got := Reconcile([]Workout{a, b}); len(got) != 1 {
		t.Fatalf("one Train session recorded twice: %d pieces, want 1", len(got))
	}
}
