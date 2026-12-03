package store

import (
	"slices"
	"testing"

	"github.com/timkrebs/ryft/internal/periodization"
)

// X3: one COACH_GUARDRAIL alert per period. A period starts on a YELLOW or RED day and only a GREEN
// day ends it; UNKNOWN (and missing) days preserve it. These tests walk a user through a sequence of
// daily availability states the way the notify service does (scoring.GuardrailPeriod over the last 14
// days, then ClaimGuardrail) and compare the days that claimed with the days that should have.

const (
	gpGreen   = periodization.AvailabilityGreen
	gpYellow  = periodization.AvailabilityYellow
	gpRed     = periodization.AvailabilityRed
	gpUnknown = periodization.AvailabilityUnknown
)

// guardrailWalk replays one account's days in order. Day i of total lies total-i days before today by
// the database clock, so every claim sits in the past and the dates match the rig's.
type guardrailWalk struct {
	t       *testing.T
	r       coachLogRig
	total   int
	states  []string
	claimed []int
}

func newGuardrailWalk(t *testing.T, total int) *guardrailWalk {
	t.Helper()
	return &guardrailWalk{t: t, r: newCoachLogRig(t), total: total}
}

func (w *guardrailWalk) date(day int) string { return w.r.date(w.total - day) }

// advance appends the next day's availability and lets observe react to it.
func (w *guardrailWalk) advance(state string) {
	w.t.Helper()
	day := len(w.states)
	if day >= w.total {
		w.t.Fatalf("walk of %d days advanced past its end", w.total)
	}
	w.states = append(w.states, state)
	w.observe(day, state)
}

// period replicates scoring.GuardrailPeriod (the store cannot import scoring) over the 14 days ending
// on day, missing days as "": the first active day since the last GREEN, and whether no GREEN was seen.
func (w *guardrailWalk) period(day int) (sinceDay int, open bool) {
	start := day - 13
	at := func(i int) string {
		if d := start + i; d >= 0 && d <= day {
			return w.states[d]
		}
		return ""
	}
	since := 13
	for i := since; i >= 0; i-- {
		switch at(i) {
		case gpGreen:
			return start + since, false
		case gpYellow, gpRed:
			since = i
		}
	}
	return start + since, true
}

// observe is the per-day hook. Today it only claims on a YELLOW or RED day, exactly as notify does.
//
// FIXER: the period tracking belongs here for the days the guardrail path never sees today: a GREEN
// day (the period ended) and an UNKNOWN or missing day (the period is preserved). Call the new store
// method for those states from the marked spot; the YELLOW/RED branch may change to whatever the new
// ClaimGuardrail signature needs.
func (w *guardrailWalk) observe(day int, state string) {
	w.t.Helper()
	switch state {
	case gpYellow, gpRed:
		sinceDay, open := w.period(day)
		got, err := w.r.st.ClaimGuardrail(w.t.Context(), w.r.user, w.date(day), w.date(sinceDay), open, w.r.current())
		if err != nil {
			w.t.Fatal(err)
		}
		if got {
			w.claimed = append(w.claimed, day)
		}
	case gpGreen, gpUnknown:
		// FIXER: record the GREEN / UNKNOWN day here.
	}
}

func gpRepeat(state string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = state
	}
	return out
}

func (w *guardrailWalk) run(states []string) {
	w.t.Helper()
	for _, state := range states {
		w.advance(state)
	}
}

func TestGuardrailPeriodAcrossLongSequences(t *testing.T) {
	alternating := func(n int) []string { // YELLOW, RED, YELLOW, ... ending on RED for an even n
		out := make([]string, n)
		for i := range out {
			out[i] = gpYellow
			if i%2 == 1 {
				out[i] = gpRed
			}
		}
		return out
	}
	for _, tc := range []struct {
		name string
		days []string
		// pruneBeforeLast runs the retention job on the last day, before its claim.
		pruneBeforeLast bool
		want            []int
	}{
		{
			// X3: 62 days YELLOW/RED without a GREEN is one period. On the last day (RED) the open walk
			// cuts at day-60 and the day-0 claim lies 61 days back: it is forgotten and a second alert
			// goes out. Expected: the day-0 claim only.
			name: "61 continuous days of yellow and red stay one period", days: alternating(62), want: []int{0},
		},
		{
			// X3: the same, with PruneCoachLog on the last day before its claim: the day-0 claim is past
			// GuardrailClaimDays and deleted, and a pruned claim must not reopen a running period.
			name: "a pruned claim does not reopen a running period", days: alternating(62), pruneBeforeLast: true, want: []int{0},
		},
		{
			// X3: YELLOW, GREEN, 15 UNKNOWN, RED. The GREEN closed the first period, so the RED day is
			// a new one and alerts. Its walk (14 days, all UNKNOWN but today) has no GREEN and is open,
			// and the open lookback finds the pre-GREEN claim of day 0. Expected: days 0 and 17.
			name: "a green day closes the period even when it left the 14-day window",
			days: append(append([]string{gpYellow, gpGreen}, gpRepeat(gpUnknown, 15)...), gpRed), want: []int{0, 17},
		},
		{
			// X3: YELLOW, 15 UNKNOWN, RED, no GREEN anywhere. UNKNOWN preserves the period, so the RED
			// day is the same one and does not alert. Expected: day 0 only. Green on the current code
			// and must stay green.
			name: "unknown days preserve the period", days: append(append([]string{gpYellow}, gpRepeat(gpUnknown, 15)...), gpRed),
			want: []int{0},
		},
		{
			// X3 control: YELLOW, GREEN, 2 UNKNOWN, RED. The GREEN is inside the walk's window, a new
			// period starts on the RED day. Expected: days 0 and 4. Green on the current code.
			name: "a green day inside the window closes the period",
			days: []string{gpYellow, gpGreen, gpUnknown, gpUnknown, gpRed}, want: []int{0, 4},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newGuardrailWalk(t, len(tc.days))
			last := len(tc.days) - 1
			w.run(tc.days[:last])
			if tc.pruneBeforeLast {
				if err := w.r.st.PruneCoachLog(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			w.advance(tc.days[last])
			if !slices.Equal(w.claimed, tc.want) {
				t.Fatalf("claims on days %v, want %v", w.claimed, tc.want)
			}
		})
	}
}

// X3: withdrawal in the middle of a period erases the period's state. Days: YELLOW (claims),
// YELLOW (same period, no claim), then the consent is withdrawn and granted again, YELLOW, YELLOW.
// Withdrawal deletes the claim (the category says the user had a guardrail), and whatever the
// period tracking keeps must go with it: the first day after the new grant starts a new period and
// claims again, the next one does not. Expected: days 0 and 2. The walk's own history still shows
// the YELLOW days from before, as the daily scores do; only the guardrail's state is gone.
// Green on the current code (the claim row is the whole state) and must stay green.
func TestGuardrailPeriodStateErasedByWithdrawal(t *testing.T) {
	w := newGuardrailWalk(t, 4)
	w.run([]string{gpYellow, gpYellow})
	if err := w.r.st.RevokeConsent(t.Context(), w.r.user); err != nil {
		t.Fatal(err)
	}
	if n := w.r.count("notifications_sent"); n != 0 {
		t.Fatalf("withdrawal left %d claims", n)
	}
	w.r.grant("A")
	w.run([]string{gpYellow, gpYellow})
	if want := []int{0, 2}; !slices.Equal(w.claimed, want) {
		t.Fatalf("claims on days %v, want %v", w.claimed, want)
	}
}
