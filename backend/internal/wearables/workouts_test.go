package wearables

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
)

func TestReconcileSensorPriorityAndOverlap(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	fit := Workout{Provider: GarminFIT, ExternalID: "1", Sport: "cycling", Start: start, End: start.Add(time.Hour), WorkKJ: 500}
	apple := Workout{Provider: HealthKit, ExternalID: "mirror", Sport: "biking", Start: start.Add(2 * time.Minute), End: start.Add(62 * time.Minute),
		Bundle: "com.garmin.connect.mobile", RawKcal: 1000}
	tail := Workout{Provider: Manual, ExternalID: "tail", Sport: "cycling", Start: start.Add(45 * time.Minute), End: start.Add(75 * time.Minute), RawKcal: 300}
	got := Reconcile([]Workout{apple, tail, fit})
	if len(got) != 2 || got[0].Provider != GarminFIT || got[0].WorkKJ != 500 || !got[1].Start.Equal(fit.End) || got[1].Seconds() != 900 || got[1].RawKcal != 150 {
		t.Fatalf("reconcile: %+v", got)
	}
}

func TestFITAndPartnerNotification(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	session := mesgdef.Session{StartTime: start, Timestamp: start.Add(time.Hour), Sport: typedef.SportCycling,
		TotalTimerTime: 3600000, TotalElapsedTime: 3600000, TotalWork: 600000, NormalizedPower: 220, ThresholdPower: 250}
	var sample bytes.Buffer
	if err := encoder.New(&sample).Encode(&proto.FIT{Messages: []proto.Message{session.ToMesg(nil)}}); err != nil {
		t.Fatal(err)
	}
	fit, err := DecodeFIT(context.Background(), "suunto", "session1", 3600, &sample)
	if err != nil || len(fit) != 1 || fit[0].WorkKJ != 600 || fit[0].NormalizedPower != 220 || fit[0].Priority() != 1 {
		t.Fatalf("FIT: %+v %v", fit, err)
	}
	body := []byte("username=suunto-account&workoutid=session1")
	secret := "fixture-token"
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	if !Signed(body, hex.EncodeToString(mac.Sum(nil)), secret) || Signed(body, "deadbeef", secret) {
		t.Fatal("signature check")
	}
	ds, err := DecodeDelivery("suunto", body)
	if err != nil || len(ds) != 1 || ds[0].RemoteID != "session1" {
		t.Fatalf("Suunto: %+v %v", ds, err)
	}
	garmin := []byte(`{"activities":[{"userId":"account","activityId":71,"startTimeInSeconds":1795507200,"durationInSeconds":900,"activityType":"cycling"}],"activityFiles":[{"userId":"account","activityId":71,"callbackURL":"https://unused.invalid/"}]}`)
	ds, err = DecodeDelivery("garmin", garmin)
	if err != nil || len(ds) != 2 || ds[0].Workouts[0].ExternalID != "71" || ds[1].RemoteID != "71" {
		t.Fatalf("Garmin: %+v %v", ds, err)
	}
}

func TestWorkoutModelCarriesTrainFacts(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	id := uuid.New()
	w := Workout{Provider: Manual, ExternalID: "session", Sport: "strength", Start: start, End: start.Add(time.Hour),
		MuscularLoad: 13, SessionID: &id}
	preferred := Workout{Provider: HealthKit, ExternalID: "watch", Sport: "strength", Start: start, End: w.End}
	got := Reconcile([]Workout{w, preferred})
	if len(got) != 1 || got[0].ExternalID != preferred.ExternalID {
		t.Fatalf("reconciled workouts: %+v", got)
	}
	for _, tc := range []struct {
		w    Workout
		load float64
	}{{w, 13}, {got[0], 13}, {got[0].Slice(start, start.Add(30*time.Minute)), 6.5}} {
		m := tc.w.Model()
		if m.MuscularLoad == nil || *m.MuscularLoad != tc.load || m.SessionID == nil || *m.SessionID != id {
			t.Fatalf("missing or incorrect Train facts: %+v", m)
		}
	}
	with, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	w.MuscularLoad, w.SessionID = 0, nil
	without, err := json.Marshal(w)
	if err != nil || !bytes.Equal(with, without) {
		t.Fatalf("Train facts changed the partner JSON: %v", err)
	}
}

// Review of D345: a piece keeps its share of the load (strain from TRIMP × share, so the same load rate), and a
// partner copy that wins deduplication takes the dropped copy's strain.
func TestReconcileSlicesAndCarriesStrain(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	// TRIMP of strain 8 is −80·ln(13/21) = 38.37; half of it is strain 21·(1 − (13/21)^0.5) = 4.48.
	walk := Workout{Provider: HealthKit, ExternalID: "walk", Sport: "walking", Start: start, End: start.Add(2 * time.Hour), Strain: 8}
	fit := Workout{Provider: GarminFIT, ExternalID: "fit", Sport: "walking", Start: start, End: start.Add(time.Hour)}
	got := Reconcile([]Workout{walk, fit})
	if len(got) != 2 || got[1].Strain < 4.47 || got[1].Strain > 4.49 {
		t.Fatalf("sliced strain: %+v", got)
	}
	ride := Workout{Provider: HealthKit, ExternalID: "ride", Sport: "cycling", Start: start, End: start.Add(2 * time.Hour), Strain: 14}
	file := Workout{Provider: GarminFIT, ExternalID: "file", Sport: "cycling", Start: start, End: start.Add(2 * time.Hour), WorkKJ: 900}
	got = Reconcile([]Workout{ride, file})
	if len(got) != 1 || got[0].Provider != GarminFIT || got[0].Strain != 14 || got[0].WorkKJ != 900 {
		t.Fatalf("carried strain: %+v", got)
	}
}

// Review (M2, D346): a measured strain of 0 stays a measurement through the model, slicing and the transfer from a
// dropped copy to the partner file that replaces it; an unmeasured strain stays nil.
func TestMeasuredZeroStrainSurvives(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	measuredZero := Workout{Provider: HealthKit, ExternalID: "easy", Sport: "walking", Start: start, End: start.Add(150 * time.Minute),
		AvgHR: 95, Strain: 0, StrainKnown: true}
	missing := measuredZero
	missing.StrainKnown = false
	if m := missing.Model(); m.Strain != nil {
		t.Fatalf("a missing strain became %v", *m.Strain)
	}
	if m := measuredZero.Model(); m.Strain == nil || *m.Strain != 0 {
		t.Fatalf("a measured zero was dropped: %v", m.Strain)
	}
	if m := measuredZero.Slice(start, start.Add(time.Hour)).Model(); m.Strain == nil || *m.Strain != 0 {
		t.Fatalf("a slice dropped the measured zero: %v", m.Strain)
	}
	fit := Workout{Provider: GarminFIT, ExternalID: "fit", Sport: "walking", Start: start, End: start.Add(150 * time.Minute)}
	got := Reconcile([]Workout{measuredZero, fit})
	if len(got) != 1 || got[0].Provider != GarminFIT {
		t.Fatalf("reconciled: %+v", got)
	}
	if m := got[0].Model(); m.Strain == nil || *m.Strain != 0 {
		t.Fatalf("the partner file lost the dropped copy's measured zero: %v", m.Strain)
	}
	// Unknown intensity would give this 150-minute workout 75 weighted minutes.
	m := got[0].Model()
	strain := score.N2R(score.N2RInput{Profile: model.N2RProfile{BodyMassKG: 70},
		Start: start, End: start.Add(24 * time.Hour), Workouts: []model.Workout{m}}).Budget.Strain
	if m.AvgHR != nil || strain != "low" {
		t.Fatalf("partner without HR should keep zero load, got HR %v and tier %q", m.AvgHR, strain)
	}
	// A partner file that a better recording covers in part keeps the measurement on its remaining piece.
	apple := Workout{Provider: HealthKit, ExternalID: "ride", Sport: "cycling", Start: start, End: start.Add(90 * time.Minute),
		AvgHR: 100, Strain: 0, StrainKnown: true}
	power := Workout{Provider: GarminFIT, ExternalID: "power", Sport: "cycling", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), WorkKJ: 500}
	suunto := Workout{Provider: SuuntoFIT, ExternalID: "suunto", Sport: "cycling", Start: start, End: start.Add(90 * time.Minute)}
	var pieces int
	for _, piece := range Reconcile([]Workout{apple, power, suunto}) {
		if piece.ExternalID != suunto.ExternalID {
			continue
		}
		pieces++
		if m := piece.Model(); m.Strain == nil || *m.Strain != 0 {
			t.Fatalf("a piece lost the measured zero: %+v", piece)
		}
	}
	if pieces != 1 {
		t.Fatalf("the partner file should keep one piece, kept %d", pieces)
	}
}

// D355: the group is the session, not the file. A recording cut around another one of the same sport shares its
// group (the D345 M1 split: a FIT file over the first hour of a longer Apple run leaves a touching tail, which
// must not become a zero-gap turnaround); recordings that never overlap keep their own.
func TestReconciliationGroupFollowsSessionThroughModel(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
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
	apple := Workout{Provider: HealthKit, ExternalID: "run", Sport: "running", Start: start, End: start.Add(122 * time.Minute)}
	t.Run("FIT head and Apple tail", func(t *testing.T) {
		head := Workout{Provider: GarminFIT, ExternalID: "head", Sport: "running", Start: start, End: start.Add(61 * time.Minute)}
		if g := groups(t, apple, head); len(g) != 2 || g[0] != g[1] {
			t.Fatalf("want two pieces of one session, got groups %v", g)
		}
	})
	t.Run("a 30-minute cover in the middle", func(t *testing.T) {
		cover := Workout{Provider: GarminFIT, ExternalID: "cover", Sport: "running", Start: start.Add(45 * time.Minute), End: start.Add(75 * time.Minute)}
		if g := groups(t, apple, cover); len(g) != 3 || g[0] != g[1] || g[1] != g[2] {
			t.Fatalf("want three pieces of one session, got groups %v", g)
		}
	})
	t.Run("two runs a minute apart", func(t *testing.T) {
		first := Workout{Provider: HealthKit, ExternalID: "a", Sport: "running", Start: start, End: start.Add(61 * time.Minute)}
		second := Workout{Provider: HealthKit, ExternalID: "b", Sport: "running", Start: start.Add(62 * time.Minute), End: start.Add(123 * time.Minute)}
		if g := groups(t, first, second); len(g) != 2 || g[0] == g[1] {
			t.Fatalf("want two sessions, got groups %v", g)
		}
	})
}
