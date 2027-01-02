package activities_test

import (
	"testing"

	"github.com/timkrebs/ryft/internal/activities"
	"github.com/timkrebs/ryft/internal/model"
)

// TestAllowed is design §2.1's write rule: manual → activities.manual; timer → activities.recording;
// gps → activities.recording ∧ activities.gps.<sport>, for walking and running only. Absent = off.
func TestAllowed(t *testing.T) {
	t.Parallel()
	m, r := model.FlagActivitiesManual, model.FlagActivitiesRecording
	gw, gr := model.FlagActivitiesGPSWalking, model.FlagActivitiesGPSRunning
	set := func(keys ...string) map[string]bool {
		f := map[string]bool{}
		for _, k := range keys {
			f[k] = true
		}
		return f
	}
	all := set(m, r, gw, gr)
	for _, tc := range []struct {
		input, sport string
		flags        map[string]bool
		want         bool
	}{
		{"manual", "padel", nil, false},
		{"manual", "padel", set(), false},
		{"manual", "padel", set(m), true},
		{"manual", "padel", map[string]bool{m: false}, false},
		{"manual", "padel", set(r, gw, gr), false},
		{"manual", "running", set(m), true},
		{"manual", "padel", set("sleep.manual"), false},
		{"timer", "yoga", set(r), true},
		{"timer", "yoga", set(m), false},
		{"timer", "yoga", set(gw, gr), false},
		{"timer", "running", set(r), true},
		{"timer", "kayaking", set(r), true}, // an unknown valid sport takes the timer
		{"gps", "walking", set(r), false},
		{"gps", "walking", set(gw), false},
		{"gps", "walking", set(r, gw), true},
		{"gps", "walking", set(r, gr), false},
		{"gps", "running", set(r, gr), true},
		{"gps", "running", set(r, gw), false},
		{"gps", "running", map[string]bool{r: true, gr: false}, false},
		{"gps", "running", map[string]bool{r: false, gr: true}, false},
		{"gps", "running", set(m, gw, gr), false},
		{"gps", "cycling", all, false},
		{"gps", "cycling", set(r, "activities.gps.cycling"), false},
		{"gps", "hiking", all, false},
		{"gps", "trail_running", all, false},
		{"gps", "indoor_running", all, false},
		{"gps", "", all, false},
		{"auto", "running", all, false},
		{"", "running", all, false},
		{"manual", "padel", all, true},
		{"timer", "padel", all, true},
	} {
		if got := activities.Allowed(tc.input, tc.sport, tc.flags); got != tc.want {
			t.Errorf("Allowed(%q, %q, %v) = %v, want %v", tc.input, tc.sport, tc.flags, got, tc.want)
		}
	}
}
