package aigateway

import "testing"

func TestSpendRatio(t *testing.T) {
	for _, tc := range []struct {
		name    string
		spend   uint64
		ceiling int64
		ratio   float64
		high    bool
	}{
		{"empty month", 0, 1000, 0, false},
		{"below threshold", 799, 1000, .799, false},
		{"at threshold", 800, 1000, .8, true},
		{"at ceiling", 1000, 1000, 1, true},
		{"over ceiling", 1200, 1000, 1.2, true},
		{"closed ceiling", 1000, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ratio, high := SpendRatio(tc.spend, tc.ceiling)
			if ratio != tc.ratio || high != tc.high {
				t.Errorf("SpendRatio(%d, %d) = %g, %t; want %g, %t", tc.spend, tc.ceiling, ratio, high, tc.ratio, tc.high)
			}
		})
	}
}
