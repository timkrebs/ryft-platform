package notify

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// pausedScopes is a pause state with these scopes paused.
func pausedScopes(scopes ...string) controls.Pauses {
	return func(context.Context) ([]model.AdminMaintenancePause, error) {
		out := []model.AdminMaintenancePause{}
		for _, s := range scopes {
			out = append(out, model.AdminMaintenancePause{Scope: s, RetryAfterSec: 300, Reason: "test"})
		}
		return out, nil
	}
}

// failedPauses is a pause state that cannot be read.
func failedPauses(context.Context) ([]model.AdminMaintenancePause, error) { return nil, errDB }

// launchFixture is a service with one account that every path would push to: a scored morning, a session that just
// ended, a scored workout, a stale sync and a day without a night.
func launchFixture(t *testing.T) (*Service, *fakeStore, *fakeAPNs, []events.NotifyMessage) {
	t.Helper()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	ended := now.Add(-time.Hour)
	strain := 11.0
	st.session = store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain, Origin: "app"}
	st.activities = []store.ScoredActivity{{ID: uuid.New(), StartAt: now.Add(-2 * time.Hour), Strain: 9.5}}
	last := now.Add(-StaleAfter - time.Hour)
	st.recipient.LastSample = &last
	st.stale = []store.Recipient{st.recipient}
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: "2026-12-15"}} // the morning check would claim it
	id := st.recipient.ID
	morning := morningEvent("2026-12-15")
	morning.Scored.UserID = id
	evs := []events.NotifyMessage{morning, refreshEvent(id, model.ReasonSync),
		{SessionScored: &model.SessionScoredEvent{UserID: id, SessionID: uuid.New(), Day: "2026-12-15"}}}
	return s, st, ap, evs
}

// D469: while push (or all) is paused, or the pause state cannot be read, no event and no tick claims or sends
// anything. A paused event is acked (nil: skipped, not sent after the pause); one whose pause state cannot be read
// is returned for a retry (not Permanent), and so is the tick's step.
func TestPushPauseSendsAndClaimsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pauses  controls.Pauses
		unknown bool
	}{
		{"push paused", pausedScopes(model.ScopePush), false},
		{"all paused", pausedScopes(model.ScopeAll), false},
		{"push and another scope paused", pausedScopes(model.ScopeSync, model.ScopePush), false},
		{"pause state unknown", failedPauses, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, ap, evs := launchFixture(t)
			s.Pauses = tc.pauses
			pausedBefore := testutil.ToFloat64(metrics.PushNotifications.WithLabelValues(model.NotifyMorningScore, "paused"))
			for _, ev := range evs {
				err := s.Handle(t.Context(), ev)
				switch {
				case tc.unknown && (err == nil || events.IsPermanent(err)):
					t.Errorf("%s: a failed pause read must be retried, got %v", ev.Reason(), err)
				case !tc.unknown && err != nil:
					t.Errorf("%s: a paused push is acked, got %v", ev.Reason(), err)
				}
			}
			for name, tick := range map[string]func(context.Context) error{"stale": s.CheckStale, "morning": s.CheckMorning} {
				if err := tick(t.Context()); (err != nil) != tc.unknown {
					t.Errorf("%s check: %v", name, err)
				}
			}
			if len(ap.sent) != 0 {
				t.Errorf("sent %d pushes while paused", len(ap.sent))
			}
			if held := st.held(); len(held) != 0 {
				t.Errorf("claimed while paused: %v", held)
			}
			if !tc.unknown && testutil.ToFloat64(metrics.PushNotifications.WithLabelValues(model.NotifyMorningScore, "paused")) <= pausedBefore {
				t.Error("the paused morning is not counted")
			}
		})
	}
}

// Absent is open (review class 7): no pause reader, no row, and a pause of another scope send as before.
func TestPushOpenWithoutAPushPause(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pauses controls.Pauses
	}{
		{"no reader", nil},
		{"no row", pausedScopes()},
		{"another scope", pausedScopes(model.ScopeSync, model.ScopeScoring, model.ScopeConnections)},
		{"an unknown scope", pausedScopes("pushes")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, ap, evs := launchFixture(t)
			s.Pauses = tc.pauses
			for _, ev := range evs {
				if err := s.Handle(t.Context(), ev); err != nil {
					t.Fatalf("%s: %v", ev.Reason(), err)
				}
			}
			if err := s.CheckStale(t.Context()); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{key("2026-12-15", model.NotifyMorningScore), key("2026-12-15", model.NotifySessionScored),
				key("2026-12-15", model.NotifySyncStale)} {
				if st.held()[k] <= 0 {
					t.Errorf("%s not sent: %v", k, st.held())
				}
			}
			if ap.count("alert") == 0 || ap.count("background") == 0 {
				t.Errorf("sent %v", ap.sent)
			}
		})
	}
}

// A resume does not bring back what fell due in the pause: the paused morning is not deferred and not claimed, so the
// next event decides on its own (and a retried paused event after the resume is the only way it is sent).
func TestPushPausedMorningIsNotDeferred(t *testing.T) {
	s, st, ap, evs := launchFixture(t)
	st.recipient.Prefs.QuietHours = &model.QuietHours{From: "11:00", To: "13:00"} // would defer it to 13:00
	s.Pauses = pausedScopes(model.ScopePush)
	if err := s.Handle(t.Context(), evs[0]); err != nil {
		t.Fatalf("a paused morning in quiet hours is skipped, not deferred: %v", err)
	}
	if len(ap.sent) != 0 || len(st.held()) != 0 {
		t.Fatalf("sent %d, claimed %v", len(ap.sent), st.held())
	}
}

// claimRefusingStore is the store's claim when a block or a push pause committed after notify's reads: the claim
// itself refuses (store.claimOpen) and writes nothing.
type claimRefusingStore struct {
	*fakeStore
	err error
}

func (f *claimRefusingStore) ClaimNotificationAt(context.Context, uuid.UUID, string, string) (time.Time, bool, error) {
	return time.Time{}, false, f.err
}

func (f *claimRefusingStore) ClaimActivity(context.Context, uuid.UUID, string, uuid.UUID) (bool, error) {
	return false, f.err
}

// D469, the block race: the pause read and the recipient said open, then the claim refused. Nothing is sent, every
// event is acked (not retried, not sent later) and the ticks' steps do not fail.
func TestClaimRefusedAtTheClaimSendsNothing(t *testing.T) {
	for _, refusal := range []error{store.ErrAccountBlocked, store.ErrPushPaused} {
		t.Run(refusal.Error(), func(t *testing.T) {
			s, st, ap, evs := launchFixture(t)
			s.St = &claimRefusingStore{fakeStore: st, err: refusal}
			for _, ev := range evs {
				if err := s.Handle(t.Context(), ev); err != nil {
					t.Errorf("%s: %v", ev.Reason(), err)
				}
			}
			for name, tick := range map[string]func(context.Context) error{"stale": s.CheckStale, "morning": s.CheckMorning} {
				if err := tick(t.Context()); err != nil {
					t.Errorf("%s check: %v", name, err)
				}
			}
			// Only the unclaimed silent refresh (no alert, no text) can still go out in this window: it has no
			// claim to refuse, and its own pause and block reads sit right before its send.
			if ap.count("alert") != 0 || len(st.held()) != 0 {
				t.Fatalf("sent %v, claimed %v", ap.sent, st.held())
			}
		})
	}
}

// D469: a blocked account gets nothing: every event is acked without a claim or a send (not dropped as a deleted
// account's, not retried).
func TestBlockedAccountGetsNoPush(t *testing.T) {
	s, st, ap, evs := launchFixture(t)
	s.St = &decisionStore{fakeStore: st, recipientErr: store.ErrAccountBlocked}
	before := testutil.ToFloat64(metrics.PushNotifications.WithLabelValues(model.NotifyMorningScore, "blocked"))
	for _, ev := range evs {
		if err := s.Handle(t.Context(), ev); err != nil {
			t.Errorf("%s: %v", ev.Reason(), err)
		}
	}
	if len(ap.sent) != 0 || len(st.held()) != 0 {
		t.Fatalf("sent %d, claimed %v", len(ap.sent), st.held())
	}
	if testutil.ToFloat64(metrics.PushNotifications.WithLabelValues(model.NotifyMorningScore, "blocked")) != before+1 {
		t.Error("the blocked morning is not counted")
	}
}
