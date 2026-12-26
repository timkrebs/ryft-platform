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

// Pin the published grants independently of the narrowed draft. Every listed version
// must have an English privacy page, including drafts.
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
		draft                     bool
		names                     func(string) bool
	}{
		{"profile body", profileBodyPolicyVersions, "2026-11-28", true, NamesProfileBody},
		{"athlete status", athleteStatusPolicyVersions, "2026-12-17", true, NamesAthleteStatus},
		{"coach decision log", coachDecisionPolicyVersions, "", false, NamesCoachDecisions},
		{"RYFT Age", ryftAgePolicyVersions, "2026-12-01", true, NamesRyftAge},
		{"sex in Strain", sexInStrainPolicyVersions, "2026-12-17", true, NamesSexInStrain},
		{"nutrition pilot", nutritionPilotPolicyVersions, "", false, NamesNutritionPilot},
		{"sex in coaching", sexInCoachingPolicyVersions, "", false, NamesSexInCoaching},
		{"hydration", hydrationPolicyVersions, "2026-12-08", false, NamesHydration},
		// Any route counts here: the route each version names is pinned in meal_photo_policy_test.go.
		{"meal photo AI", strings.Join(slices.Collect(maps.Keys(mealPhotoAIPolicies)), " "), "2026-12-08", false,
			func(v string) bool { _, listed := mealPhotoAIPolicies[v]; return listed }},
	} {
		t.Run(policy.category, func(t *testing.T) {
			if got := policy.names("2026-12-17"); got != policy.draft {
				t.Errorf("draft naming = %t, want %t", got, policy.draft)
			}
			for _, v := range strings.Fields(policy.versions) {
				if _, err := os.Stat("../../../web/content/legal/en/privacy/" + v + ".mdx"); err != nil {
					t.Errorf("named privacy policy %s has no page: %v", v, err)
				}
			}
			for _, v := range published {
				if policy.first != "" && v >= policy.first && (policy.draft || v != "2026-12-17") && !policy.names(v) {
					// 2026-12-17 leaves hydration and the meal photo out (D433); any other published version must decide.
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
	}{
		{"train import", "2026-10-26", strings.Fields(trainImportPolicyVersions), NamesTrainImport},
		{"food diary", "2026-11-26", strings.Fields(foodDiaryPolicyVersions), NamesFoodDiary},
		{"direct connections", "2026-12-01", strings.Fields(directConnectionPolicyVersions), NamesDirectConnections},
		{"daily coach brief", "", strings.Fields(coachBriefPolicyVersions), NamesCoachBrief},
	} {
		t.Run(tc.use, func(t *testing.T) {
			var want []string
			for _, version := range published {
				listed := version >= tc.first && version != "2026-12-17"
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
			for _, version := range []string{"2026-12-17", "2027-01-01", ""} {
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

func TestConnectGate(t *testing.T) {
	const current = "2026-12-17"
	const garminText = "2026-12-23"
	named := DirectConnectionPolicyVersions()
	garmin := []string{garminText}
	// Each provider is named only by its own list (D455): Garmin by 2026-12-23, the others by the general list.
	for _, tc := range []struct {
		policy, provider                 string
		switchOn, account, preview, open bool
		want                             []string
	}{
		{current, "garmin", true, true, true, true, []string{current}},
		{current, "garmin", true, false, true, true, nil},
		{current, "garmin", false, true, false, false, nil},
		{current, "fake", true, true, false, false, nil},
		// 2026-12-08 no longer names Garmin: closed, and with the switch on a preview for the allow-listed account only.
		{"2026-12-08", "garmin", true, true, true, true, []string{"2026-12-08"}},
		{"2026-12-08", "garmin", true, false, true, true, nil},
		{"2026-12-08", "garmin", false, true, false, false, nil},
		{"2026-12-08", "garmin", false, false, false, false, nil},
		{"2026-12-08", "fake", false, false, false, true, named},
		// 2026-12-23 names Garmin itself: open for every account, no preview, whatever the switch.
		{garminText, "garmin", true, true, false, true, garmin},
		{garminText, "garmin", true, false, false, true, garmin},
		{garminText, "garmin", false, true, false, true, garmin},
		{garminText, "garmin", false, false, false, true, garmin},
		// ...and only Garmin: the general list does not hold it.
		{garminText, "fake", true, true, false, false, nil},
		{garminText, "fake", false, false, false, false, nil},
	} {
		g := ConnectGate{Policy: tc.policy, Preview: tc.switchOn}
		got := g.Versions(tc.provider, tc.account)
		if g.PreviewOn(tc.provider) != tc.preview || g.Open(tc.provider) != tc.open || (got == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
			t.Errorf("%+v: wrong gate, versions %v", tc, got)
		}
	}
	for kind, want := range map[string]bool{"sleep": true, "hrv": true, "deregistration": true, "permissions": true, "daily": false, "activity": false, "": false} {
		if (ConnectGate{}).PreviewKind(kind) != want {
			t.Errorf("wrong preview eligibility for %q", kind)
		}
	}
}
