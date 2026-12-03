package notify

import (
	"context"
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
