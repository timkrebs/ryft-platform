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

// Once a policy names a data category, every later published policy must name
// it too. Every named version must have an English privacy page, including drafts.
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
		names                     func(string) bool
	}{
		{"profile body", profileBodyPolicyVersions, "2026-11-28", NamesProfileBody},
		{"athlete status", athleteStatusPolicyVersions, "2026-12-17", NamesAthleteStatus},
		{"coach decision log", coachDecisionPolicyVersions, "2026-12-17", NamesCoachDecisions},
		{"RYFT Age", ryftAgePolicyVersions, "2026-12-01", NamesRyftAge},
		{"sex in Strain", sexInStrainPolicyVersions, "2026-12-17", NamesSexInStrain},
		{"sex in coaching", sexInCoachingPolicyVersions, "2026-12-17", NamesSexInCoaching},
		{"hydration", hydrationPolicyVersions, "2026-12-08", NamesHydration},
		// Any route counts here: the route each version names is pinned in meal_photo_policy_test.go.
		{"meal photo AI", strings.Join(slices.Collect(maps.Keys(mealPhotoAIPolicies)), " "), "2026-12-08",
			func(v string) bool { _, listed := mealPhotoAIPolicies[v]; return listed }},
	} {
		t.Run(policy.category, func(t *testing.T) {
			if !policy.names(policy.first) || !policy.names("2026-12-17") {
				t.Errorf("the list must include its first naming policy %s and the beta draft", policy.first)
			}
			for _, v := range strings.Fields(policy.versions) {
				if _, err := os.Stat("../../../web/content/legal/en/privacy/" + v + ".mdx"); err != nil {
					t.Errorf("named privacy policy %s has no page: %v", v, err)
				}
			}
			for _, v := range published {
				if v >= policy.first && !policy.names(v) {
					t.Errorf("published privacy policy %s missing from the code list", v)
				}
			}
		})
	}
}

// The Strain sex is read from the profile, so a version naming it must name profile body data too. The beta draft is the first naming version.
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
// profile body data too. The beta draft is the first naming version.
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
