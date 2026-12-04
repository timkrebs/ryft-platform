package model

import "testing"

func TestNamesCoachDecisionsEmpty(t *testing.T) {
	if len(CoachDecisionPolicyVersions()) != 0 || NamesCoachDecisions("") || NamesCoachDecisions("2026-12-03") {
		t.Fatal("the current privacy texts do not name the decision log")
	}
}

func TestCoachDecisionVersionsNameAthleteStatus(t *testing.T) {
	for _, version := range CoachDecisionPolicyVersions() {
		if !NamesAthleteStatus(version) {
			t.Fatal("a version naming the decision log must name athlete status")
		}
	}
}
