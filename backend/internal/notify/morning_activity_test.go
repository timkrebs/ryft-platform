package notify

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// ---- the fake store's D435 reads ----

func (f *fakeStore) NoNightCandidates(context.Context, time.Time) ([]store.NoNightCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.NoNightCandidate
	for _, c := range f.noNight {
		k := key(c.Day, model.NotifyMorningScore)
		// As the store: a day without a claim while it has no night, or a claim given back undelivered and
		// not withdrawn since.
		if _, claimed := f.claims[k]; (!claimed && !f.nightArrived) || (f.undelivered[k] && !f.withdrawnAt.After(f.claimedAt[k])) {
			out = append(out, c)
		}
	}
	return out, nil
}

// ScoredActivities lists f.activities without a claim, as the store does (its fold and duplicate chain is
// pinned against Postgres in store.TestScoredActivitiesAsNotify).
func (f *fakeStore) ScoredActivities(context.Context, uuid.UUID, time.Time) ([]store.ScoredActivity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.ScoredActivity
	for _, a := range f.activities {
		claimed := false
		for k := range f.claims {
			claimed = claimed || strings.HasSuffix(k, "/"+store.ActivityClaim(a.ID))
		}
		if !claimed {
			out = append(out, a)
		}
	}
	return out, nil
}

// ClaimActivity is the fake's atomic claim: the store's chain check is pinned in
// store.TestClaimActivityFollowsTheChainAsNotify; here a workout in f.folded is no longer claimable.
func (f *fakeStore) ClaimActivity(ctx context.Context, user uuid.UUID, day string, workout uuid.UUID) (bool, error) {
	f.mu.Lock()
	folded := f.folded[workout]
	f.mu.Unlock()
	if folded {
		return false, nil
	}
	return f.ClaimNotification(ctx, user, day, store.ActivityClaim(workout))
}

// HoldHealthPushBinding is HoldPushBinding plus the consent at the write: from the f.withdrawAt-th health
// hold on the consent is withdrawn, and from the f.regrantAt-th it is a new grant (withdrawn and given
// again); a hold given the delivery's earlier grant then refuses (store.TestHoldHealthPushBindingAsNotify
// pins the lock and the grant).
func (f *fakeStore) HoldHealthPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken, grant *model.Consent,
	claimedAt time.Time) (func(), *model.Consent, error) {
	current, err := f.healthGrant(grant, claimedAt)
	if err != nil {
		return nil, nil, err
	}
	return heldWith(current)(f.HoldPushBinding(ctx, user, token))
}

// heldWith is the store's answer: the grant with a hold, nothing with an error.
func heldWith(current *model.Consent) func(func(), error) (func(), *model.Consent, error) {
	return func(release func(), err error) (func(), *model.Consent, error) {
		if err != nil {
			return nil, nil, err
		}
		return release, current, nil
	}
}

// healthGrant counts one health hold and returns the grant in force, or ErrConsentRequired when there is
// none, it is not the delivery's grant, or (first device) a withdrawal came after the claim.
func (f *fakeStore) healthGrant(grant *model.Consent, claimedAt time.Time) (*model.Consent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.healthHolds++
	if f.withdrawAt > 0 && f.healthHolds >= f.withdrawAt {
		return nil, store.ErrConsentRequired
	}
	current := &model.Consent{ID: 1}
	if f.regrantAt > 0 && f.healthHolds >= f.regrantAt {
		current = &model.Consent{ID: 2}
	}
	if (grant != nil && grant.ID != current.ID) || (grant == nil && !claimedAt.IsZero() && f.withdrawnAt.After(claimedAt)) {
		return nil, store.ErrConsentRequired
	}
	return current, nil
}

// The wrapping fakes take their own binding hold after the same consent check.
func (f *recordingBindingStore) HoldHealthPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken, grant *model.Consent,
	claimedAt time.Time) (func(), *model.Consent, error) {
	current, err := f.healthGrant(grant, claimedAt)
	if err != nil {
		return nil, nil, err
	}
	return heldWith(current)(f.HoldPushBinding(ctx, user, token))
}

func (f *accountPushStore) HoldHealthPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken, grant *model.Consent,
	claimedAt time.Time) (func(), *model.Consent, error) {
	current, err := f.healthGrant(grant, claimedAt)
	if err != nil {
		return nil, nil, err
	}
	return heldWith(current)(f.HoldPushBinding(ctx, user, token))
}

type alert struct {
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	TitleKey  string   `json:"title-loc-key"`
	TitleArgs []string `json:"title-loc-args"`
	Key       string   `json:"loc-key"`
	Args      []string `json:"loc-args"`
}

func alertsOf(t *testing.T, ap *fakeAPNs) []alert {
	t.Helper()
	var out []alert
	for _, n := range ap.sent {
		if n.PushType != apns.PushAlert {
			continue
		}
		var p struct {
			APS struct {
				Alert alert `json:"alert"`
			} `json:"aps"`
		}
		if err := json.Unmarshal(n.Payload, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p.APS.Alert)
	}
	return out
}

func rendered(a alert, lang string) string {
	if a.TitleKey != "" {
		a.Title = Render(a.TitleKey, a.TitleArgs, lang)
	}
	if a.Key != "" {
		a.Body = Render(a.Key, a.Args, lang)
	}
	return a.Title + " | " + a.Body
}

// The five device cases of the morning (D435), on two devices, one English and one German.
func TestMorningFiveCases(t *testing.T) {
	day := "2026-12-15"
	intPtr := func(v int) *int { return &v }
	scored := func(t *testing.T, at time.Time, m store.Morning) (*fakeAPNs, *fakeStore, *Service) {
		s, st, ap := service(at, model.NotificationPrefs{})
		st.morning = m
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}); err != nil {
			t.Fatal(err)
		}
		return ap, st, s
	}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }

	t.Run("1 watch night with HRV", func(t *testing.T) {
		ap, _, _ := scored(t, at(7, 10), store.Morning{Recovery: intPtr(82), Readiness: intPtr(78), State: model.StateBalanced})
		a := alertsOf(t, ap)
		if len(a) != 2 || rendered(a[0], "en") != "Your recovery is 82% | Readiness 78. Feeling good? Try a slightly harder workout today." ||
			rendered(a[1], "de") != "Deine Erholung liegt bei "+pct(82, "de")+" | Tagesform 78. Wenn du dich gut fühlst, kannst du heute etwas intensiver trainieren." {
			t.Fatalf("%+v", a)
		}
	})
	t.Run("2 Garmin night without HRV", func(t *testing.T) {
		ap, _, _ := scored(t, at(7, 40), store.Morning{Recovery: intPtr(64), Readiness: intPtr(61), State: model.StateStrained})
		if a := alertsOf(t, ap); len(a) != 2 || rendered(a[0], "en") != "Your recovery is 64% | Readiness 61. Keep a steady pace and save a little energy for later." {
			t.Fatalf("%+v", a)
		}
	})
	t.Run("3 no night", func(t *testing.T) {
		s, st, ap := service(at(9, 59), model.NotificationPrefs{})
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		st.morning = store.Morning{NoNight: true}
		if err := s.CheckMorning(t.Context()); err != nil || len(ap.sent) != 0 {
			t.Fatalf("before 10:00 the night may still sync: %v %d", err, len(ap.sent))
		}
		s.Now = func() time.Time { return at(10, 0) }
		if err := s.CheckMorning(t.Context()); err != nil {
			t.Fatal(err)
		}
		a := alertsOf(t, ap)
		if len(a) != 2 || rendered(a[0], "en") != "No recovery score yet | We need last night’s sleep data before we can show your recovery score." ||
			rendered(a[1], "de") != "Noch kein Erholungswert | Für deinen Erholungswert fehlen noch die Schlafdaten der letzten Nacht." ||
			len(a[0].TitleArgs)+len(a[0].Args) != 0 {
			t.Fatalf("one honest message, no number: %+v", a)
		}
		_ = s.CheckMorning(t.Context())
		if len(alertsOf(t, ap)) != 2 {
			t.Fatal("once per morning")
		}
	})
	t.Run("4 the night arrives late", func(t *testing.T) {
		s, st, ap := service(at(10, 5), model.NotificationPrefs{})
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		st.morning = store.Morning{NoNight: true}
		if err := s.CheckMorning(t.Context()); err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return at(13, 0) }
		rec, ready := 71, 69
		st.morning = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}); err != nil {
			t.Fatal(err)
		}
		if a := alertsOf(t, ap); len(a) != 2 || a[0].Title != Render("MORNING_NO_NIGHT_TITLE", nil, "en") {
			t.Fatalf("no second morning alert: %+v", a)
		}
		if ap.count(apns.PushBackground) != 2 {
			t.Fatal("the late night still refreshes the app silently")
		}

		// The night lands between the morning check's read and its claim: the scored morning goes instead.
		s2, st2, ap2 := service(at(10, 5), model.NotificationPrefs{})
		st2.noNight = []store.NoNightCandidate{{Recipient: st2.recipient, Day: day}}
		if err := s2.CheckMorning(t.Context()); err != nil {
			t.Fatal(err)
		}
		if a := alertsOf(t, ap2); len(a) != 2 || rendered(a[0], "en") != "Your recovery is 82% | Readiness 78. Feeling good? Try a slightly harder workout today." {
			t.Fatalf("%+v", a)
		}
	})
	t.Run("5 calibrating", func(t *testing.T) {
		ap, _, _ := scored(t, at(7, 0), store.Morning{Recovery: intPtr(57), Readiness: intPtr(55), State: model.StateCalibrating})
		if a := alertsOf(t, ap); len(a) != 2 || rendered(a[1], "de") != "Deine Erholung liegt bei "+pct(57, "de")+" | Tagesform 55. RYFT lernt noch, welche Werte für dich typisch sind." {
			t.Fatalf("%+v", a)
		}
		// A first day without a night is case 3: no number, whatever calibration says.
		s, st, ap2 := service(at(11, 0), model.NotificationPrefs{})
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		st.morning = store.Morning{State: model.StateCalibrating, NoNight: true}
		if err := s.CheckMorning(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(ap2.sent) != 2 {
			t.Fatalf("want one alert per device, got %d", len(ap2.sent))
		}
		for i, n := range ap2.sent {
			body := Render("MORNING_NO_NIGHT_BODY", nil, tokens[i].Locale)
			if strings.Contains(string(n.Payload), "%") || !strings.Contains(string(n.Payload), body) {
				t.Fatalf("never a percentage that is not served: %s", n.Payload)
			}
		}
	})
}

func TestMorningCheckQuietMutedAndRetry(t *testing.T) {
	day := "2026-12-15"
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, berlin) }
	s, st, ap := service(at(10, 30), model.NotificationPrefs{QuietHours: &model.QuietHours{From: "22:00", To: "11:00"}})
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{NoNight: true}
	_ = s.CheckMorning(t.Context())
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatal("quiet hours: nothing sent, nothing claimed")
	}
	// APNs down after quiet hours: the claim goes back undelivered and the next tick sends it, once.
	s.Now = func() time.Time { return at(11, 0) }
	ap.down = true
	_ = s.CheckMorning(t.Context())
	if len(st.held()) != 0 || !st.undelivered[key(day, model.NotifyMorningScore)] {
		t.Fatalf("an undelivered claim is given back: %v %v", st.claims, st.undelivered)
	}
	ap.down = false
	_ = s.CheckMorning(t.Context())
	_ = s.CheckMorning(t.Context())
	if len(alertsOf(t, ap)) != 2 {
		t.Fatalf("sent once after the retry: %d", len(alertsOf(t, ap)))
	}
	// Muted: never; and nothing after 21:00.
	for _, tc := range []struct {
		now   time.Time
		prefs model.NotificationPrefs
	}{
		{at(12, 0), model.NotificationPrefs{Categories: map[string]bool{model.NotifyMorningScore: false}}},
		{at(21, 0), model.NotificationPrefs{}},
	} {
		s, st, ap := service(tc.now, tc.prefs)
		st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
		_ = s.CheckMorning(t.Context())
		if len(ap.sent) != 0 {
			t.Fatalf("%v: %d sent", tc.now, len(ap.sent))
		}
	}
	// Yesterday's no-night row is not today's morning.
	s, st, ap = service(at(12, 0), model.NotificationPrefs{})
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: "2026-12-14"}}
	_ = s.CheckMorning(t.Context())
	if len(ap.sent) != 0 {
		t.Fatal("another day")
	}
}

func refreshEvent(user uuid.UUID, reason string) events.NotifyMessage {
	return events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: user, Day: "2026-12-15", Reason: reason}}
}

func TestActivityPushOncePerWorkout(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	run := store.ScoredActivity{ID: uuid.New(), StartAt: now.Add(-2 * time.Hour), Strain: 9.46}
	st.activities = []store.ScoredActivity{run}
	// A retried event (redelivery) and the next sync's event: one alert per device, once.
	for range 3 {
		if err := s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync)); err != nil {
			t.Fatal(err)
		}
	}
	a := alertsOf(t, ap)
	if len(a) != 2 || rendered(a[0], "en") != "Your activity summary | Your strain was 9.5. See the details in RYFT." || rendered(a[1], "de") != "Deine Aktivität im Überblick | Deine Belastung lag bei 9,5. In RYFT siehst du die Details." {
		t.Fatalf("%+v", a)
	}
	for _, n := range ap.sent {
		if n.PushType == apns.PushAlert {
			assertPushAccount(t, n.Payload, st.recipient.ID, map[string]string{"category": model.NotifyActivityScored, "day": "2026-12-15",
				"url": "https://ryftlab.de/day/2026-12-15"})
			if !n.Expiration.Equal(apns.Immediately) {
				t.Fatal("a value goes now or never")
			}
		}
	}
	if got := categoryLabel(store.ActivityClaim(run.ID)); got != model.NotifyActivityScored {
		t.Fatalf("the metric label names no workout: %s", got)
	}

	// No log line names the workout, also when an install was handed off (review R1 on #386).
	var logs strings.Builder
	s2, st2, _ := service(now, model.NotificationPrefs{})
	s2.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	st2.activities = []store.ScoredActivity{run}
	st2.move(tokens[0].Token)
	_ = s2.Handle(t.Context(), refreshEvent(st2.recipient.ID, model.ReasonSync))
	if !strings.Contains(logs.String(), "push binding changed") || strings.Contains(logs.String(), run.ID.String()) {
		t.Fatalf("logs: %s", logs.String())
	}
	// A second workout gets its own alert.
	st.activities = append(st.activities, store.ScoredActivity{ID: uuid.New(), StartAt: now.Add(-time.Hour), Strain: 4})
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	if len(alertsOf(t, ap)) != 4 {
		t.Fatalf("one more per device: %d", len(alertsOf(t, ap)))
	}
}

func TestActivityPushRetryAndGates(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	run := store.ScoredActivity{ID: uuid.New(), StartAt: now.Add(-2 * time.Hour), Strain: 12}

	// APNs down: the event fails, the claim goes back, the redelivery sends it once.
	s, st, ap := service(now, model.NotificationPrefs{})
	st.activities = []store.ScoredActivity{run}
	ap.down = true
	if err := s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync)); err == nil {
		t.Fatal("an undelivered alert fails the event so it is retried")
	}
	ap.down = false
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	if len(alertsOf(t, ap)) != 2 {
		t.Fatalf("once after the retry: %d", len(alertsOf(t, ap)))
	}

	// An import or a disconnect is history: no alert.
	for _, reason := range []string{model.ReasonImport, model.ReasonDisconnect} {
		s, st, ap := service(now, model.NotificationPrefs{})
		st.activities = []store.ScoredActivity{run}
		_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, reason))
		if len(alertsOf(t, ap)) != 0 {
			t.Fatalf("%s: alerted", reason)
		}
	}

	// Muted (the workouts toggle) or quiet hours: settled without a send, and not announced later.
	for name, prefs := range map[string]model.NotificationPrefs{
		"muted": {Categories: map[string]bool{model.NotifySessionScored: false}},
		"quiet": {QuietHours: &model.QuietHours{From: "11:00", To: "13:00"}},
	} {
		s, st, ap := service(now, prefs)
		st.activities = []store.ScoredActivity{run}
		_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
		st.recipient.Prefs = model.NotificationPrefs{}
		s.Now = func() time.Time { return now.Add(2 * time.Hour) }
		_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
		if len(alertsOf(t, ap)) != 0 {
			t.Fatalf("%s: announced later", name)
		}
	}

	// push.enabled off: nothing sent, nothing claimed.
	s, st, ap = service(now, model.NotificationPrefs{})
	st.activities = []store.ScoredActivity{run}
	st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatalf("kill switch: %d sent, claims %v", len(ap.sent), st.claims)
	}
}

// Review of #386, class 1: the consent in force when the push goes, not when the candidates were read. A withdrawal
// after the read stops all three morning and activity paths before the first device, and between two devices; the
// claim stays, so a later grant does not replay what was refused.
func TestHealthPushesCheckConsentAtTheSend(t *testing.T) {
	day := "2026-12-15"
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	rec, ready := 71, 69
	run := store.ScoredActivity{ID: uuid.New(), StartAt: at.Add(-2 * time.Hour), Strain: 9}
	paths := map[string]func(*Service, *fakeStore) error{
		"no-night check": func(s *Service, st *fakeStore) error {
			st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
			st.morning = store.Morning{NoNight: true}
			return s.CheckMorning(t.Context())
		},
		"scored morning": func(s *Service, st *fakeStore) error {
			st.morning = store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}
			return s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}})
		},
		"activity": func(s *Service, st *fakeStore) error {
			st.activities = []store.ScoredActivity{run}
			return s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
		},
	}
	for name, send := range paths {
		for _, withdrawAt := range []int{1, 2} { // before the first device; between the two
			s, st, ap := service(at, model.NotificationPrefs{})
			st.withdrawAt = withdrawAt
			if err := send(s, st); err != nil {
				t.Fatalf("%s/%d: %v", name, withdrawAt, err)
			}
			if got := len(alertsOf(t, ap)); got != withdrawAt-1 {
				t.Fatalf("%s/%d: %d alerts after the withdrawal", name, withdrawAt, got)
			}
			if len(st.claims) == 0 {
				t.Fatalf("%s/%d: the claim stays", name, withdrawAt)
			}
			st.withdrawAt = 0 // a later grant
			_ = send(s, st)
			if got := len(alertsOf(t, ap)); got != withdrawAt-1 {
				t.Fatalf("%s/%d: the grant replayed it (%d)", name, withdrawAt, got)
			}
		}
	}
}

// Second Codex review of #386 (class 8): only a day without a night reaches the morning check's error line, so the
// line names no account, through the production context handler.
func TestMorningCheckErrorLineNamesNoAccount(t *testing.T) {
	var logs strings.Builder
	s, st, ap := service(time.Date(2026, 12, 15, 11, 0, 0, 0, berlin), model.NotificationPrefs{})
	s.Log = logx.NewWriter(&logs, "notify", slog.LevelInfo)
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: "2026-12-15"}}
	ap.down = true
	_ = s.CheckMorning(t.Context())
	if !strings.Contains(logs.String(), `"morning check"`) || strings.Contains(logs.String(), st.recipient.ID.String()) ||
		strings.Contains(logs.String(), "night") {
		t.Fatalf("logs: %s", logs.String())
	}
}

// Review of #386, class 4: a fold that lands between the list and the claim does not make a second alert.
func TestActivityClaimRefusedAfterAFold(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	old, kept := uuid.New(), uuid.New()
	st.activities = []store.ScoredActivity{{ID: old, StartAt: now.Add(-time.Hour), Strain: 8}, {ID: kept, StartAt: now.Add(-time.Hour), Strain: 8}}
	st.folded = map[uuid.UUID]bool{old: true} // listed by a handler before the sync folded it into kept
	if err := s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync)); err != nil {
		t.Fatal(err)
	}
	if len(alertsOf(t, ap)) != 2 { // one per device, for kept only
		t.Fatalf("%d alerts", len(alertsOf(t, ap)))
	}
}

// Review of #386, classes 3 and 6: when every device's binding changed after the read, nothing is settled without
// a send; the next event, with the renewed binding, announces each workout once.
func TestActivityBatchStopsWithoutDevices(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	first, second := uuid.New(), uuid.New()
	st.activities = []store.ScoredActivity{{ID: first, StartAt: now.Add(-2 * time.Hour), Strain: 8}, {ID: second, StartAt: now.Add(-time.Hour), Strain: 5}}
	for _, tok := range st.recipient.Tokens {
		st.move(tok.Token)
	}
	if err := s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync)); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatalf("nothing sent, nothing settled: %d sent, claims %v", len(ap.sent), st.claims)
	}
	st.mu.Lock()
	st.moved = nil // the renewed registration, read fresh by the next event
	st.mu.Unlock()
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	_ = s.Handle(t.Context(), refreshEvent(st.recipient.ID, model.ReasonSync))
	if len(alertsOf(t, ap)) != 4 {
		t.Fatalf("each workout once per device: %d", len(alertsOf(t, ap)))
	}
}
