package notify

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// quietClockStore is the coach rig's store, with two additions: the first brief read moves the
// service's clock (a slow read), and every ClaimGuardrail call is counted.
type quietClockStore struct {
	*coachPushData
	now       *time.Time
	advanceTo time.Time
	reads     int
	claimCall int
}

func (f *quietClockStore) CoachBriefMorning(ctx context.Context, user uuid.UUID, from, day string, flag bool, withoutN2R func(store.CheckinFacts) int) ([]model.DailyScore, map[string]int, error) {
	f.reads++
	*f.now = f.advanceTo
	return f.coachPushData.CoachBriefMorning(ctx, user, from, day, flag, withoutN2R)
}

func (f *quietClockStore) ClaimGuardrail(ctx context.Context, user uuid.UUID, day, since string, open bool, grant *model.Consent) (bool, error) {
	f.claimCall++
	return f.coachPushData.ClaimGuardrail(ctx, user, day, since, open, grant)
}

// X4: the guardrail must not send after quiet hours begin. Handling starts at 21:59:59 (quiet hours
// 22:00-07:00, the morning alert muted so only the guardrail is in play); the brief read takes the
// clock past 22:00:00. The quiet-hours check must use the time after the read: no claim, no push.
func TestGuardrailQuietHoursBeginDuringBriefRead(t *testing.T) {
	now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
	s, base, ap := coachPushRig(&now)
	base.claims.recipient.Prefs = model.NotificationPrefs{
		QuietHours: &model.QuietHours{From: "22:00", To: "07:00"},
		Categories: map[string]bool{model.NotifyMorningScore: false},
	}
	base.avail[13].State = periodization.AvailabilityRed
	f := &quietClockStore{coachPushData: base, now: &now, advanceTo: time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC)}
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: coachPushPolicy}, Now: s.Now}
	s.CoachStore = f

	err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.reads == 0 {
		t.Fatal("the brief read never ran, the test would pass vacuously")
	}
	if f.claimCall != 0 || guardrailClaims(base.claims) != 0 || len(guardrailAlerts(ap)) != 0 {
		t.Fatalf("after quiet hours began: ClaimGuardrail calls %d, claims %v, guardrail pushes %d, want none",
			f.claimCall, base.claims.claims, len(guardrailAlerts(ap)))
	}
}

// quietAfterClaimStore moves the service's clock when the claim is made: the next reading is later.
type quietAfterClaimStore struct {
	*coachPushData
	now       *time.Time
	advanceTo time.Time
}

func (f *quietAfterClaimStore) ClaimGuardrail(ctx context.Context, user uuid.UUID, day, since string, open bool, grant *model.Consent) (bool, error) {
	claimed, err := f.coachPushData.ClaimGuardrail(ctx, user, day, since, open, grant)
	*f.now = f.advanceTo
	return claimed, err
}

// X4: quiet hours that begin after the claim and before the send win: the claim goes back with the
// period it opened, nothing is sent, and the next morning of the period claims and sends.
func TestGuardrailQuietHoursBeginBetweenClaimAndSend(t *testing.T) {
	now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
	s, base, ap := coachPushRig(&now)
	base.claims.recipient.Prefs = model.NotificationPrefs{
		QuietHours: &model.QuietHours{From: "22:00", To: "07:00"},
		Categories: map[string]bool{model.NotifyMorningScore: false},
	}
	base.avail[13].State = periodization.AvailabilityRed
	f := &quietAfterClaimStore{coachPushData: base, now: &now, advanceTo: time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC)}
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: coachPushPolicy}, Now: s.Now}
	s.CoachStore = f
	handle := func(day string) {
		t.Helper()
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: day}}); err != nil {
			t.Fatal(err)
		}
	}

	handle("2027-01-18")
	if guardrailClaims(base.claims) != 0 || base.period != nil || len(guardrailAlerts(ap)) != 0 {
		t.Fatalf("after quiet hours began between claim and send: claims %v, period %v, guardrail pushes %d, want none",
			base.claims.claims, base.period, len(guardrailAlerts(ap)))
	}

	now = time.Date(2027, 1, 19, 8, 0, 0, 0, time.UTC)
	f.advanceTo = now
	handle("2027-01-19")
	if guardrailClaims(base.claims) != 1 || base.period == nil || len(guardrailAlerts(ap)) != 1 {
		t.Fatalf("next morning: claims %v, period %v, guardrail pushes %d, want one of each",
			base.claims.claims, base.period, len(guardrailAlerts(ap)))
	}
}

// bindingClockStore is the rig's notification store whose binding read takes time: once the guardrail's
// claim exists, the read moves the service's clock to advanceTo (the last blocking call before APNs).
type bindingClockStore struct {
	*fakeStore
	now       *time.Time
	advanceTo time.Time
	reads     int
}

func (f *bindingClockStore) PushBindingCurrent(ctx context.Context, user uuid.UUID, token model.PushToken) (bool, error) {
	if guardrailClaims(f.fakeStore) != 0 {
		f.reads++
		*f.now = f.advanceTo
	}
	return f.fakeStore.PushBindingCurrent(ctx, user, token)
}

// expiringSender is APNs answering every alert with ExpiredProviderToken, as apns.Client.Send does: after the
// first request (and during, the moment it is in flight) it asks BeforeResend and, only when that allows it,
// sends once more. Both requests are recorded in the wrapped fake.
type expiringSender struct {
	*fakeAPNs
	during func()
}

func (e *expiringSender) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	res, err := e.fakeAPNs.Send(ctx, n)
	if err != nil || n.PushType != apns.PushAlert {
		return res, err
	}
	if e.during != nil {
		e.during()
	}
	if n.BeforeResend != nil {
		if err := n.BeforeResend(ctx); err != nil {
			return apns.Result{Status: http.StatusForbidden, Reason: "ExpiredProviderToken"}, err
		}
	}
	return e.fakeAPNs.Send(ctx, n)
}

// quietNightRig is the guardrail rig with quiet hours 22:00-07:00 and the morning alert muted.
func quietNightRig(now *time.Time) (*Service, *coachPushData, *fakeAPNs) {
	s, base, ap := coachPushRig(now)
	base.claims.recipient.Prefs = model.NotificationPrefs{
		QuietHours: &model.QuietHours{From: "22:00", To: "07:00"},
		Categories: map[string]bool{model.NotifyMorningScore: false},
	}
	base.avail[13].State = periodization.AvailabilityRed
	return s, base, ap
}

type afterGuardrailClaimStore struct {
	*coachPushData
	afterClaim func()
	claimed    bool
}

func (s *afterGuardrailClaimStore) ClaimGuardrail(ctx context.Context, user uuid.UUID, day, since string, open bool, grant *model.Consent) (bool, error) {
	claimed, err := s.coachPushData.ClaimGuardrail(ctx, user, day, since, open, grant)
	s.claimed = claimed
	if claimed && s.afterClaim != nil {
		s.afterClaim()
	}
	return claimed, err
}

func TestGuardrailDispatchRequiresAdmittingGrant(t *testing.T) {
	for _, tc := range []struct {
		name        string
		beforeRetry bool
		wantPushes  int
	}{
		{"withdrawal after claim", false, 0},
		{"withdrawal and regrant before resend", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			s, base, ap := quietNightRig(&now)
			st := &afterGuardrailClaimStore{coachPushData: base}
			s.CoachStore = st
			if tc.beforeRetry {
				s.APNs = &expiringSender{fakeAPNs: ap, during: func() {
					replacement := *base.user.Consent
					replacement.ID++
					base.user.Consent = &replacement
				}}
			} else {
				st.afterClaim = func() { base.user.Consent = nil }
			}
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}}); err != nil {
				t.Fatal(err)
			}
			if !st.claimed {
				t.Fatal("the guardrail never reached the claim")
			}
			if got := len(guardrailAlerts(ap)); got != tc.wantPushes {
				t.Fatalf("guardrail requests to APNs: got %d, want %d", got, tc.wantPushes)
			}
		})
	}
}

// X4 (Codex r2): the binding read is the last blocking call before APNs. Quiet hours (or midnight) that
// begin during it win: the post-claim check passed at 21:59:59, the read returns at 22:00:01, and nothing
// goes to APNs; the claim goes back with its period. Without the clock jump the same read sends once and
// keeps the claim.
func TestGuardrailQuietHoursBeginDuringBindingRead(t *testing.T) {
	for _, c := range []struct {
		name      string
		advanceTo time.Time
		pushes    int // guardrail pushes to APNs
		claims    int
	}{
		{"quiet hours begin during the read", time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC), 0, 0},
		{"the day ends during the read", time.Date(2027, 1, 19, 0, 0, 1, 0, time.UTC), 0, 0},
		{"control: no clock jump", time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC), 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
			s, base, ap := quietNightRig(&now)
			f := &bindingClockStore{fakeStore: base.claims, now: &now, advanceTo: c.advanceTo}
			s.St = f
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}}); err != nil {
				t.Fatal(err)
			}
			if f.reads == 0 {
				t.Fatal("the binding was never read after the claim, the test would pass vacuously")
			}
			if n := len(guardrailAlerts(ap)); n != c.pushes {
				t.Fatalf("guardrail pushes to APNs %d, want %d", n, c.pushes)
			}
			if n := guardrailClaims(base.claims); n != c.claims || (base.period != nil) != (c.claims == 1) {
				t.Fatalf("claims %v, period %v, want %d claims", base.claims.claims, base.period, c.claims)
			}
		})
	}
}

// X4 (Codex r2): the resend after an expired provider token is the other late send. A clock that crossed
// into quiet hours while the first request was in flight stops it (one request, not two; no failure and no
// retry for the event); without the crossing the resend goes out.
func TestGuardrailQuietHoursBeginBeforeTheResend(t *testing.T) {
	for _, c := range []struct {
		name      string
		advanceTo time.Time
		pushes    int
		claims    int
	}{
		{"quiet hours begin during the first request", time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC), 1, 0},
		{"control: no clock jump", time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC), 2, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
			s, base, ap := quietNightRig(&now)
			s.APNs = &expiringSender{fakeAPNs: ap, during: func() { now = c.advanceTo }}
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}}); err != nil {
				t.Fatalf("a resend stopped by quiet hours is no failure: %v", err)
			}
			if n := len(guardrailAlerts(ap)); n != c.pushes {
				t.Fatalf("guardrail requests to APNs %d, want %d (the resend must not follow)", n, c.pushes)
			}
			if n := guardrailClaims(base.claims); n != c.claims || (base.period != nil) != (c.claims == 1) {
				t.Fatalf("claims %v, period %v, want %d claims", base.claims.claims, base.period, c.claims)
			}
		})
	}
}

// X4 (Codex r3, Z1): a device APNs answered is not a delivery. A stale token answered 410, or a final
// refusal, and then quiet hours stopped the other device: nobody got the alert, so the claim goes back
// with its period (there is no timeout to end it otherwise). Control: without the clock jump the live device
// takes the push and the claim stays.
func TestGuardrailGatedAfterAnsweredDeviceReleasesTheClaim(t *testing.T) {
	live := model.PushToken{DeviceID: uuid.New(), Token: "bbbb", Env: apns.Production, Locale: "de"}
	dead := model.PushToken{DeviceID: uuid.New(), Token: "dead-aaaa", Env: apns.Sandbox, Locale: "en"}
	first := model.PushToken{DeviceID: uuid.New(), Token: "aaaa", Env: apns.Sandbox, Locale: "en"}
	for _, c := range []struct {
		name   string
		tokens []model.PushToken
		refuse bool
		jump   bool
		pushes int // guardrail requests to APNs
		claims int
	}{
		{"410 Gone, then quiet hours", []model.PushToken{dead, live}, false, true, 1, 0},
		{"final refusal, then quiet hours", []model.PushToken{first, live}, true, true, 1, 0},
		{"control: 410 Gone, the live device takes it", []model.PushToken{dead, live}, false, false, 2, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
			s, base, ap := quietNightRig(&now)
			base.claims.recipient.Tokens = c.tokens
			ap.refuse = c.refuse
			ap.onSend = func(n apns.Notification) {
				if c.jump && n.PushType == apns.PushAlert && bytes.Contains(n.Payload, []byte(model.NotifyCoachGuardrail)) {
					now = time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC) // quiet hours begin while the first request is in flight
				}
			}
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}}); err != nil {
				t.Fatal(err)
			}
			if n := len(guardrailAlerts(ap)); n != c.pushes {
				t.Fatalf("guardrail requests to APNs %d, want %d", n, c.pushes)
			}
			if n := guardrailClaims(base.claims); n != c.claims || (base.period != nil) != (c.claims == 1) {
				t.Fatalf("claims %v, period %v, want %d claims: an answered device is no delivery", base.claims.claims, base.period, c.claims)
			}
		})
	}
}

// failingRelease is the rig's notification store whose release fails (a database error).
type failingRelease struct{ *fakeStore }

func (failingRelease) ReleaseNotification(context.Context, uuid.UUID, string, string) error {
	return errors.New("release failed")
}

// R2 (security review of the Codex r1 round): a release that fails after quiet hours began is logged
// without the user and does not fail the event: a redelivery would find the period and send nothing, and
// its "handle event failed" line would carry the user's fields only because of a guardrail.
func TestGuardrailFailedReleaseDoesNotFailTheEvent(t *testing.T) {
	now := time.Date(2027, 1, 18, 21, 59, 59, 0, time.UTC)
	s, base, ap := coachPushRig(&now)
	base.claims.recipient.Prefs = model.NotificationPrefs{
		QuietHours: &model.QuietHours{From: "22:00", To: "07:00"},
		Categories: map[string]bool{model.NotifyMorningScore: false},
	}
	base.avail[13].State = periodization.AvailabilityRed
	f := &quietAfterClaimStore{coachPushData: base, now: &now, advanceTo: time.Date(2027, 1, 18, 22, 0, 1, 0, time.UTC)}
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: coachPushPolicy}, Now: s.Now}
	s.CoachStore = f
	s.St = failingRelease{base.claims}

	if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: "2027-01-18"}}); err != nil {
		t.Fatalf("a failed release failed the event: %v", err)
	}
	if n := len(guardrailAlerts(ap)); n != 0 {
		t.Fatalf("guardrail pushes %d after quiet hours began, want none", n)
	}
}

// X3 through notify: every brief is an observation. A GREEN day ends the period (the next YELLOW or RED
// alerts again), an UNKNOWN day keeps it, and a repeat in the period alerts once.
func TestGuardrailAlertsOncePerPeriodAcrossGreenAndUnknownDays(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	states := []string{
		periodization.AvailabilityYellow,  // alerts
		periodization.AvailabilityUnknown, // keeps the period
		periodization.AvailabilityRed,     // the same period
		periodization.AvailabilityGreen,   // ends it
		periodization.AvailabilityRed,     // a new period: alerts
		periodization.AvailabilityYellow,  // the same
	}
	var alerts []int
	for day, state := range states {
		f.avail[13].State = state
		before := len(guardrailAlerts(ap))
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}}); err != nil {
			t.Fatal(err)
		}
		if len(guardrailAlerts(ap)) > before {
			alerts = append(alerts, day)
		}
		now = now.AddDate(0, 0, 1)
	}
	if want := []int{0, 4}; !reflect.DeepEqual(alerts, want) {
		t.Fatalf("guardrail alerts on days %v, want %v", alerts, want)
	}
	if len(f.observed) != len(states) || f.observed[1].Availability != periodization.AvailabilityUnknown || f.observed[1].Since != "" {
		t.Fatalf("a day without a guardrail must still be observed: %+v", f.observed)
	}
}
