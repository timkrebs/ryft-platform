package model

import "testing"

// Pins the exact-match list behind both gates (D306, D307, D315): 2026-11-28 names the
// profile body data and the new HealthKit types; earlier versions and prefixes do not.
func TestNamesProfileBody(t *testing.T) {
	for version, want := range map[string]bool{
		"2026-11-28":  true,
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
