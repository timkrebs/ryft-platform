package flags

import (
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

var (
	alice = uuid.MustParse("11111111-2222-3333-4444-555555555555")
	bob   = uuid.MustParse("00000000-0000-0000-0000-000000000001")
)

// The bucket is part of the contract with operations (a rollout must not
// reshuffle who has a flag), so its values are pinned; docs/API.md → Remote
// config gives the same formula (checked there with Python's hashlib).
func TestBucketIsPinned(t *testing.T) {
	for _, c := range []struct {
		user uuid.UUID
		key  string
		want int
	}{
		{alice, "today.redesign", 88}, {alice, "push.enabled", 66}, {alice, "train.enabled", 70},
		{bob, "today.redesign", 87}, {bob, "push.enabled", 14}, {bob, "train.enabled", 93},
	} {
		if got := Bucket(c.user, c.key); got != c.want {
			t.Errorf("Bucket(%s, %s) = %d, want %d", c.user, c.key, got, c.want)
		}
	}
}

func TestBucketSpreadsUsers(t *testing.T) {
	var counts [100]int
	for k := 0; k < 20000; k++ {
		counts[Bucket(uuid.New(), "push.enabled")]++
	}
	for b, n := range counts {
		if n < 120 || n > 290 { // 200 expected per bucket
			t.Fatalf("bucket %d has %d of 20000 users", b, n)
		}
	}
	if Bucket(alice, "push.enabled") == Bucket(alice, "today.redesign") && Bucket(bob, "push.enabled") == Bucket(bob, "today.redesign") {
		t.Fatal("buckets must differ between flags")
	}
}

func TestOn(t *testing.T) {
	f := model.FeatureFlag{Key: "today.redesign", Enabled: true}
	if On(f, alice) {
		t.Fatal("0 %: off")
	}
	f.AllowUserIDs = []uuid.UUID{alice}
	if !On(f, alice) || On(f, bob) {
		t.Fatal("the allow-list turns it on for alice only")
	}
	f.RolloutPct = 100
	if !On(f, bob) {
		t.Fatal("100 %: on for everyone")
	}
	f.RolloutPct = Bucket(bob, f.Key) // bob's bucket is not below it
	if On(f, bob) {
		t.Fatal("rollout_pct is exclusive of the user's own bucket")
	}
	f.RolloutPct++
	if !On(f, bob) {
		t.Fatal("one more percent includes bob")
	}
	f.Enabled = false
	if On(f, alice) || On(f, bob) {
		t.Fatal("disabled: off for everyone, the allow-list included")
	}
}

func TestEvaluateAndKeys(t *testing.T) {
	got := Evaluate([]model.FeatureFlag{{Key: "train.enabled", Enabled: true, RolloutPct: 100},
		{Key: "coach.enabled", Enabled: false, RolloutPct: 100}}, alice)
	if len(got) != 2 || !got["train.enabled"] || got["coach.enabled"] {
		t.Fatalf("evaluate: %v", got)
	}
	for k, want := range map[string]bool{"train.enabled": true, "sleep.planner": true, "a.b_c.d2": true,
		"train": false, "Train.enabled": false, ".x": false, "x.": false, "x..y": false, "x.1y": false,
		"x-y.z": false, "a." + string(make([]byte, 70)): false} {
		if ValidKey(k) != want {
			t.Errorf("ValidKey(%q) = %v", k, !want)
		}
	}
}

// Enabled is On for the flag with that key; a flag that does not exist is off (an operator
// who deletes train.import turns the import off, not on).
func TestEnabled(t *testing.T) {
	tester, other := uuid.New(), uuid.New()
	all := []model.FeatureFlag{
		{Key: "train.import", Enabled: true, RolloutPct: 0, AllowUserIDs: []uuid.UUID{tester}},
		{Key: "push.enabled", Enabled: true, RolloutPct: 100},
	}
	if !Enabled(all, "train.import", tester) || Enabled(all, "train.import", other) {
		t.Fatal("the allow-list decides at 0 %")
	}
	if Enabled(all, "coach.enabled", tester) || Enabled(nil, "train.import", tester) {
		t.Fatal("a missing flag is off")
	}
	all[0].Enabled = false
	if Enabled(all, "train.import", tester) {
		t.Fatal("disabled is off, the allow-list too")
	}
}

func TestMealPhotoRecognitionRollout(t *testing.T) {
	f := model.FeatureFlag{Key: model.FlagNutritionRecognition, Enabled: true, RolloutPct: Bucket(bob, model.FlagNutritionRecognition),
		AllowUserIDs: []uuid.UUID{alice}}
	for _, tc := range []struct {
		name    string
		user    uuid.UUID
		enabled bool
		extra   int
		want    bool
	}{
		{"outside rollout", bob, true, 0, false},
		{"inside rollout", bob, true, 1, true},
		{"listed", alice, true, 0, true},
		{"disabled", alice, false, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.Enabled = tc.enabled
			f.RolloutPct = Bucket(bob, f.Key) + tc.extra
			all := []model.FeatureFlag{f}
			if got := On(f, tc.user); got != tc.want {
				t.Errorf("On = %t, want %t", got, tc.want)
			}
			if got := Enabled(all, f.Key, tc.user); got != tc.want {
				t.Errorf("Enabled = %t, want %t", got, tc.want)
			}
			if got := Evaluate(all, tc.user)[f.Key]; got != tc.want {
				t.Errorf("Evaluate = %t, want %t", got, tc.want)
			}
		})
	}
}

// D481 and D483: GPS and recording have separate allow-lists. Neither accepts a percentage.
func TestActivitiesGPSIgnoresRollout(t *testing.T) {
	for _, key := range []string{model.FlagActivitiesGPSWalking, model.FlagActivitiesGPSRunning} {
		t.Run(key, func(t *testing.T) {
			f := model.FeatureFlag{Key: key, Enabled: true, RolloutPct: 100, AllowUserIDs: []uuid.UUID{alice}}
			if !AllowListOnly(key) {
				t.Fatal("not allow-list-only")
			}
			if On(f, bob) || Enabled([]model.FeatureFlag{f}, key, bob) || Evaluate([]model.FeatureFlag{f}, bob)[key] {
				t.Error("rollout 100 turned it on for an unlisted account")
			}
			if !On(f, alice) {
				t.Error("off for a listed account")
			}
		})
	}
	for _, key := range []string{model.FlagActivitiesRecording, model.FlagActivitiesManual} {
		pilot := model.FeatureFlag{Key: key, Enabled: true, RolloutPct: 100}
		if !Pilot(key) || !AllowListOnly(key) || On(pilot, bob) {
			t.Errorf("%s must ignore a stored rollout", key)
		}
		pilot.AllowUserIDs = []uuid.UUID{alice}
		enabled := Evaluate([]model.FeatureFlag{pilot}, alice)
		if !enabled[key] || enabled[model.FlagActivitiesGPSWalking] || enabled[model.FlagActivitiesGPSRunning] {
			t.Errorf("%s enabled GPS or failed to admit the pilot", key)
		}
	}
}

// D483: a pilot key is on only for the single account its row lists; a percentage, a second id (even the same id
// twice) or a disabled row is off for everyone.
func TestPilotKeysSingleAccount(t *testing.T) {
	for _, key := range PilotKeys {
		if !Pilot(key) || !AllowListOnly(key) {
			t.Fatalf("%s: Pilot %v, AllowListOnly %v, want both", key, Pilot(key), AllowListOnly(key))
		}
		for _, c := range []struct {
			name         string
			enabled      bool
			pct          int
			ids          []uuid.UUID
			wantA, wantB bool
		}{
			{"rollout 100, empty list", true, 100, []uuid.UUID{}, false, false},
			{"exactly A", true, 0, []uuid.UUID{alice}, true, false},
			{"exactly A with an old percentage", true, 100, []uuid.UUID{alice}, true, false},
			{"A and B", true, 0, []uuid.UUID{alice, bob}, false, false},
			{"A twice", true, 0, []uuid.UUID{alice, alice}, false, false},
			{"disabled A", false, 0, []uuid.UUID{alice}, false, false},
		} {
			f := model.FeatureFlag{Key: key, Enabled: c.enabled, RolloutPct: c.pct, AllowUserIDs: c.ids}
			all := []model.FeatureFlag{f}
			for _, u := range []struct {
				id   uuid.UUID
				name string
				want bool
			}{{alice, "A", c.wantA}, {bob, "B", c.wantB}} {
				if got := On(f, u.id); got != u.want {
					t.Errorf("%s %s: On(%s) = %v, want %v", key, c.name, u.name, got, u.want)
				}
				if got := Enabled(all, key, u.id); got != u.want {
					t.Errorf("%s %s: Enabled(%s) = %v, want %v", key, c.name, u.name, got, u.want)
				}
				if got := Evaluate(all, u.id)[key]; got != u.want {
					t.Errorf("%s %s: Evaluate(%s) = %v, want %v", key, c.name, u.name, got, u.want)
				}
			}
		}
	}
	if len(PilotKeys) != 4 {
		t.Fatalf("PilotKeys = %v, want the four of D483", PilotKeys)
	}
}

// D483 changes only the four pilot keys: the others keep their allow-list and rollout semantics.
func TestNonPilotKeysUnchanged(t *testing.T) {
	two := []uuid.UUID{alice, bob}
	for _, c := range []struct {
		f            model.FeatureFlag
		wantA, wantB bool
	}{
		{model.FeatureFlag{Key: model.FlagPlusEnabled, Enabled: true, RolloutPct: 100}, true, true},
		{model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: two}, true, true},
		{model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, RolloutPct: 100}, true, true},
		{model.FeatureFlag{Key: model.FlagConnectGarmin, Enabled: true, RolloutPct: 100, AllowUserIDs: []uuid.UUID{alice}}, true, false},
		{model.FeatureFlag{Key: "today.redesign", Enabled: true, AllowUserIDs: two}, true, true},
		{model.FeatureFlag{Key: "push.enabled", Enabled: true, RolloutPct: Bucket(bob, "push.enabled") + 1}, false, true},
	} {
		if Pilot(c.f.Key) {
			t.Fatalf("%s is not a pilot key", c.f.Key)
		}
		if got := On(c.f, alice); got != c.wantA {
			t.Errorf("%+v: On(A) = %v, want %v", c.f, got, c.wantA)
		}
		if got := On(c.f, bob); got != c.wantB {
			t.Errorf("%+v: On(B) = %v, want %v", c.f, got, c.wantB)
		}
	}
}

func TestConnectGarminIgnoresRollout(t *testing.T) {
	f := model.FeatureFlag{Key: "connect.garmin", Enabled: true, RolloutPct: 100, AllowUserIDs: []uuid.UUID{alice}}
	if On(f, bob) || !On(f, alice) {
		t.Fatal("only explicit accounts may connect")
	}
}
