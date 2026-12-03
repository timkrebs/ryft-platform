package wearables

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Codex r1 F6 (#314): overlap trimming is not session identity. Two recordings of the same sport that carry
// different Train sessions are cut around each other (the overlap counts once) but never share a reconciliation
// group, so the budget keeps their refuel windows apart.
func TestReconcileKeepsDifferentTrainSessionsInSeparateGroups(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	first, second := uuid.New(), uuid.New()
	groups := func(t *testing.T, input ...Workout) []int {
		t.Helper()
		var out []int
		for _, w := range Reconcile(input) {
			g := w.Model().ReconciliationGroup
			if g == 0 {
				t.Fatalf("a reconciled piece has no group: %+v", w)
			}
			out = append(out, g)
		}
		return out
	}
	strength := func(id string, from, to time.Duration, session *uuid.UUID) Workout {
		return Workout{Provider: HealthKit, ExternalID: id, Sport: "strength", Start: start.Add(from), End: start.Add(to), SessionID: session}
	}
	t.Run("distinct session ids, one minute of overlap", func(t *testing.T) {
		got := Reconcile([]Workout{strength("a", 0, 60*time.Minute, &first), strength("b", 59*time.Minute, 119*time.Minute, &second)})
		if len(got) != 2 || !got[1].Start.Equal(start.Add(60*time.Minute)) {
			t.Fatalf("the overlap should be trimmed from the second: %+v", got)
		}
		if g := groups(t, strength("a", 0, 60*time.Minute, &first), strength("b", 59*time.Minute, 119*time.Minute, &second)); g[0] == g[1] {
			t.Fatalf("two Train sessions share group %v", g)
		}
	})
	t.Run("the same session id is one session", func(t *testing.T) {
		if g := groups(t, strength("a", 0, 60*time.Minute, &first), strength("b", 59*time.Minute, 119*time.Minute, &first)); g[0] != g[1] {
			t.Fatalf("one Train session split in two files: groups %v", g)
		}
	})
	t.Run("a recording without a session joins the other (D355)", func(t *testing.T) {
		if g := groups(t, strength("a", 0, 60*time.Minute, &first), strength("b", 59*time.Minute, 119*time.Minute, nil)); g[0] != g[1] {
			t.Fatalf("an unlinked recording cut around a session: groups %v", g)
		}
	})
	t.Run("an unlinked recording does not bridge two sessions", func(t *testing.T) {
		// The 90-minute unlinked one is chosen first; the first session is cut against it and joins it; the second
		// session is cut against it too but carries another id than the group it would join.
		g := groups(t,
			strength("middle", 30*time.Minute, 120*time.Minute, nil),
			strength("a", 0, 60*time.Minute, &first),
			strength("c", 90*time.Minute, 150*time.Minute, &second))
		if len(g) != 3 || g[0] != g[1] || g[1] == g[2] {
			t.Fatalf("want the first two pieces in one group and the second session apart, got %v", g)
		}
	})
}
