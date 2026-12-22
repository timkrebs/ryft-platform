package notify

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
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
			if len(a) != 2 || rendered(a[0], "en") != "Your recovery is 71% | Readiness 69. Feeling good? Try a slightly harder workout today." {
				t.Fatalf("the scored morning, once per device: %+v", a)
			}
			if got := st.held()[key(day, model.NotifyMorningScore)]; got != 2 {
				t.Fatalf("settled on two devices: %v", st.claims)
			}
		})
	}
}

// Item 2 (S4, classes 2 and 10): the day is emptied (a range rescore) between the check's read and its claim.
// The no-night alert would be false: nothing is sent. Once the day has data again, a later tick sends it once.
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
	if a := alertsOf(t, ap); len(a) != 2 || a[0].Title != Render("MORNING_NO_NIGHT_TITLE", nil, "en") {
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
		strings.Contains(line, day) || strings.Contains(line, "request_id") || strings.Contains(line, "db down") {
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
	if a := alertsOf(t, ap); len(a) != 2 || a[0].Title != Render("MORNING_NO_NIGHT_TITLE", nil, "en") {
		t.Fatalf("the next tick recovers the claim and sends once: %+v", a)
	}
}

// Fix round (code review R1, Codex X1; class 4): the give-back did land, only its answer was lost. A scored event
// then takes the undelivered claim over and sends it. The next tick's retry must not reopen the settled claim.
func TestRetriedGiveBackNeverReopensANewerClaim(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	rec, ready := 71, 69
	s, st, ap := service(at(11, 0), model.NotificationPrefs{})
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{NoNight: true}
	st.releaseErr, st.releaseLands = errors.New("reply lost"), true
	ap.down = true
	_ = s.CheckMorning(t.Context())
	if !st.undelivered[key(day, model.NotifyMorningScore)] || len(s.givebacks) != 1 {
		t.Fatalf("the mark landed and its retry is queued: %v %v", st.undelivered, s.givebacks)
	}

	st.mu.Lock()
	st.releaseErr, st.releaseLands = nil, false
	st.morning, st.nightArrived = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}, true
	st.mu.Unlock()
	ap.mu.Lock()
	ap.down = false
	ap.mu.Unlock()
	// Codex round 2 (Y1): the takeover may come before notify even saw the error, so not by time but by the
	// claim's generation: the event runs at the very same clock time as the failure.
	if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return at(11, 15) }
	_ = s.CheckMorning(t.Context())
	_ = s.CheckMorning(t.Context())
	if a := alertsOf(t, ap); len(a) != 2 {
		t.Fatalf("one morning per device, not a second after the retry: %d", len(a))
	}
	if st.held()[key(day, model.NotifyMorningScore)] != 2 || len(s.givebacks) != 0 {
		t.Fatalf("the settled claim stays, the retry is done: %v %v", st.claims, s.givebacks)
	}
}

// Fix round (Codex X2; class 1): a withdrawal and a new grant between the first and the second device stop the
// rest of the delivery: the new grant never sends what was queued under the withdrawn one. No retry storm.
func TestNewGrantBetweenDevicesStopsTheDelivery(t *testing.T) {
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := now.Add(-20*time.Minute), 11.2
	paths := map[string]func(*Service, *fakeStore) error{
		"session": func(s *Service, st *fakeStore) error {
			st.session = store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain}
			return s.Handle(t.Context(), events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: st.recipient.ID,
				SessionID: uuid.New(), Day: "2026-10-19"}})
		},
		"scored morning": func(s *Service, st *fakeStore) error {
			s.Now = func() time.Time { return time.Date(2026, 10, 19, 8, 0, 0, 0, berlin) }
			return s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: "2026-10-19"}})
		},
	}
	for name, send := range paths {
		s, st, ap := service(now, model.NotificationPrefs{})
		st.regrantAt = 2
		if err := send(s, st); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := len(alertsOf(t, ap)); got != 1 {
			t.Fatalf("%s: %d alerts, want the first device's only", name, got)
		}
	}
}

// Fix round (Codex X4; classes 3 and 6): APNs answers 503 on every device, or every device's binding changed since
// the read: nobody was alerted, so the morning alert stays undelivered and the next tick sends it once.
func TestMorningAlertSurvivesAPNsBusyAndChangedBindings(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	for _, failure := range []string{"503 on every device", "every binding changed"} {
		s, st, ap := service(at(11, 0), model.NotificationPrefs{})
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		st.morning = store.Morning{NoNight: true}
		if failure == "503 on every device" {
			ap.refuse, ap.status = true, 503
		} else {
			for _, tok := range st.recipient.Tokens {
				st.move(tok.Token)
			}
		}
		_ = s.CheckMorning(t.Context())
		if !st.undelivered[key(day, model.NotifyMorningScore)] {
			t.Fatalf("%s: the claim stays undelivered: %v %v", failure, st.claims, st.undelivered)
		}
		before := len(alertsOf(t, ap))
		ap.mu.Lock()
		ap.refuse = false
		ap.mu.Unlock()
		st.mu.Lock()
		st.moved = nil // the renewed registrations
		st.mu.Unlock()
		s.Now = func() time.Time { return at(11, 15) }
		_ = s.CheckMorning(t.Context())
		_ = s.CheckMorning(t.Context())
		if got := len(alertsOf(t, ap)) - before; got != 2 {
			t.Fatalf("%s: the next tick sends it once per device: %d", failure, got)
		}
	}
}

// Fix round (code review R3; class 10): the scored morning a tick sends in place of the event that gave way is
// worded as the event would word it, the brief prompt for an account the brief is served to.
func TestTickSendsTheScoredMorningWithTheBriefWording(t *testing.T) {
	day := "2026-12-15"
	rec, ready := 71, 69
	s, st, ap := service(time.Date(2026, 12, 15, 11, 0, 0, 0, berlin), model.NotificationPrefs{})
	s.Coach = &coach.Coach{Policy: pushPolicy()}
	st.flags = []model.FeatureFlag{{Key: model.FlagTodayRecommendation, Enabled: true, AllowUserIDs: []uuid.UUID{st.recipient.ID}}}
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}
	if err := s.CheckMorning(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := alertsOf(t, ap); len(a) != 2 || rendered(a[0], "en") != "Your recovery is 71% | Your daily brief is ready whenever you are." {
		t.Fatalf("%+v", a)
	}
}

// Codex round 2 (Y2; class 1): a morning left undelivered under one grant, then a withdrawal and a new grant.
// Neither the next scored event (a takeover) nor the next tick sends what was queued before the withdrawal.
func TestUndeliveredMorningIsNotSentUnderANewGrant(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	rec, ready := 71, 69
	s, st, ap := service(at(11, 0), model.NotificationPrefs{})
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{NoNight: true}
	ap.down = true
	_ = s.CheckMorning(t.Context())
	if !st.undelivered[key(day, model.NotifyMorningScore)] {
		t.Fatal("undelivered")
	}
	ap.mu.Lock()
	ap.down = false
	ap.mu.Unlock()
	st.mu.Lock()
	st.withdrawnAt = at(11, 10) // withdrawn, and granted again since
	st.morning, st.nightArrived = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}, true
	st.mu.Unlock()
	s.Now = func() time.Time { return at(11, 15) }
	if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}); err != nil {
		t.Fatal(err)
	}
	_ = s.CheckMorning(t.Context())
	if a := alertsOf(t, ap); len(a) != 0 {
		t.Fatalf("sent under the new grant: %+v", a)
	}
}

// Codex round 2 (Y3; class 1): device B's binding changed, so its hold fails; a withdrawal and a new grant come
// before device C. The delivery keeps device A's grant, so C is not sent to.
func TestFailedHoldKeepsTheDeliverysGrant(t *testing.T) {
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := now.Add(-20*time.Minute), 11.2
	s, st, ap := service(now, model.NotificationPrefs{})
	st.session = store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain}
	third := model.PushToken{DeviceID: uuid.New(), Token: "cccc", Env: tokens[0].Env, Locale: "en"}
	st.recipient.Tokens = []model.PushToken{tokens[0], tokens[1], third}
	st.move(tokens[1].Token)
	st.regrantAt = 3 // the hold for C sees the new grant
	if err := s.Handle(t.Context(), events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: st.recipient.ID,
		SessionID: uuid.New(), Day: "2026-10-19"}}); err != nil {
		t.Fatal(err)
	}
	if a := alertsOf(t, ap); len(a) != 1 || ap.sent[0].Token != tokens[0].Token {
		t.Fatalf("device A only: %d", len(a))
	}
}

// flakyFlags fails the first fails flag reads.
type flakyFlags struct {
	*fakeStore
	fails int
}

func (f *flakyFlags) Flags(ctx context.Context) ([]model.FeatureFlag, error) {
	if f.fails > 0 {
		f.fails--
		return nil, errors.New("flags unavailable")
	}
	return f.fakeStore.Flags(ctx)
}

// Codex round 2 (Y4; classes 7 and 10): the brief wording cannot be read, so the tick sends nothing (not the
// readiness to an account the brief is served to) and the next tick sends the brief prompt.
func TestTickWaitsWhenTheBriefWordingCannotBeRead(t *testing.T) {
	day := "2026-12-15"
	rec, ready := 71, 69
	s, st, ap := service(time.Date(2026, 12, 15, 11, 0, 0, 0, berlin), model.NotificationPrefs{})
	s.Coach = &coach.Coach{Policy: pushPolicy()}
	s.St = &flakyFlags{fakeStore: st, fails: 1}
	st.flags = []model.FeatureFlag{{Key: model.FlagTodayRecommendation, Enabled: true, AllowUserIDs: []uuid.UUID{st.recipient.ID}}}
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}
	_ = s.CheckMorning(t.Context())
	if len(ap.sent) != 0 || !st.undelivered[key(day, model.NotifyMorningScore)] {
		t.Fatalf("nothing sent, the claim undelivered: %d %v", len(ap.sent), st.undelivered)
	}
	_ = s.CheckMorning(t.Context())
	if a := alertsOf(t, ap); len(a) != 2 || rendered(a[0], "en") != "Your recovery is 71% | Your daily brief is ready whenever you are." {
		t.Fatalf("%+v", a)
	}
}

// The invariant behind Morning's doc comment: a day with a recovery has a readiness, so the body's argument is
// the stored readiness and never the recovery. Recovery and readiness differ here, so a fall back would show.
// Both senders are covered: the scored event (Handle) and the morning check that finds the night under its claim.
func TestMorningBodyArgumentIsTheStoredReadiness(t *testing.T) {
	day := "2026-12-15"
	rec, ready := 71, 64
	stored := store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateStrained}
	check := func(t *testing.T, ap *fakeAPNs) {
		t.Helper()
		a := alertsOf(t, ap)
		if len(a) != 2 {
			t.Fatalf("one alert per device: %+v", a)
		}
		for _, x := range a {
			if x.Key != "MORNING_SCORE_BODY_STRAINED" || len(x.Args) != 1 || x.Args[0] != "64" || len(x.TitleArgs) != 1 {
				t.Fatalf("the body takes the readiness: %+v", x)
			}
		}
		if a[0].TitleArgs[0] != "71%" || a[1].TitleArgs[0] != pct(71, "de") {
			t.Fatalf("the title takes the recovery: %+v", a)
		}
		if got := rendered(a[0], "en"); got != "Your recovery is 71% | Readiness 64. Keep a steady pace and save a little energy for later." {
			t.Fatalf("en: %q", got)
		}
		if got := rendered(a[1], "de"); got != "Deine Erholung liegt bei "+pct(71, "de")+" | Tagesform 64. Ein moderates Training passt heute gut." {
			t.Fatalf("de: %q", got)
		}
		for _, n := range ap.sent {
			if n.PushType == apns.PushAlert {
				t.Logf("payload: %s", n.Payload)
				break
			}
		}
	}
	t.Run("the scored event", func(t *testing.T) {
		s, st, ap := service(time.Date(2026, 12, 15, 7, 10, 0, 0, berlin), model.NotificationPrefs{})
		st.morning = stored
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}); err != nil {
			t.Fatal(err)
		}
		check(t, ap)
	})
	t.Run("the morning check", func(t *testing.T) {
		s, st, ap := service(time.Date(2026, 12, 15, 11, 0, 0, 0, berlin), model.NotificationPrefs{})
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		st.morning = stored // the night arrived between the candidates' read and the claim
		if err := s.CheckMorning(t.Context()); err != nil {
			t.Fatal(err)
		}
		check(t, ap)
	})
}
