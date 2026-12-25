package config

import (
	"strings"
	"testing"
)

func TestCompareBuild(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"20261224", "20261224.0", 0},
		{"20261224.101500", "20261224.101500", 0},
		{"20261201.080000", "20261210.000000", -1},
		{"20261220.000000", "20261210.000000", 1},
		{"1.2.3", "1.2.3.0", 0},
		{"1.2", "1.10", -1}, // whole numbers, not text
		{"1.02", "1.2", 0},  // leading zeros count for nothing
		{"9", "10", -1},
		{"99999999999999999999", "1", 1}, // longer than an int64, no overflow
		{"0.0.0.1", "0", 1},
	} {
		if got := CompareBuild(c.a, c.b); got != c.want {
			t.Errorf("CompareBuild(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := CompareBuild(c.b, c.a); got != -c.want {
			t.Errorf("CompareBuild(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

// Absent is no minimum; a malformed value is no minimum too, with one error each that names the variable and
// never the value; nothing refuses a start.
func TestLoadAppMinBuild(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	m, errs := LoadAppMinBuild(env(nil))
	if m != (AppMinBuild{}) || len(errs) != 0 {
		t.Fatalf("unset: %+v %v", m, errs)
	}
	m, errs = LoadAppMinBuild(env(map[string]string{"APP_MIN_BUILD_SOFT": " 20261220.000000 ", "APP_MIN_BUILD_HARD": "20261210"}))
	if m != (AppMinBuild{Soft: "20261220.000000", Hard: "20261210"}) || len(errs) != 0 {
		t.Fatalf("set: %+v %v", m, errs)
	}
	for _, bad := range []string{"v1.2", "1.2.3.4.5", "1..2", "1.2-beta", strings.Repeat("1", 25), "'20261210'"} {
		m, errs = LoadAppMinBuild(env(map[string]string{"APP_MIN_BUILD_SOFT": "20261220", "APP_MIN_BUILD_HARD": bad}))
		if m != (AppMinBuild{Soft: "20261220"}) || len(errs) != 1 {
			t.Errorf("%q: %+v %v", bad, m, errs)
			continue
		}
		if msg := errs[0].Error(); !strings.Contains(msg, "APP_MIN_BUILD_HARD") || strings.Contains(msg, bad) {
			t.Errorf("%q: error %q", bad, msg)
		}
	}
}
