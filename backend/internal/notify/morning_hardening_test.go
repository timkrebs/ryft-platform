package notify

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Residuals of #386, hardened before the testers get push (brief of 2026-12-17).

// nightDuringClaim runs arrive once, the first time the morning check reads the day under its claim
// (arrive reads it too, so not with a sync.Once, which would wait on itself).
type nightDuringClaim struct {
	*fakeStore
	arrived bool
	arrive  func()
}

func (f *nightDuringClaim) MorningScore(ctx context.Context, user uuid.UUID, day string) (store.Morning, error) {
	if !f.arrived {
		f.arrived = true
		f.arrive()
	}
	return f.fakeStore.MorningScore(ctx, user, day)
}

// Item 1 (C6, classes 4 and 6): the night syncs while the morning check holds the day's claim, so scoring's
// event meets the claim and gives way; then the check's send fails. The claim goes back undelivered, not
// deleted, and whoever comes next (the next tick, or a later scored event) sends the scored morning, once.
func TestFailedMorningCheckLeavesTheAlertToTheNextSender(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	rec, ready := 71, 69
	scored := store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}
	for _, next := range []string{"the next tick", "a later scored event"} {
		t.Run(next, func(t *testing.T) {
			s, st, ap := service(at(10, 30), model.NotificationPrefs{})
			st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
			st.morning = store.Morning{NoNight: true}
			event := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}
			var during error
			s.St = &nightDuringClaim{fakeStore: st, arrive: func() {
				st.mu.Lock()
				st.morning, st.nightArrived = scored, true
				st.mu.Unlock()
				during = s.Handle(t.Context(), event) // the claim is held: the event gives way
				ap.mu.Lock()
				ap.down = true // and the check's own send fails
				ap.mu.Unlock()
			}}
			_ = s.CheckMorning(t.Context())
			if during != nil || len(alertsOf(t, ap)) != 0 {
				t.Fatalf("the event gave way (%v) and nothing was alerted: %d", during, len(alertsOf(t, ap)))
			}
			if !st.undelivered[key(day, model.NotifyMorningScore)] {
				t.Fatalf("the failed check gives the claim back undelivered: %v %v", st.claims, st.undelivered)
			}

			ap.mu.Lock()
			ap.down = false
			ap.mu.Unlock()
			s.Now = func() time.Time { return at(10, 45) }
			if next == "the next tick" {
				_ = s.CheckMorning(t.Context())
			} else {
				_ = s.Handle(t.Context(), event)
			}
			// Neither the other path nor a repeat sends it again.
			_ = s.CheckMorning(t.Context())
			_ = s.Handle(t.Context(), event)
			a := alertsOf(t, ap)
			if len(a) != 2 || rendered(a[0], "en") != "Recovery 71% | Readiness 69. You're ready to perform: a good day to push." {
				t.Fatalf("the scored morning, once per device: %+v", a)
			}
			if got := st.held()[key(day, model.NotifyMorningScore)]; got != 2 {
				t.Fatalf("settled on two devices: %v", st.claims)
			}
		})
	}
}

// Item 2 (S4, classes 2 and 10): the day is emptied (a range rescore) between the check's read and its claim.
// "Your day is in" would be false: nothing is sent. Once the day has data again, a later tick sends it once.
func TestMorningCheckRechecksTheDayUnderTheClaim(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	s, st, ap := service(at(10, 30), model.NotificationPrefs{})
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{} // no night, and no day data any more
	if err := s.CheckMorning(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 0 {
		t.Fatalf("an emptied day gets no push: %d", len(ap.sent))
	}
	st.morning = store.Morning{NoNight: true}
	s.Now = func() time.Time { return at(10, 45) }
	_ = s.CheckMorning(t.Context())
	_ = s.CheckMorning(t.Context())
	if a := alertsOf(t, ap); len(a) != 2 || a[0].TitleKey != "MORNING_NO_NIGHT_TITLE" {
		t.Fatalf("sent once when the day is in again: %+v", a)
	}
}

// Item 3 (classes 1 and 2): SESSION_SCORED and PR check the consent in force at the send, not only when the
// event was read. A withdrawal after the event was queued stops the push before the first device or between
// two; the event is not failed (no retry storm), and a later grant does not replay it.
func TestSessionPushesCheckConsentAtTheSend(t *testing.T) {
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := now.Add(-20*time.Minute), 11.2
	notice := store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain,
		PRs: []store.PRNotice{{ExerciseEN: "Bench press", ExerciseDE: "Bankdrücken", Kind: model.PRE1RM, Value: 101.3}}}
	for category, prefs := range map[string]model.NotificationPrefs{
		model.NotifySessionScored: {},
		model.NotifyPR:            {Categories: map[string]bool{model.NotifySessionScored: false}},
	} {
		for _, withdrawAt := range []int{1, 2} {
			s, st, ap := service(now, prefs)
			st.session = notice
			st.withdrawAt = withdrawAt
			ev := events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: st.recipient.ID, SessionID: uuid.New(), Day: "2026-10-19"}}
			if err := s.Handle(t.Context(), ev); err != nil {
				t.Fatalf("%s/%d: a withdrawal fails the event, and it would be retried: %v", category, withdrawAt, err)
			}
			if got := len(alertsOf(t, ap)); got != withdrawAt-1 {
				t.Fatalf("%s/%d: %d pushes after the withdrawal", category, withdrawAt, got)
			}
			if _, ok := st.held()[key("2026-10-19", category)]; !ok {
				t.Fatalf("%s/%d: the claim stays: %v", category, withdrawAt, st.claims)
			}
			st.withdrawAt = 0 // a later grant, and the event again
			_ = s.Handle(t.Context(), ev)
			if got := len(alertsOf(t, ap)); got != withdrawAt-1 {
				t.Fatalf("%s/%d: the grant replayed it (%d)", category, withdrawAt, got)
			}
		}
	}
}

// Item 4 (S2, classes 6 and 8): a give-back that fails is logged with the category alone, no account and no day,
// and the next tick gives it back and sends the alert once.
func TestFailedGiveBackIsLoggedWithoutTheAccountAndRetriedByTheNextTick(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	var logs strings.Builder
	s, st, ap := service(at(11, 0), model.NotificationPrefs{})
	s.Log = logx.NewWriter(&logs, "notify", slog.LevelInfo)
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{NoNight: true}
	st.releaseErr = errors.New("db down")
	ap.down = true
	ctx := logx.WithFields(t.Context(), &logx.Fields{RequestID: uuid.NewString()})
	_ = s.CheckMorning(ctx)
	line := ""
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, `"release claim"`) {
			line = l
		}
	}
	if line == "" || !strings.Contains(line, `"category":"MORNING_SCORE"`) || strings.Contains(line, st.recipient.ID.String()) ||
		strings.Contains(line, day) || strings.Contains(line, "request_id") {
		t.Fatalf("the failed give-back's line names the category alone: %q", line)
	}

	st.mu.Lock()
	st.releaseErr = nil
	st.mu.Unlock()
	ap.mu.Lock()
	ap.down = false
	ap.mu.Unlock()
	s.Now = func() time.Time { return at(11, 15) }
	_ = s.CheckMorning(ctx)
	_ = s.CheckMorning(ctx)
	if a := alertsOf(t, ap); len(a) != 2 || a[0].TitleKey != "MORNING_NO_NIGHT_TITLE" {
		t.Fatalf("the next tick recovers the claim and sends once: %+v", a)
	}
}
