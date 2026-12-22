package model

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// Pins the exact-match list behind both gates (D306, D307, D315): 2026-11-28 names the
// profile body data and the new HealthKit types; earlier versions and prefixes do not.
func TestNamesProfileBody(t *testing.T) {
	for version, want := range map[string]bool{
		"2026-11-28":  true,
		"2026-12-01":  true,
		"2026-12-08":  true,
		"2026-12-17":  true,
		"2026-12-23":  true,
		"2026-11-26":  false,
		"2026-10-26":  false,
		"":            false,
		"2026-11-2":   false,
		" 2026-11-28": false,
	} {
		if got := NamesProfileBody(version); got != want {
			t.Errorf("NamesProfileBody(%q) = %v, want %v", version, got, want)
		}
	}
}

// Pin which categories the two beta texts name: 2026-12-17 (D433) and 2026-12-23, which adds the training
// import, hydration and the Garmin connection to it (D458). Every listed version must have an English privacy page, including drafts.
func TestSensitivePolicyVersionsMatchPrivacyPages(t *testing.T) {
	data, err := os.ReadFile("../../../web/content/legal/privacy-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []struct {
		category, versions, first string
		in1217, in1223            bool
		names                     func(string) bool
	}{
		{"profile body", profileBodyPolicyVersions, "2026-11-28", true, true, NamesProfileBody},
		{"athlete status", athleteStatusPolicyVersions, "2026-12-17", true, true, NamesAthleteStatus},
		{"coach decision log", coachDecisionPolicyVersions, "", false, false, NamesCoachDecisions},
		{"RYFT Age", ryftAgePolicyVersions, "2026-12-01", true, true, NamesRyftAge},
		{"sex in Strain", sexInStrainPolicyVersions, "2026-12-17", true, true, NamesSexInStrain},
		{"nutrition pilot", nutritionPilotPolicyVersions, "", false, false, NamesNutritionPilot},
		{"sex in coaching", sexInCoachingPolicyVersions, "", false, false, NamesSexInCoaching},
		{"hydration", hydrationPolicyVersions, "2026-12-08", false, true, NamesHydration},
		// D455/D458: Garmin is named first by 2026-12-23.
		{"Garmin connection", garminConnectionPolicyVersions, "2026-12-23", false, true, NamesGarminConnection},
		// Any route counts here: the route each version names is pinned in meal_photo_policy_test.go.
		{"meal photo AI", strings.Join(slices.Collect(maps.Keys(mealPhotoAIPolicies)), " "), "2026-12-08", false, false,
			func(v string) bool { _, listed := mealPhotoAIPolicies[v]; return listed }},
	} {
		t.Run(policy.category, func(t *testing.T) {
			pinned := map[string]bool{"2026-12-17": policy.in1217, "2026-12-23": policy.in1223}
			for v, want := range pinned {
				if got := policy.names(v); got != want {
					t.Errorf("%s names it = %t, want %t", v, got, want)
				}
			}
			for _, v := range strings.Fields(policy.versions) {
				if _, err := os.Stat("../../../web/content/legal/en/privacy/" + v + ".mdx"); err != nil {
					t.Errorf("named privacy policy %s has no page: %v", v, err)
				}
			}
			for _, v := range published {
				// The beta texts are pinned above; any other published version must decide.
				_, isPinned := pinned[v]
				if policy.first != "" && v >= policy.first && !isPinned && !policy.names(v) {
					t.Errorf("published privacy policy %s missing from the code list", v)
				}
			}
		})
	}
}

func TestBetaScopeNamingListsMatchPublishedVersions(t *testing.T) {
	data, err := os.ReadFile("../../../web/content/legal/privacy-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		use, first string
		listed     []string
		names      func(string) bool
		leftOut    []string // published texts that do not describe the use
	}{
		{"train import", "2026-10-26", strings.Fields(trainImportPolicyVersions), NamesTrainImport, []string{"2026-12-17"}},
		{"food diary", "2026-11-26", strings.Fields(foodDiaryPolicyVersions), NamesFoodDiary, []string{"2026-12-17", "2026-12-23"}},
		{"direct connections", "2026-12-01", strings.Fields(directConnectionPolicyVersions), NamesDirectConnections, []string{"2026-12-17", "2026-12-23"}},
		{"daily coach brief", "", strings.Fields(coachBriefPolicyVersions), NamesCoachBrief, []string{"2026-12-17", "2026-12-23"}},
	} {
		t.Run(tc.use, func(t *testing.T) {
			var want []string
			for _, version := range published {
				listed := version >= tc.first && !slices.Contains(tc.leftOut, version)
				if listed {
					want = append(want, version)
				}
				if tc.names(version) != listed {
					t.Errorf("unexpected naming for published version %s", version)
				}
			}
			if !slices.Equal(tc.listed, want) {
				t.Errorf("listed %v, want %v", tc.listed, want)
			}
			for _, version := range append([]string{"2027-01-01", ""}, tc.leftOut...) {
				if tc.names(version) {
					t.Errorf("unlisted version %q admitted", version)
				}
			}
		})
	}
}

// The Strain sex is read from the profile, so a version naming it must name profile body data too.
func TestSexInStrainPoliciesNameProfileBody(t *testing.T) {
	for _, version := range strings.Fields(sexInStrainPolicyVersions) {
		if !NamesProfileBody(version) {
			t.Errorf("sex-in-Strain policy %s must also cover profile body", version)
		}
	}
	for _, version := range []string{"2026-10-26", "2026-11-28", "2026-12-01", "2026-12-08", "", "x"} {
		if NamesSexInStrain(version) {
			t.Errorf("NamesSexInStrain(%q) = true, but this privacy text does not name it", version)
		}
	}
}

// Coaching's sex gate is its own list (D357, D375): naming sex for Strain does not cover resting energy, workout
// physiology or energy availability. The coaching sex is read from the profile, so a version that names it must name
// profile body data too.
func TestSexInCoachingPoliciesNameProfileBody(t *testing.T) {
	for _, version := range strings.Fields(sexInCoachingPolicyVersions) {
		if !NamesProfileBody(version) {
			t.Errorf("sex-in-coaching policy %s must also cover profile body", version)
		}
	}
	for _, version := range []string{"2026-10-26", "2026-11-28", "2026-12-01", "2026-12-08", "", "x"} {
		if NamesSexInCoaching(version) {
			t.Errorf("NamesSexInCoaching(%q) = true, but this privacy text does not name it", version)
		}
	}
}

func TestRyftAgePoliciesNameProfileBody(t *testing.T) {
	for _, version := range RyftAgePolicyVersions() {
		if !NamesProfileBody(version) {
			t.Errorf("RYFT Age policy %s must also cover profile body", version)
		}
	}
}

func TestConnectionPolicyByProvider(t *testing.T) {
	if !slices.Equal(GarminConnectionPolicyVersions(), []string{"2026-12-23"}) {
		t.Errorf("unexpected Garmin policies: %v", GarminConnectionPolicyVersions())
	}
	for _, tc := range []struct {
		version       string
		garmin, other bool
	}{
		{"2026-12-23", true, false},
		{"2026-12-22", false, false}, // withdrawn before publication (D458)
		{"2026-12-17", false, false},
		{"2026-12-08", false, true},
		{"2026-12-01", false, true},
		{"", false, false},
		{"2027-01-01", false, false},
	} {
		if NamesGarminConnection(tc.version) != tc.garmin || NamesAnyConnection(tc.version) != (tc.garmin || tc.other) {
			t.Errorf("unexpected connection scope for %q", tc.version)
		}
		for provider, want := range map[string]bool{"garmin": tc.garmin, "suunto": tc.other, "fake": tc.other} {
			if NamesConnection(provider, tc.version) != want {
				t.Errorf("NamesConnection(%q, %q) should be %t", provider, tc.version, want)
			}
		}
	}
}
