package scoring

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

func TestProfileEnums(t *testing.T) {
	for _, tt := range []struct {
		name  string
		valid func(string) bool
		good  []string
		bad   []string
	}{
		{"goal", ValidGoal, []string{"health", "endurance", "strength", "body_composition", "performance"}, []string{"", "Strength", "x"}},
		{"sex", ValidSex, []string{"female", "male", "unspecified"}, []string{"", "Female", "other"}},
	} {
		for _, v := range tt.good {
			if !tt.valid(v) {
				t.Errorf("valid %s rejected: %q", tt.name, v)
			}
		}
		for _, v := range tt.bad {
			if tt.valid(v) {
				t.Errorf("invalid %s accepted: %q", tt.name, v)
			}
		}
	}
}

func TestValidWeightKG(t *testing.T) {
	for _, tt := range []struct {
		kg   float64
		want bool
	}{
		{24.9, false}, {25, true}, {350, true}, {350.1, false},
		{math.NaN(), false}, {math.Inf(1), false}, {math.Inf(-1), false},
	} {
		if got := ValidWeightKG(tt.kg); got != tt.want {
			t.Errorf("ValidWeightKG(%v) = %v, want %v", tt.kg, got, tt.want)
		}
	}
}

func TestRoundWeightKG(t *testing.T) {
	for _, tt := range []struct{ kg, want float64 }{
		{25, 25}, {350, 350}, {64.45, 64.5}, {64.44, 64.4}, {78.25, 78.3}, {-78.25, -78.3},
	} {
		if got := RoundWeightKG(tt.kg); got != tt.want {
			t.Errorf("RoundWeightKG(%v) = %v, want %v", tt.kg, got, tt.want)
		}
	}
}

func TestCurrentWeighIn(t *testing.T) {
	older := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	newer := older.Add(24 * time.Hour)
	manual := WeighIn{64.45, model.WeightSourceManual, older}
	healthkit := WeighIn{78.25, model.WeightSourceHealthKit, older}
	newManual, newHealthKit := manual, healthkit
	newManual.MeasuredAt, newHealthKit.MeasuredAt = newer, newer
	for _, tt := range []struct {
		name              string
		manual, healthkit *WeighIn
		want              *WeighIn
	}{
		{"manual only", &manual, nil, &WeighIn{64.5, model.WeightSourceManual, older}},
		{"HealthKit only", nil, &healthkit, &WeighIn{78.3, model.WeightSourceHealthKit, older}},
		{"newer HealthKit", &manual, &newHealthKit, &WeighIn{78.3, model.WeightSourceHealthKit, newer}},
		{"newer manual", &newManual, &healthkit, &WeighIn{64.5, model.WeightSourceManual, newer}},
		{"tie", &manual, &healthkit, &WeighIn{64.5, model.WeightSourceManual, older}},
		{"neither", nil, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := CurrentWeighIn(tt.manual, tt.healthkit)
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("CurrentWeighIn = %+v, want %+v", got, tt.want)
			}
		})
	}
	if manual.KG != 64.45 || healthkit.KG != 78.25 || newManual.KG != 64.45 || newHealthKit.KG != 78.25 {
		t.Error("CurrentWeighIn changed an input")
	}
}

func TestNutritionGoalFor(t *testing.T) {
	for _, tt := range []struct {
		goal, want string
		cycling    bool
	}{
		{"health", "", false}, {"health", "", true},
		{"endurance", "MARATHON", false}, {"endurance", "CYCLING_RACE", true},
		{"strength", "HYPERTROPHY", false}, {"strength", "HYPERTROPHY", true},
		{"body_composition", "FAT_LOSS_RECOMP", false}, {"body_composition", "FAT_LOSS_RECOMP", true},
		{"performance", "", false}, {"performance", "", true},
		{"", "", false}, {"unknown", "", true},
	} {
		if got, ok := NutritionGoalFor(tt.goal, tt.cycling); got != tt.want || ok != (tt.want != "") {
			t.Errorf("NutritionGoalFor(%q, %v) = %q, %v, want %q, %v", tt.goal, tt.cycling, got, ok, tt.want, tt.want != "")
		}
	}
}

func TestDominantIsCycling(t *testing.T) {
	for _, activity := range []string{"cycling", "cycle", "indoorCycling", "road_biking", "mountain_bike", "biking", "ride"} {
		if !DominantIsCycling(map[string]float64{activity: 30, "running": 20}) {
			t.Errorf("%q should count as cycling", activity)
		}
	}
	for _, minutes := range []map[string]float64{
		{},
		{"running": 30, "cycling": 20},
		{"running": 30, "cycling": 30, "walking": 20},
		{"cycling": 30, "biking": 30},
	} {
		if DominantIsCycling(minutes) {
			t.Errorf("no unique cycling leader in %v", minutes)
		}
	}
}

// TestStrainSexNeedsSexInStrainConsent pins D310: both the policy in force and the grant must name sex as a Strain
// input. 2026-12-17 is the first published version to name it, 2026-12-23 keeps it. Other versions use the midpoint
// (S1: 60 min at 75 % of reserve, rest 60, max 190; and a 60-minute RPE 8 workout).
func TestStrainSexNeedsSexInStrainConsent(t *testing.T) {
	const inForce = "2026-12-23"
	start := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	const rhr, maxHR, runBPM = 60, 190, 157.5
	female := ptrTo("female")
	score := func(t *testing.T, sex *string, strain, rated float64) {
		t.Helper()
		if got := Strain(hrSeries(start, 60, runBPM), rhr, maxHR, sex).Score; got != strain {
			t.Errorf("S1 strain = %.1f, want %.1f", got, strain)
		}
		if got := math.Round(RatedWorkoutTRIMP(60, 8, sex)*10) / 10; got != rated {
			t.Errorf("60-minute RPE 8 TRIMP = %.1f, want %.1f", got, rated)
		}
	}
	data, err := os.ReadFile("../../../web/content/legal/privacy-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	namingVersions := 0
	for _, version := range published {
		namesSex := model.NamesSexInStrain(version)
		if namesSex {
			namingVersions++
		}
		t.Run("published "+version, func(t *testing.T) {
			sex := StrainSex(model.User{Sex: female, Consent: &model.Consent{PolicyVersion: version}}, version)
			if namesSex {
				if sex == nil || *sex != "female" {
					t.Fatalf("StrainSex did not read the female profile under naming policy %s", version)
				}
				score(t, sex, 15.3, 128.8)
				return
			}
			if sex != nil {
				t.Fatalf("StrainSex read the sex under %s, which does not name sex in Strain", version)
			}
			score(t, sex, 14.9, 123.1)
		})
	}
	if namingVersions == 0 || !model.NamesSexInStrain(inForce) {
		t.Fatalf("expected a published naming policy and %s to name sex in Strain", inForce)
	}
	t.Run("earlier grant under the policy in force", func(t *testing.T) {
		sex := StrainSex(model.User{Sex: female, Consent: &model.Consent{PolicyVersion: "2026-12-08"}}, inForce)
		if sex != nil {
			t.Fatal("StrainSex read the sex under the 2026-12-08 grant")
		}
		score(t, sex, 14.9, 123.1)
	})
	t.Run("no consent", func(t *testing.T) {
		score(t, StrainSex(model.User{Sex: female}, inForce), 14.9, 123.1)
	})

	// Exercise the remaining profile values with an injected naming policy.
	const naming = "2099-01-01"
	names := func(version string) bool { return version == naming }
	under := &model.Consent{PolicyVersion: naming}
	for _, tc := range []struct {
		name    string
		user    model.User
		strain  float64
		rated   float64
		wantSex bool
	}{
		{"female under a naming version", model.User{Sex: female, Consent: under}, 15.3, 128.8, true},
		{"male under a naming version", model.User{Sex: ptrTo("male"), Consent: under}, 14.4, 115.1, true},
		{"unspecified under a naming version", model.User{Sex: ptrTo("unspecified"), Consent: under}, 14.9, 123.1, true},
		{"unset sex under a naming version", model.User{Consent: under}, 14.9, 123.1, false},
		{"female under another version", model.User{Sex: female, Consent: &model.Consent{PolicyVersion: "2026-12-01"}}, 14.9, 123.1, false},
		{"female without consent", model.User{Sex: female}, 14.9, 123.1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sex := strainSexUnder(tc.user, names)
			if (sex != nil) != tc.wantSex {
				t.Fatalf("sex read = %v, want %v", sex != nil, tc.wantSex)
			}
			score(t, sex, tc.strain, tc.rated)
		})
	}
}

func TestEnginePolicyRollbackRescoresWithoutProfileSex(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := t.Context()
	const day = "2026-12-06"
	const draft = "2026-12-17"
	st.PrivacyPolicyVersion = "2026-12-08"
	if err := st.GrantConsent(ctx, user, draft, nil); err != nil {
		t.Fatal(err)
	}
	first, _ := time.Parse(time.DateOnly, day)
	seedSpan(t, st, user, first, 1)
	for i := range 60 {
		addSamples(t, st, user, day, model.SampleHeartRate, "count/min", 150, 12*time.Hour+time.Duration(i)*time.Minute)
	}
	score := func() float64 {
		t.Helper()
		row := scoresByDay(t, st, user, day, day)[day]
		if row.Strain == nil || *row.Strain == 0 {
			t.Fatal("fixture did not produce heart-rate Strain")
		}
		return *row.Strain
	}
	rescore := func() float64 {
		t.Helper()
		if err := engine.ComputeRangeChunk(ctx, user, day, day); err != nil {
			t.Fatal(err)
		}
		return score()
	}
	neutral := rescore()
	var patch model.UserPatch
	if err := json.Unmarshal([]byte(`{"sex":"female"}`), &patch); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, patch, nil); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDays(ctx, user, []string{day}); err != nil {
		t.Fatal(err)
	}
	if score() != neutral {
		t.Error("profile sex changed event scoring under the serving policy")
	}
	if rolledBack := rescore(); rolledBack != neutral {
		t.Error("profile sex changed the rescore under the serving policy")
	}
	st.PrivacyPolicyVersion = draft
	if rescore() == neutral {
		t.Error("fixture did not exercise sex weighting when the draft was in force")
	}
}

func TestStrainSexGrantForPersistence(t *testing.T) {
	const naming, older = "2026-12-17", "2026-12-08"
	for _, tc := range []struct {
		serving, granted, sex string
		weighted              bool
	}{
		{naming, naming, "female", true},
		{naming, naming, "male", true},
		{naming, naming, "unspecified", false},
		{naming, older, "female", false},
		{older, naming, "female", false},
		{naming, "", "female", false},
	} {
		u := model.User{Sex: &tc.sex}
		if tc.granted != "" {
			u.Consent = &model.Consent{ID: 8, PolicyVersion: tc.granted}
		}
		sex, grant := strainSexForScore(u, tc.serving)
		if tc.weighted && (sex != u.Sex || grant != u.Consent) || !tc.weighted && (sex != nil || grant != nil) {
			t.Errorf("serving %s, grant %s, sex %s: expected weighted %t", tc.serving, tc.granted, tc.sex, tc.weighted)
		}
	}
}
