package model

import "testing"

func TestNamesCoachDecisions(t *testing.T) {
	if !NamesCoachDecisions("2026-12-17") || NamesCoachDecisions("2026-12-08") || NamesCoachDecisions("") {
		t.Fatal("the beta draft is the first policy to name the decision log")
	}
}

func TestCoachDecisionVersionsNameAthleteStatus(t *testing.T) {
	for _, version := range CoachDecisionPolicyVersions() {
		if !NamesAthleteStatus(version) {
			t.Fatal("a version naming the decision log must name athlete status")
		}
	}
}
