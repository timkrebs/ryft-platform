package connect

import "testing"

// D472: the shape line carries a coarse count, never the exact one.
func TestPointsBucket(t *testing.T) {
	for n, want := range map[int]string{
		0: "<100", 99: "<100", 100: "100-499", 499: "100-499", 500: "500-999", 999: "500-999",
		1000: "1000-1440", MaxSeriesRows: "1000-1440", MaxSeriesRows + 1: ">1440", 100000: ">1440",
	} {
		if got := PointsBucket(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}
