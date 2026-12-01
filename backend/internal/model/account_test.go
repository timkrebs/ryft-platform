package model

import (
	"encoding/json"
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
// it too, and a code gate may only name published versions.
func TestSensitivePolicyVersionsMatchPublishedPrivacy(t *testing.T) {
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
		{"athlete status", athleteStatusPolicyVersions, "", NamesAthleteStatus},
		{"RYFT Age", ryftAgePolicyVersions, "2026-12-01", NamesRyftAge},
	} {
		t.Run(policy.category, func(t *testing.T) {
			versions := strings.Fields(policy.versions)
			first := policy.first
			if first == "" {
				if len(versions) == 0 {
					return
				}
				first = slices.Min(versions)
			}
			if !slices.Contains(published, first) {
				t.Errorf("first naming privacy policy %s has no published text", first)
			}
			for _, v := range versions {
				if !slices.Contains(published, v) {
					t.Errorf("named privacy policy %s has no published text", v)
				}
			}
			for _, v := range published {
				if v >= first && !policy.names(v) {
					t.Errorf("published privacy policy %s missing from the code list", v)
				}
			}
		})
	}
}

func TestRyftAgePoliciesNameProfileBody(t *testing.T) {
	for _, version := range RyftAgePolicyVersions() {
		if !NamesProfileBody(version) {
			t.Errorf("RYFT Age policy %s must also cover profile body", version)
		}
	}
}
