package coach

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// fakeDecisions is an in-memory DecisionStore that records every operation in order.
type fakeDecisions struct {
	pending    []store.CoachPending
	pendingErr error
	// fail maps an operation ("drop", "row", "outcome") to the error it returns.
	fail map[string]error

	through   string
	deadline  time.Time
	hasLimit  bool
	ops       []string
	decisions []model.CoachDecision
	outcomes  []model.CoachOutcome
	consents  []*model.Consent
	names     []func(string) bool
}

func (f *fakeDecisions) CoachPending(ctx context.Context, _ uuid.UUID, through string) ([]store.CoachPending, error) {
	f.through = through
	f.deadline, f.hasLimit = ctx.Deadline()
	return f.pending, f.pendingErr
}

func (f *fakeDecisions) DropExpiredCoachPending(_ context.Context, _ uuid.UUID, w store.CoachPending) error {
	f.ops = append(f.ops, "drop "+w.Kind+" "+w.Day)
	return f.fail["drop"]
}

func (f *fakeDecisions) WriteCoachDecision(_ context.Context, _ uuid.UUID, w store.CoachPending, grant *model.Consent, names func(string) bool, d model.CoachDecision) error {
	f.ops = append(f.ops, "row "+w.Day)
	f.consents, f.names = append(f.consents, grant), append(f.names, names)
	f.decisions = append(f.decisions, d)
	return f.fail["row"]
}

func (f *fakeDecisions) WriteCoachOutcome(_ context.Context, _ uuid.UUID, w store.CoachPending, grant *model.Consent, names func(string) bool, o model.CoachOutcome) error {
	f.ops = append(f.ops, "outcome "+w.Day)
	f.consents, f.names = append(f.consents, grant), append(f.names, names)
	f.outcomes = append(f.outcomes, o)
	return f.fail["outcome"]
}

func work(day, kind string) store.CoachPending {
	return store.CoachPending{Day: day, Kind: kind, GrantID: 7}
}

// drainFixture is dayFixture with the three days of the drain tests: yesterday's morning, today's, and the
// day before, each with its own strain, so an outcome taken from the wrong day's brief shows.
func drainFixture() (Coach, *fakeStore) {
	c, st := dayFixture()
	st.scores = []model.DailyScore{
		{Day: "2027-01-16", Recovery: ptr(50), WearableNight: true, Strain: ptr(3.0), ModelVersion: ptr("m-16")},
		{Day: testYesterday, Recovery: ptr(60), WearableNight: true, Strain: ptr(9.5), ModelVersion: ptr("m-17")},
		{Day: testToday, Recovery: ptr(72), WearableNight: true, BaselineDays: 14, ModelVersion: ptr("m-18")},
	}
	until := testYesterday
	st.periods = []model.StatusPeriod{{Status: "sick", From: "2027-01-17", Until: &until}}
	return c, st
}

func mornings(st *fakeStore) []string {
	var out []string
	for _, m := range st.morning {
		out = append(out, m.to)
	}
	return out
}

func TestDrainWithNothingPendingReadsNothing(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	dec := &fakeDecisions{}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if len(st.calls) != 0 || len(dec.ops) != 0 {
		t.Fatalf("store calls %v, operations %v, want none", st.calls, dec.ops)
	}
	if dec.through != testToday {
		t.Fatalf("pending asked through %q, want %q", dec.through, testToday)
	}
	if !dec.hasLimit || time.Until(dec.deadline) > 40*time.Second {
		t.Fatalf("the drain has no 40 second limit (deadline %v, limited %v)", dec.deadline, dec.hasLimit)
	}
}

func TestDrainPendingErrorIsReturned(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	boom := errors.New("pending down")
	dec := &fakeDecisions{pendingErr: boom, pending: []store.CoachPending{work(testYesterday, "row")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store's", err)
	}
	if len(st.calls) != 0 || len(dec.ops) != 0 {
		t.Fatal("work started after the pending read failed")
	}
}

func TestDrainMissingSubjectIsANoOp(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	st.fail = map[string]error{"CoachSubject": fmt.Errorf("read subject: %w", store.ErrNotFound)}
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "row"), work(testYesterday, "outcome")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatalf("a deleted account is not an error, got %v", err)
	}
	if len(dec.ops) != 0 || len(st.morning) != 0 {
		t.Fatalf("operations %v after the account was gone", dec.ops)
	}
}

func TestDrainSubjectErrorIsReturned(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	boom := errors.New("subject down")
	st.fail = map[string]error{"CoachSubject": boom}
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "row")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store's", err)
	}
	if len(dec.ops) != 0 {
		t.Fatal("work written after the subject read failed")
	}
}

func TestDrainInvalidTimezoneIsReturned(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	st.subject.TZ = "Mars/Olympus_Mons"
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "row")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err == nil {
		t.Fatal("an unknown time zone was accepted")
	}
	if len(dec.ops) != 0 {
		t.Fatal("work written for an account without a zone")
	}
}

func TestDrainDropsPendingOlderThanTheRetentionAndWritesNothing(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	// Retention keeps today and the 399 days before it: 400 local dates.
	oldest := civilDate(testToday).AddDate(0, 0, -(store.CoachHistoryDays - 1)).Format(dayLayout)
	expired := civilDate(oldest).AddDate(0, 0, -1).Format(dayLayout)
	dec := &fakeDecisions{pending: []store.CoachPending{work(expired, "row"), work(expired, "outcome")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	want := []string{"drop row " + expired, "drop outcome " + expired}
	if !slices.Equal(dec.ops, want) {
		t.Fatalf("operations %v, want %v", dec.ops, want)
	}
	if len(st.morning) != 0 || len(dec.decisions) != 0 || len(dec.outcomes) != 0 {
		t.Fatal("an expired day was assembled or written")
	}
}

func TestDrainRetentionBoundaryKeepsTheOldestDay(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	oldest := civilDate(testToday).AddDate(0, 0, -(store.CoachHistoryDays - 1)).Format(dayLayout)
	expired := civilDate(oldest).AddDate(0, 0, -1).Format(dayLayout)
	dec := &fakeDecisions{pending: []store.CoachPending{work(expired, "row"), work(oldest, "row")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if want := []string{"drop row " + expired, "row " + oldest}; !slices.Equal(dec.ops, want) {
		t.Fatalf("operations %v, want %v", dec.ops, want)
	}
}

func TestDrainRetentionIsCountedInTheAccountsTimezone(t *testing.T) {
	t.Parallel()
	// 20:00 UTC on the 18th is already the 19th in Auckland: the oldest kept date moves a day with it.
	now := time.Date(2027, 1, 18, 20, 0, 0, 0, time.UTC)
	utcOldest := civilDate(testToday).AddDate(0, 0, -(store.CoachHistoryDays - 1)).Format(dayLayout)
	for _, tc := range []struct {
		tz   string
		want string
	}{
		{"UTC", "row " + utcOldest},
		{"Pacific/Auckland", "drop row " + utcOldest},
	} {
		t.Run(tc.tz, func(t *testing.T) {
			t.Parallel()
			c, st := drainFixture()
			c.Now = fixedNow(now)
			st.subject.TZ = tc.tz
			dec := &fakeDecisions{pending: []store.CoachPending{work(utcOldest, "row")}}
			if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(dec.ops, []string{tc.want}) {
				t.Fatalf("operations %v, want %q", dec.ops, tc.want)
			}
		})
	}
}

func TestDrainDropErrorStopsTheDrain(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	boom := errors.New("drop failed")
	expired := civilDate(testToday).AddDate(0, 0, -store.CoachHistoryDays-5).Format(dayLayout)
	dec := &fakeDecisions{
		fail:    map[string]error{"drop": boom},
		pending: []store.CoachPending{work(expired, "row"), work(testYesterday, "row")},
	}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store's", err)
	}
	if len(dec.ops) != 1 {
		t.Fatalf("operations %v after a failed drop, want only the drop", dec.ops)
	}
}

func TestDrainWritesTheRowThenItsOutcomeInDayOrder(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	dec := &fakeDecisions{pending: []store.CoachPending{
		work(testYesterday, "row"), work(testYesterday, "outcome"), work(testToday, "row"),
	}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if want := []string{"row " + testYesterday, "outcome " + testYesterday, "row " + testToday}; !slices.Equal(dec.ops, want) {
		t.Fatalf("operations %v, want %v", dec.ops, want)
	}
	// The row is the brief of its own day, as produced then, with the versions it was made under.
	if len(dec.decisions) != 2 {
		t.Fatalf("%d decisions written, want 2", len(dec.decisions))
	}
	for i, wantDay := range []string{testYesterday, testToday} {
		got := dec.decisions[i]
		if got.Day != wantDay || got.Brief.Day != wantDay {
			t.Fatalf("decision %d is for %s (brief %s), want %s", i, got.Day, got.Brief.Day, wantDay)
		}
		if want := "m-" + wantDay[8:]; got.ModelVersion != want {
			t.Fatalf("decision %d model version %q, want %q", i, got.ModelVersion, want)
		}
		if got.CoachingVersion != "plan-v9" {
			t.Fatalf("decision %d coaching version %q, want the served plan's", i, got.CoachingVersion)
		}
	}
	// The outcome of the 17th is what the 18th's brief says about yesterday: the 17th's strain, energy and
	// target, and the status the 17th had.
	if len(dec.outcomes) != 1 {
		t.Fatalf("%d outcomes written, want 1", len(dec.outcomes))
	}
	o := dec.outcomes[0]
	if o.Strain == nil || *o.Strain != 9.5 {
		t.Fatalf("outcome strain = %v, want 9.5 (the 17th's, not the 16th's 3.0)", o.Strain)
	}
	if o.EnergyKcal == nil || *o.EnergyKcal != 2250 || o.EnergyTargetKcal == nil || *o.EnergyTargetKcal != 2300 {
		t.Fatalf("outcome energy = %v of %v, want 2250 of 2300", o.EnergyKcal, o.EnergyTargetKcal)
	}
	if o.AthleteStatus == nil || *o.AthleteStatus != "sick" {
		t.Fatalf("outcome status = %v, want sick", o.AthleteStatus)
	}
}

func TestDrainAssemblesEachDayOnce(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	// The 17th's outcome and the 18th's row both need the 18th's brief.
	dec := &fakeDecisions{pending: []store.CoachPending{
		work(testYesterday, "row"), work(testYesterday, "outcome"), work(testToday, "row"),
	}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if got, want := mornings(st), []string{testYesterday, testToday}; !slices.Equal(got, want) {
		t.Fatalf("briefs assembled for %v, want each of %v once", got, want)
	}
	// The drain reads the day it was asked for, never the implicit fallback.
	for _, m := range st.morning {
		if m.from != civilDate(m.to).AddDate(0, 0, -1).Format(dayLayout) {
			t.Fatalf("snapshot %+v is wider than an explicit read", m)
		}
	}
	if st.calls["CoachSubject"] != 1 {
		t.Fatalf("subject read %d times, want once", st.calls["CoachSubject"])
	}
}

func TestDrainPassesTheGrantAndTheLogPolicyToEveryWrite(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "row"), work(testYesterday, "outcome")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if len(dec.consents) != 2 {
		t.Fatalf("%d writes, want 2", len(dec.consents))
	}
	for i := range dec.consents {
		if dec.consents[i] != st.subject.Consent {
			t.Fatalf("write %d got grant %v, want the subject's", i, dec.consents[i])
		}
		if dec.names[i] == nil || !dec.names[i](testVersion) || dec.names[i]("other") {
			t.Fatalf("write %d did not get the coach's log policy", i)
		}
	}
}

func TestDrainOutcomeWithoutEvidenceIsEmpty(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	// The current grant names the log, but there is no nutrition, status or score evidence for the 17th.
	c.Policy.Version = "2026-12-08"
	st.subject.Consent.PolicyVersion = c.Policy.Version
	c.Policy.NamesLog = versionIs(c.Policy.Version)
	st.scores = []model.DailyScore{{Day: testToday, Recovery: ptr(72), WearableNight: true}}
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "outcome")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if len(dec.outcomes) != 1 {
		t.Fatalf("%d outcomes written, want 1", len(dec.outcomes))
	}
	if o := dec.outcomes[0]; o.Strain != nil || o.EnergyKcal != nil || o.EnergyTargetKcal != nil || o.AthleteStatus != nil {
		t.Fatalf("outcome = %+v, want all empty", o)
	}
	if dec.consents[0] != st.subject.Consent {
		t.Fatalf("grant = %v, want the current grant", dec.consents[0])
	}
}

func TestDrainOutcomeStatusNeedsTheTodayRecommendationFlag(t *testing.T) {
	t.Parallel()
	c, st := drainFixture()
	flagsOff := slices.DeleteFunc(slices.Clone(st.flags), func(f model.FeatureFlag) bool { return f.Key == model.FlagTodayRecommendation })
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "outcome")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, flagsOff); err != nil {
		t.Fatal(err)
	}
	if o := dec.outcomes[0]; o.AthleteStatus != nil {
		t.Fatalf("status %q recorded with the flag off", *o.AthleteStatus)
	}
	if o := dec.outcomes[0]; o.Strain == nil {
		t.Fatal("the rest of the outcome is lost with the flag off")
	}
}

func TestDrainStoreErrorsStopTheDrainAndAreReturned(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	pending := func() []store.CoachPending {
		return []store.CoachPending{work(testYesterday, "row"), work(testYesterday, "outcome"), work(testToday, "row")}
	}
	for _, tc := range []struct {
		name    string
		decFail map[string]error
		stFail  map[string]error
		wantOps []string
	}{
		{"assembling the brief fails", nil, map[string]error{"CoachBriefMorning": boom}, nil},
		{"the row write fails", map[string]error{"row": boom}, nil, []string{"row " + testYesterday}},
		{"the outcome write fails", map[string]error{"outcome": boom}, nil, []string{"row " + testYesterday, "outcome " + testYesterday}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, st := drainFixture()
			st.fail = tc.stFail
			dec := &fakeDecisions{pending: pending(), fail: tc.decFail}
			if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want the store's", err)
			}
			if !slices.Equal(dec.ops, tc.wantOps) {
				t.Fatalf("operations %v, want %v: the drain went on after the failure", dec.ops, tc.wantOps)
			}
		})
	}
}

func TestDrainIsIdempotentOverAConsumedQueue(t *testing.T) {
	t.Parallel()
	// The event is a nudge: the second delivery finds nothing pending (the writes consumed it) and does nothing.
	c, st := drainFixture()
	dec := &fakeDecisions{pending: []store.CoachPending{work(testYesterday, "row")}}
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	dec.pending = nil
	st.calls, st.morning = nil, nil
	if err := c.Drain(context.Background(), dec, testUser, testToday, st.flags); err != nil {
		t.Fatal(err)
	}
	if len(dec.ops) != 1 || len(st.morning) != 0 {
		t.Fatalf("second delivery wrote again: operations %v", dec.ops)
	}
}
