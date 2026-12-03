package score

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/wearables"
)

func reconciledModel(in ...wearables.Workout) []model.Workout {
	var work []model.Workout
	for _, w := range wearables.Reconcile(in) {
		work = append(work, w.Model())
	}
	return work
}

// Codex r1 F6 (#314): two separate 60-minute strength sessions that overlap by a minute carry distinct Train session
// ids. Reconcile trims the overlap (the minute counts once) but they are two sessions: two refuel windows, and the
// first one a quick turnaround because the second also qualifies. Joined into one 119-minute session they opened one
// standard window (35 g instead of 371 g) and a "high" tier instead of "ultra".
func TestOverlappingTrainSessionsKeepTheirRefuelWindows(t *testing.T) {
	a := wearables.Workout{Provider: wearables.HealthKit, ExternalID: "a", Sport: "strength",
		Start: atHour(7), End: atHour(8), MuscularLoad: 20, SessionID: ptrUUID(uuid.New())}
	b := wearables.Workout{Provider: wearables.HealthKit, ExternalID: "b", Sport: "strength",
		Start: atHour(7).Add(59 * time.Minute), End: atHour(7).Add(119 * time.Minute), MuscularLoad: 20, SessionID: ptrUUID(uuid.New())}
	work := reconciledModel(a, b)
	if len(work) != 2 || !work[1].Start.Equal(a.End) {
		t.Fatalf("want the first session and the second one trimmed to start where it ends, got %+v", work)
	}
	got, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000, work, n2rDay, atHour(24))
	if len(windows) != 2 || got.Strain != "ultra" {
		t.Fatalf("two Train sessions: want two windows and the ultra tier of a turnaround, got %+v, %v", got, windows)
	}
	// The first window is the quick 4 h one (1.2 g/kg/h = 4.8 g/kg), the second the standard 0.5 g/kg.
	expectNear(t, "refuel allowance", got.CarbAllowance, 70*(4.8+0.5))
}

// The D345/D355 case beside it: one session cut around by its own copy (a FIT head over the first hour of a longer
// Apple recording, here both carrying the same Train session) stays one session with one window. Each piece alone
// would qualify, so splitting it would show as a turnaround and a second window.
func TestSameTrainSessionHeadAndTailStayOneSession(t *testing.T) {
	id := ptrUUID(uuid.New())
	apple := wearables.Workout{Provider: wearables.HealthKit, ExternalID: "run", Sport: "strength",
		Start: atHour(7), End: atHour(7).Add(122 * time.Minute), MuscularLoad: 40, SessionID: id}
	head := wearables.Workout{Provider: wearables.GarminFIT, ExternalID: "head", Sport: "strength",
		Start: atHour(7), End: atHour(7).Add(61 * time.Minute), MuscularLoad: 20, SessionID: id}
	work := reconciledModel(apple, head)
	if len(work) != 2 {
		t.Fatalf("want the FIT head and the Apple tail, got %+v", work)
	}
	got, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000, work, n2rDay, atHour(24))
	if len(windows) != 1 || got.Strain == "ultra" {
		t.Fatalf("one session: want one window and no turnaround, got %+v, %v", got, windows)
	}
	expectNear(t, "refuel allowance", got.CarbAllowance, 35)
}

// The D345 run, pinned to its exact allowance (105 g, one window at 1.5 g/kg) beside the Train cases above.
func TestReconciledHeadAndTailAllowance(t *testing.T) {
	apple := wearables.Workout{Provider: wearables.HealthKit, ExternalID: "run", Sport: "running",
		Start: atHour(7), End: atHour(7).Add(122 * time.Minute), AvgHR: 150, Strain: 14}
	head := wearables.Workout{Provider: wearables.GarminFIT, ExternalID: "head", Sport: "running",
		Start: atHour(7), End: atHour(7).Add(61 * time.Minute), AvgHR: 150}
	got, windows, _ := workoutBudget(model.N2RProfile{BodyMassKG: 70}, 2000, reconciledModel(apple, head), n2rDay, atHour(24))
	if len(windows) != 1 {
		t.Fatalf("one run: want one window, got %v", windows)
	}
	expectNear(t, "refuel allowance", got.CarbAllowance, 105)
}

// joinSessions also refuses to merge pieces of one group that carry different Train sessions: a group can still
// reach it with two ids (pieces from stores that stamp the session after reconciliation).
func TestJoinSessionsKeepsDifferentTrainSessionsApart(t *testing.T) {
	first, second := ptrUUID(uuid.New()), ptrUUID(uuid.New())
	work := []model.Workout{
		{Activity: "strength", Start: atHour(7), End: atHour(8), SessionID: first, ReconciliationGroup: 1},
		{Activity: "strength", Start: atHour(8), End: atHour(9), SessionID: second, ReconciliationGroup: 1},
		{Activity: "strength", Start: atHour(9), End: atHour(10), ReconciliationGroup: 1},
	}
	sessions := joinSessions(work)
	// The third has no id: it joins the session it touches (the second).
	if len(sessions) != 2 || !sessions[1].End.Equal(atHour(10)) || *sessions[1].SessionID != *second {
		t.Fatalf("sessions: %+v", sessions)
	}
}

func ptrUUID(id uuid.UUID) *uuid.UUID { return &id }
