package energy

import "testing"

// Mifflin MD, St Jeor ST et al. (1990), Am J Clin Nutr 51:241: REE = 10 × kg + 6.25 × cm − 5 × age + 5 (men),
// − 161 (women). Pinned in the metrics audit (RFT-173, part C). The value for an unspecified sex (−78, the
// midpoint) is RYFT's own and deliberately not pinned here (findings-c-nutrition.md).
func TestMifflinStJeorMatchesTheSource(t *testing.T) {
	cases := []struct {
		kg, cm float64
		age    int
		sex    string
		want   float64
	}{
		// 700 + 1112.5 − 180 + 5
		{70, 178, 36, "male", 1637.5},
		// 600 + 1031.25 − 150 − 161
		{60, 165, 30, "female", 1320.25},
		// Not an adult, no mass, no height: no estimate.
		{70, 178, 17, "male", 0},
		{0, 178, 36, "male", 0},
		{70, 0, 36, "female", 0},
	}
	for _, c := range cases {
		if got := MifflinStJeor(c.kg, c.cm, c.age, c.sex); got != c.want {
			t.Fatalf("MifflinStJeor(%v, %v, %d, %q) = %v, want %v", c.kg, c.cm, c.age, c.sex, got, c.want)
		}
	}
}
