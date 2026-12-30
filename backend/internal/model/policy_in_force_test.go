package model

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestPrivacyPolicyInForce(t *testing.T) {
	const configPath = "../../../deploy/run/config.env"
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^PRIVACY_POLICY_VERSION=(\d{4}-\d{2}-\d{2})$`).FindSubmatch(config)
	if match == nil {
		t.Fatalf("%s is missing PRIVACY_POLICY_VERSION=YYYY-MM-DD", configPath)
	}
	version := string(match[1])
	// Before PRIVACY_POLICY_VERSION moves to 2026-12-31: the erasure after a withdrawal that its §8 promises (PR #432,
	// D442) must be on main, and #462's garminConnectionPolicyVersions gets 2026-12-31 only if that text's Garmin
	// section still matches (D478).
	if version != "2026-12-17" {
		t.Fatalf("privacy policy in force = %s, want 2026-12-17 (D440)", version)
	}
	data, err := os.ReadFile("../../../web/content/legal/privacy-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(published, version) {
		t.Fatalf("privacy policy in force %s is missing from privacy-versions.json", version)
	}

	for _, feature := range []struct {
		name  string
		names func(string) bool
		want  bool
	}{
		{"profile body", NamesProfileBody, true},
		{"athlete status", NamesAthleteStatus, true},
		{"RYFT Age (including heart-zone minutes)", NamesRyftAge, true},
		{"sex in Strain", NamesSexInStrain, true},
		{"training import", NamesTrainImport, false},
		{"food diary", NamesFoodDiary, false},
		{"direct connections", NamesDirectConnections, false},
		{"coach brief", NamesCoachBrief, false},
		{"coach decisions", NamesCoachDecisions, false},
		{"nutrition pilot", NamesNutritionPilot, false},
		{"sex in coaching", NamesSexInCoaching, false},
		{"hydration", NamesHydration, false},
		{"public meal photos", NamesMealPhotoPublic, false},
		{"meal-photo AI on Anthropic", func(v string) bool { return NamesMealPhotoAI(v, MealPhotoRouteAnthropic) }, false},
		{"meal-photo AI on Vertex", func(v string) bool { return NamesMealPhotoAI(v, MealPhotoRouteVertex) }, false},
	} {
		if feature.names(version) != feature.want {
			verb := "does not name"
			if feature.want {
				verb = "names"
			}
			t.Errorf("the text in force (D440) %s %s; changing it needs a new privacy version", verb, feature.name)
		}
	}

	// The 2026-12-31 draft (D478) is the 2026-12-23 draft plus the manual food diary. It is not published yet:
	// web/scripts/lib/policy.mjs requires the last entry of privacy-versions.json to equal PRIVACY_POLICY_VERSION,
	// so it joins that list only with the config change that puts it in force.
	const draft = "2026-12-31"
	if slices.Contains(published, draft) {
		t.Errorf("draft %s is in privacy-versions.json; publishing it moves PRIVACY_POLICY_VERSION too (D478)", draft)
	}
	for _, feature := range []struct {
		name  string
		names func(string) bool
		want  bool
	}{
		{"food diary", NamesFoodDiary, true},
		{"hydration", NamesHydration, true},
		{"training import", NamesTrainImport, true},
		{"profile body", NamesProfileBody, true},
		{"athlete status", NamesAthleteStatus, true},
		{"RYFT Age (including heart-zone minutes)", NamesRyftAge, true},
		{"sex in Strain", NamesSexInStrain, true},
		// On main there is no Garmin list (D455, PR #462): the chain's merge decides 12-31's direct connections.
		{"direct connections", NamesDirectConnections, false},
		{"coach brief", NamesCoachBrief, false},
		{"coach decisions", NamesCoachDecisions, false},
		{"nutrition pilot", NamesNutritionPilot, false},
		{"sex in coaching", NamesSexInCoaching, false},
		{"public meal photos", NamesMealPhotoPublic, false},
		{"meal-photo AI on Anthropic", func(v string) bool { return NamesMealPhotoAI(v, MealPhotoRouteAnthropic) }, false},
		{"meal-photo AI on Vertex", func(v string) bool { return NamesMealPhotoAI(v, MealPhotoRouteVertex) }, false},
	} {
		if feature.names(draft) != feature.want {
			verb := "must not name"
			if feature.want {
				verb = "must name"
			}
			t.Errorf("the %s draft (D478) %s %s: its text decides, change both together", draft, verb, feature.name)
		}
	}

	// Keep the scope of every earlier published grant, including 2026-12-08,
	// which names all three uses the policy in force leaves out.
	for _, earlier := range published {
		if earlier >= version {
			continue
		}
		for _, feature := range []struct {
			name, first string
			names       func(string) bool
		}{
			{"food diary", "2026-11-26", NamesFoodDiary},
			{"hydration", "2026-12-08", NamesHydration},
			{"training import", "2026-10-26", NamesTrainImport},
		} {
			if got, want := feature.names(earlier), earlier >= feature.first; got != want {
				t.Errorf("published grant %s names %s = %t, want %t", earlier, feature.name, got, want)
			}
		}
	}
}
