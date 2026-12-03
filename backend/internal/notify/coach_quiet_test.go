package notify

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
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

func (f *quietClockStore) CoachBriefMorning(ctx context.Context, user uuid.UUID, from, day string, flag bool) ([]model.DailyScore, map[string]int, error) {
	f.reads++
	*f.now = f.advanceTo
	return f.coachPushData.CoachBriefMorning(ctx, user, from, day, flag)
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
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: "test"}, Now: s.Now}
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
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: "test"}, Now: s.Now}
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
	s.Coach = &coach.Coach{St: f, Policy: coach.Policy{Version: "test"}, Now: s.Now}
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
