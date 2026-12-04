package coach

import (
	"testing"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// R1 (code review of the Codex r1 round on #324): the guardrail's period tracking reads the latest GREEN day of
// the brief's 14-day window, so a GREEN day without a brief of its own still ends a period.
func TestLastGreen(t *testing.T) {
	at := func(states map[int]string) [14]model.Availability {
		var w [14]model.Availability
		for i, s := range states {
			w[i] = model.Availability{State: s}
		}
		return w
	}
	green, yellow, unknown := periodization.AvailabilityGreen, periodization.AvailabilityYellow, periodization.AvailabilityUnknown
	for _, tc := range []struct {
		name   string
		window [14]model.Availability
		want   string
	}{
		{"none", at(map[int]string{0: yellow, 13: unknown}), ""},
		{"the served day itself", at(map[int]string{13: green}), "2027-01-20"},
		{"the first day of the window", at(map[int]string{0: green, 5: yellow}), "2027-01-07"},
		{"the latest of two", at(map[int]string{2: green, 9: green, 12: unknown}), "2027-01-16"},
	} {
		if got := LastGreen("2027-01-20", tc.window); got != tc.want {
			t.Errorf("%s: LastGreen = %q, want %q", tc.name, got, tc.want)
		}
	}
}
