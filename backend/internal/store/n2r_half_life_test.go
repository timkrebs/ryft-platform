package store

import "testing"

// Provenance of a saved half-life comes from the row's own version, never from today's enrolment or setting: a
// 1.0.0 or unversioned row may hold the retired coaching value, whatever the account is now (review M5), and only a
// verified version's snapshot survives a live refresh (D375).
func TestKeptN2RHalfLifeByRecordedProvenance(t *testing.T) {
	v100, v110, v120 := "1.0.0", "1.1.0", "1.2.0"
	for _, tc := range []struct {
		name    string
		saved   float64
		version *string
		rebuild bool
		want    float64
	}{
		{"unversioned row after unenrolment from coaching", 7, nil, false, 0},
		{"1.0.0 row after unenrolment from coaching", 7, &v100, false, 0},
		{"1.0.0 row after an explicit setting was added", 6.125, &v100, false, 0},
		{"1.1.0 row may come from partial pairs: no snapshot (D375)", 6.125, &v110, false, 0},
		{"1.1.0 row in a rebuild is relearned", 6.125, &v110, true, 0},
		{"1.2.0 row keeps its snapshot", 6.125, &v120, false, 6.125},
		{"1.2.0 row in a rebuild is relearned", 6.125, &v120, true, 0},
		{"no saved night", 0, nil, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := keptN2RHalfLife(tc.saved, tc.version, tc.rebuild); got != tc.want {
				t.Fatalf("kept half-life %g, want %g", got, tc.want)
			}
		})
	}
}
