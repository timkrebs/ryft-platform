package store

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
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
	// unobserved are days with no morning brief (no sync): their availability is in later windows only.
	unobserved map[int]bool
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
	if !w.unobserved[day] {
		w.observe(day, state)
	}
}

// lastGreen is the latest GREEN day of the 14-day window ending on day (coach.Result.LastGreen), "" for none.
func (w *guardrailWalk) lastGreen(day int) string {
	for d := day; d >= 0 && d > day-14; d-- {
		if w.states[d] == gpGreen {
			return w.date(d)
		}
	}
	return ""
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

// observe is the per-day hook, as notify's guardrailDelivery runs a morning: every day is observed
// (ObserveGuardrailPeriod: GREEN ends the period, UNKNOWN keeps it, a gap of more than 14 days drops it),
// and a YELLOW or RED day then claims (ClaimGuardrail, with the walk's period).
func (w *guardrailWalk) observe(day int, state string) {
	w.t.Helper()
	o := GuardrailObservation{Day: w.date(day), Availability: state, LastGreen: w.lastGreen(day)}
	if state == gpYellow || state == gpRed {
		sinceDay, open := w.period(day)
		o.Since, o.Open = w.date(sinceDay), open
	}
	if err := w.r.st.ObserveGuardrailPeriod(w.t.Context(), w.r.user, o, w.r.current()); err != nil {
		w.t.Fatal(err)
	}
	if o.Since == "" {
		return
	}
	got, err := w.r.st.ClaimGuardrail(w.t.Context(), w.r.user, o.Day, o.Since, o.Open, w.r.current())
	if err != nil {
		w.t.Fatal(err)
	}
	if got {
		w.claimed = append(w.claimed, day)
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
		unobserved      []int
		want            []int
	}{
		{
			// R1 (code review of the fix round): the GREEN day had no brief (no sync), the UNKNOWN days after it
			// did. Their windows hold the GREEN, so it still ends the period; the RED day is a new one.
			name:       "a green day without a brief of its own still closes the period",
			days:       append(append([]string{gpYellow, gpGreen}, gpRepeat(gpUnknown, 15)...), gpRed),
			unobserved: []int{1}, want: []int{0, 17},
		},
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
			w.unobserved = map[int]bool{}
			for _, day := range tc.unobserved {
				w.unobserved[day] = true
			}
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
	if n := w.r.count("coach_guardrail_periods"); n != 1 {
		t.Fatalf("the new grant's period is %d rows, want the one claimed on day 2", n)
	}
}

// GuardrailPeriodEnds is the rule both ClaimGuardrail and ObserveGuardrailPeriod apply; no database.
func TestGuardrailPeriodEnds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		claim string
		o     GuardrailObservation
		want  bool
	}{
		{"a green day ends it", "2027-01-10", GuardrailObservation{Day: "2027-01-12", Availability: gpGreen}, true},
		{"an unknown day keeps it", "2027-01-10", GuardrailObservation{Day: "2027-01-12", Availability: gpUnknown}, false},
		{"no availability keeps it", "2027-01-10", GuardrailObservation{Day: "2027-01-12"}, false},
		{"an active day with an open walk keeps it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-30", Availability: gpRed, Since: "2027-01-17", Open: true}, false},
		{"a walk that saw a green after the claim ends it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-20", Availability: gpYellow, Since: "2027-01-15"}, true},
		{"a walk that starts on the claim keeps it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-20", Availability: gpYellow, Since: "2027-01-10"}, false},
		{"a walk that starts before the claim keeps it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-12", Availability: gpYellow, Since: "2027-01-09"}, false},
		{"an unknown day whose window holds a green after the claim ends it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-14", Availability: gpUnknown, LastGreen: "2027-01-11"}, true},
		{"the claim day turned green by a later sync ends it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-12", Availability: gpUnknown, LastGreen: "2027-01-10"}, true},
		{"a green before the claim keeps it", "2027-01-10",
			GuardrailObservation{Day: "2027-01-14", Availability: gpUnknown, LastGreen: "2027-01-09"}, false},
	} {
		if got := GuardrailPeriodEnds(tc.claim, tc.o); got != tc.want {
			t.Errorf("%s: ends = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// X3: a period nobody observed for more than 14 days is dropped (the walk cannot bridge the gap), one
// observed 14 days ago is kept; the next claim then follows from that.
func TestObserveGuardrailPeriodDropsAGap(t *testing.T) {
	for _, tc := range []struct {
		seenBack int
		want     bool
	}{{14, false}, {15, true}} {
		r := newCoachLogRig(t)
		r.exec(`INSERT INTO coach_guardrail_periods (user_id,claimed_on,seen_on) VALUES ($1,$2,$3)`, r.user, r.date(30), r.date(tc.seenBack))
		o := GuardrailObservation{Day: r.date(0), Availability: gpRed, Since: r.date(0), Open: true}
		if err := r.st.ObserveGuardrailPeriod(t.Context(), r.user, o, r.current()); err != nil {
			t.Fatal(err)
		}
		got, err := r.st.ClaimGuardrail(t.Context(), r.user, o.Day, o.Since, o.Open, r.current())
		if err != nil || got != tc.want {
			t.Fatalf("seen %d days ago: claim = %t, %v, want %t", tc.seenBack, got, err, tc.want)
		}
	}
}

// X3: an observation without a grant (no availability) changes nothing.
func TestObserveGuardrailPeriodWithoutGrantChangesNothing(t *testing.T) {
	r := newCoachLogRig(t)
	r.exec(`INSERT INTO coach_guardrail_periods (user_id,claimed_on,seen_on) VALUES ($1,$2,$2)`, r.user, r.date(20))
	if err := r.st.ObserveGuardrailPeriod(t.Context(), r.user, GuardrailObservation{Day: r.date(0), Availability: gpGreen}, nil); err != nil {
		t.Fatal(err)
	}
	if r.count("coach_guardrail_periods") != 1 {
		t.Fatal("an observation without a grant changed the period")
	}
}

// X3 retention: a period unseen for GuardrailPeriodDays is kept (the zone's margin), an older one is pruned.
func TestPruneGuardrailPeriods(t *testing.T) {
	r := newCoachLogRig(t)
	other := uuid.New()
	r.exec(`INSERT INTO users (id,tz) VALUES ($1,'UTC')`, other)
	r.exec(`INSERT INTO coach_guardrail_periods (user_id,claimed_on,seen_on) VALUES ($1,$2,$2)`, r.user, r.date(GuardrailPeriodDays))
	r.exec(`INSERT INTO coach_guardrail_periods (user_id,claimed_on,seen_on) VALUES ($1,$2,$2)`, other, r.date(GuardrailPeriodDays+1))
	if err := r.st.PruneGuardrailPeriods(t.Context()); err != nil {
		t.Fatal(err)
	}
	var kept []uuid.UUID
	rows, err := r.db.Query(t.Context(), `SELECT user_id FROM coach_guardrail_periods`)
	if err == nil {
		kept, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	if err != nil || len(kept) != 1 || kept[0] != r.user {
		t.Fatalf("periods kept = %v (%v), want only the one seen %d days ago", kept, err, GuardrailPeriodDays)
	}
}

// X4: a claim given back (quiet hours began, or APNs could not be reached) takes the period it opened with it,
// so the next morning of the period claims and sends; a period claimed on another day stays.
func TestReleaseGuardrailClaimReleasesItsPeriod(t *testing.T) {
	r := newCoachLogRig(t)
	claim := func(back int, want bool) {
		t.Helper()
		got, err := r.st.ClaimGuardrail(t.Context(), r.user, r.date(back), r.date(back), true, r.current())
		if err != nil || got != want {
			t.Fatalf("claim %d days back = %t, %v, want %t", back, got, err, want)
		}
	}
	claim(1, true)
	if err := r.st.ReleaseNotification(t.Context(), r.user, r.date(1), model.NotifyCoachGuardrail); err != nil {
		t.Fatal(err)
	}
	if r.count("notifications_sent") != 0 || r.count("coach_guardrail_periods") != 0 {
		t.Fatal("the release left the claim or its period")
	}
	claim(0, true) // the next morning sends
	if err := r.st.ReleaseNotification(t.Context(), r.user, r.date(1), model.NotifyCoachGuardrail); err != nil {
		t.Fatal(err)
	}
	if r.count("notifications_sent") != 1 || r.count("coach_guardrail_periods") != 1 {
		t.Fatal("releasing another day's claim touched the running period")
	}
	claim(0, false)
}
