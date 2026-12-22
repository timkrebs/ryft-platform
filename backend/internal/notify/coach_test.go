package notify

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestMorningBriefBodyByteEqual(t *testing.T) {
	day := "2027-01-18"
	want := []byte(`{"aps":{"alert":{"body":"Your daily brief is ready whenever you are.","title-loc-args":["72%"],"title-loc-key":"MORNING_SCORE_TITLE"},"category":"MORNING_SCORE","mutable-content":1,"sound":"default","thread-id":"MORNING_SCORE"},"ryft":{"category":"MORNING_SCORE","day":"2027-01-18","url":"https://ryftlab.de/day/2027-01-18"}}`)
	for i, state := range []string{model.StateBalanced, model.StateStrained, model.StateDepleted, "", model.StateBalanced} {
		readiness := 40 + i
		if got := Morning(day, 72, &readiness, state, time.UTC, "en", true).Payload(); !bytes.Equal(got, want) {
			t.Fatalf("morning payload = %s", got)
		}
		before := Morning(day, 72, &readiness, state, time.UTC, "en", false).Payload()
		if got := Morning(day, 72, &readiness, state, time.UTC, "en", false).Payload(); !bytes.Equal(got, before) {
			t.Fatalf("ordinary morning payload changed: %s", got)
		}
	}
}

func TestGuardrailQuietPrefsExpiry(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	m := Guardrail(now.Format(time.DateOnly), "en")
	if m.Expiration() != apns.Immediately || len(m.BodyArgs) != 0 || len(m.TitleArgs) != 0 {
		t.Fatalf("guardrail delivery = %+v", m)
	}
	prefs := model.NotificationPrefs{Categories: map[string]bool{m.Category: false},
		QuietHours: &model.QuietHours{From: "23:00", To: "09:00"}}
	if Allowed(prefs, m.Category) {
		t.Fatal("muted guardrail allowed")
	}
	if until, quiet := QuietUntil(prefs, now); !quiet || until != now.Add(time.Hour) {
		t.Fatalf("quiet hours ended at %s, quiet = %v", until, quiet)
	}
}

type coachPushData struct {
	coach.Store
	CoachStore
	user              model.User
	avail             [14]model.Availability
	noFuel, failBrief bool
	claims            *fakeStore
	period            *guardrailPeriod             // nil: none
	observed          []store.GuardrailObservation // every observation, in order
	onGuardedStep     func(string)
	rolloutRead       func() ([]model.FeatureFlag, error)
}

func (f *coachPushData) Flags(context.Context) ([]model.FeatureFlag, error) {
	if f.rolloutRead != nil {
		return f.rolloutRead()
	}
	out := []model.FeatureFlag{}
	for _, name := range []string{model.FlagNutrition, model.FlagTodayRecommendation} {
		out = append(out, model.FeatureFlag{Key: name, Enabled: true, AllowUserIDs: []uuid.UUID{f.user.ID}})
	}
	return out, nil
}

const coachPushPolicy = "2026-11-26"

func pushPolicy() coach.Policy {
	return coach.Policy{Version: coachPushPolicy, Pilot: func(v string) bool { return v == coachPushPolicy }}
}

func (f *coachPushData) HealthGrantCurrent(_ context.Context, _ uuid.UUID, grant *model.Consent) (bool, error) {
	return grant != nil && f.user.Consent != nil && grant.ID == f.user.Consent.ID, nil
}

func (f *coachPushData) HoldGuardedPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken,
	grant *model.Consent, afterGrant func() error, checkRollout func([]model.FeatureFlag) error) (func(), bool, error) {
	current, err := f.HealthGrantCurrent(ctx, user, grant)
	if err != nil {
		return nil, false, err
	}
	if !current {
		return nil, false, store.ErrConsentRequired
	}
	step := func(name string) {
		if f.onGuardedStep != nil {
			f.onGuardedStep(name)
		}
	}
	step("grant-lock")
	var releaseRow func()
	release := sync.OnceFunc(func() {
		if releaseRow != nil {
			releaseRow()
		}
		step("transaction release")
	})
	if err := afterGrant(); err != nil {
		release()
		return nil, false, err
	}
	step("row")
	releaseRow, err = f.claims.HoldPushBinding(ctx, user, token)
	if err != nil {
		release()
		return nil, false, err
	}
	step("flag")
	rollout, readErr := f.Flags(ctx)
	if readErr != nil {
		release()
		return nil, false, store.ErrRolloutRead
	}
	if err := checkRollout(rollout); err != nil {
		release()
		return nil, false, err
	}
	all, err := f.claims.Flags(ctx)
	if err != nil {
		release()
		return nil, false, store.ErrPushFlagRead
	}
	for _, flag := range all {
		if flag.Key == model.FlagPushEnabled {
			return release, flag.Enabled, nil
		}
	}
	return release, true, nil
}

func (f *coachPushData) CoachSubject(context.Context, uuid.UUID) (model.User, error) {
	return f.user, nil
}
func (f *coachPushData) CoachPending(context.Context, uuid.UUID, string) ([]store.CoachPending, error) {
	return nil, nil
}
func (f *coachPushData) CoachBriefMorning(_ context.Context, _ uuid.UUID, _, day string, _ bool, _ func(store.CheckinFacts) int) ([]model.DailyScore, map[string]int, error) {
	if f.failBrief {
		return nil, nil, errors.New("private day recover 6.0–10.0")
	}
	r := 72
	return []model.DailyScore{{Day: day, Recovery: &r, WearableNight: true, BaselineDays: 7}}, nil, nil
}

func (*coachPushData) TrainingLoadDays(context.Context, uuid.UUID, string, string) ([]store.TrainingLoadDay, error) {
	return nil, nil
}
func (*coachPushData) TrainingLoadWorkouts(context.Context, uuid.UUID, time.Time, time.Time) ([]store.TrainingLoadWorkout, error) {
	return nil, nil
}
func (*coachPushData) FirstCompletedSessionStart(context.Context, uuid.UUID) (*time.Time, error) {
	return nil, nil
}
func (*coachPushData) StoredNights(context.Context, uuid.UUID, string, string) ([]store.StoredNight, error) {
	return nil, nil
}
func (f *coachPushData) ReadCoachBriefNutrition(_ context.Context, _ uuid.UUID, _ string, _ time.Time, _ *time.Location,
	grant *model.Consent, _, _, _ bool, _ func(string) bool) (store.CoachBriefNutrition, error) {
	n := store.CoachBriefNutrition{Consented: grant != nil, HasGoal: true, HasProfile: true}
	if grant == nil {
		return n, nil
	}
	n.Plan = &store.CoachBriefPlan{CoachingPlan: model.CoachingPlan{EnergyKcal: 2300}}
	n.Availability = f.avail
	n.TodayEvidence.Availability = f.avail[13]
	if !f.noFuel {
		for i := 11; i < 14; i++ {
			amount := 2200.
			n.TodayEvidence.History[i] = energy.BriefFuelDay{Day: energy.Day{Intake: &amount, IntakeConfirmed: true}, FrozenEnergy: 2300}
		}
	}
	return n, nil
}

// guardrailPeriod is the account's running period, as the coach_guardrail_periods row holds it.
type guardrailPeriod struct{ claimed, seen string }

// ObserveGuardrailPeriod follows store.ObserveGuardrailPeriod with the same rule (store.GuardrailPeriodEnds).
func (f *coachPushData) ObserveGuardrailPeriod(_ context.Context, _ uuid.UUID, o store.GuardrailObservation, grant *model.Consent) error {
	f.observed = append(f.observed, o)
	if grant == nil || f.period == nil {
		return nil
	}
	if o.Day < f.period.claimed { // a brief computed late, dated before the claim: not part of this period
		return nil
	}
	if store.GuardrailPeriodEnds(f.period.claimed, o) { // a period has no timeout
		f.period = nil
		return nil
	}
	f.period.seen = max(f.period.seen, o.Day)
	return nil
}

// ClaimGuardrail follows store.ClaimGuardrail: one claim per period, from the period row.
func (f *coachPushData) ClaimGuardrail(ctx context.Context, user uuid.UUID, day, since string, open bool, _ *model.Consent) (bool, error) {
	if f.period != nil {
		if !store.GuardrailPeriodEnds(f.period.claimed, store.GuardrailObservation{Day: day, Since: since, Open: open}) {
			f.period.seen = max(f.period.seen, day)
			return false, nil
		}
		f.period = nil
	}
	claimed, err := f.claims.ClaimNotification(ctx, user, day, model.NotifyCoachGuardrail)
	f.period = &guardrailPeriod{claimed: day, seen: day}
	return claimed, err
}

// release is the fakeStore's ReleaseNotification hook: a guardrail claim takes the period it opened.
func (f *coachPushData) release(day, category string) {
	if category == model.NotifyCoachGuardrail && f.period != nil && f.period.claimed == day {
		f.period = nil
	}
}

func coachPushRig(now *time.Time) (*Service, *coachPushData, *fakeAPNs) {
	s, st, ap := service(*now, model.NotificationPrefs{})
	st.recipient.Tokens = st.recipient.Tokens[:1]
	st.recipient.Loc = time.UTC
	r := 72
	st.morning.Recovery = &r
	s.Now = func() time.Time { return *now }
	f := &coachPushData{user: model.User{ID: st.recipient.ID, TZ: "UTC", Consent: &model.Consent{ID: 1, PolicyVersion: coachPushPolicy}}, claims: st}
	st.onRelease = f.release
	s.Coach = &coach.Coach{St: f, Policy: pushPolicy(), Now: s.Now}
	s.CoachStore = f
	return s, f, ap
}

func TestMorningScoreImpliesBriefMorningInput(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	day := now.Format(time.DateOnly)
	rows, _, err := f.CoachBriefMorning(t.Context(), f.user.ID, day, day, false, nil)
	if err != nil || len(rows) != 1 || !coach.MorningInput(day, map[string]model.DailyScore{day: rows[0]}, nil) {
		t.Fatal("a wearable recovery qualifies as a morning brief input")
	}
	f.failBrief = true
	if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: day}}); err == nil {
		t.Fatal("guardrail read error must be retryable")
	}
	if len(ap.sent) != 2 {
		t.Fatal("the morning notification must be sent despite a failed brief read")
	}
	assertAlert(t, ap.sent[1].Payload, map[string]any{
		"title-loc-key": "MORNING_SCORE_TITLE", "title-loc-args": []string{"72%"},
		"body": Render("MORNING_SCORE_BODY_BRIEF", nil, "en"),
	})
	assertPushAccount(t, ap.sent[1].Payload, f.user.ID, map[string]string{
		"category": model.NotifyMorningScore, "day": day, "url": site + "/day/" + day})
}

func TestGuardrailYellowYellowVsYellowRed(t *testing.T) {
	account := uuid.New()
	sequence := func(second string) [][]byte {
		now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
		s, f, ap := coachPushRig(&now)
		f.user.ID, f.claims.recipient.ID = account, account
		var out [][]byte
		for i, state := range []string{periodization.AvailabilityYellow, second} {
			f.avail[13-i].State = periodization.AvailabilityYellow
			f.avail[13].State = state
			day := now.Format(time.DateOnly)
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: day}}); err != nil {
				t.Fatal(err)
			}
			now = now.AddDate(0, 0, 1)
		}
		for _, n := range ap.sent {
			if n.PushType == apns.PushAlert {
				out = append(out, n.Payload)
			}
		}
		return out
	}
	hold, escalation := sequence(periodization.AvailabilityYellow), sequence(periodization.AvailabilityRed)
	if len(hold) != 3 || !bytes.Contains(hold[1], []byte(model.NotifyCoachGuardrail)) || !reflect.DeepEqual(hold, escalation) {
		t.Fatal("the complete alert sequence must be byte-equal across the period")
	}
	assertPushAccount(t, hold[1], account, map[string]string{
		"category": model.NotifyCoachGuardrail, "day": "2027-01-18", "url": site + "/day/2027-01-18"})
}

func TestGuardrailPeriod(t *testing.T) {
	yellow, red, green, unknown := periodization.AvailabilityYellow, periodization.AvailabilityRed, periodization.AvailabilityGreen, periodization.AvailabilityUnknown
	states := [14]string{green, "", yellow, unknown, "", yellow, unknown, red, "", "", "", "", "", red}
	if i, open := scoring.GuardrailPeriod(states); i != 2 || open {
		t.Fatalf("period starts at %d, open=%t", i, open)
	}
	states[0] = ""
	if i, open := scoring.GuardrailPeriod(states); i != 2 || !open {
		t.Fatalf("open period starts at %d, open=%t", i, open)
	}
	states[9] = green
	if i, open := scoring.GuardrailPeriod(states); i != 13 || open {
		t.Fatalf("GREEN restarted period at %d, open=%t", i, open)
	}

	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	for day, closed := range []bool{true, false, true, false} {
		f.noFuel = closed
		f.avail[13-day].State = yellow
		f.avail[13].State = red
		if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}}); err != nil {
			t.Fatal(err)
		}
		now = now.AddDate(0, 0, 1)
	}
	if ap.count(apns.PushAlert) != 5 {
		t.Fatal("the late and flapping gate should send one guardrail")
	}
}

func TestPushKillSwitchReleasesGuardrailClaim(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	f.claims.recipient.Prefs.Categories = map[string]bool{model.NotifyMorningScore: false}
	f.avail[13].State = periodization.AvailabilityRed
	f.claims.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
	event := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}}
	if err := s.Handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 0 || f.period != nil || len(f.claims.claims) != 0 || len(f.observed) != 1 {
		t.Fatal("expected the guardrail observation with no APNs request or remaining claim")
	}
	f.claims.flags[0].Enabled = true
	f.claims.flags[0].RolloutPct = 100
	if err := s.Handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if ap.count(apns.PushAlert) != 1 || f.period == nil {
		t.Fatal("expected one guardrail alert and a retained period claim after re-enabling delivery")
	}
}

// X3 (Codex r3, Z2): a period has no timeout, so it ends only where a brief observes a GREEN day. Every
// account served the guardrail is observed, whatever its push channel says (a muted category, no device
// token, no APNs client); otherwise weeks of GREEN days go unseen and the old period hides the alert of the
// next one. A RED day in the same state sends nothing and keeps the period.
func TestGuardrailObservesWithoutAPushChannel(t *testing.T) {
	green, red := periodization.AvailabilityGreen, periodization.AvailabilityRed
	mute := func(_ *Service, f *coachPushData) {
		f.claims.recipient.Prefs.Categories = map[string]bool{model.NotifyCoachGuardrail: false}
	}
	noToken := func(_ *Service, f *coachPushData) { f.claims.recipient.Tokens = nil }
	for _, c := range []struct {
		name   string
		setup  func(*Service, *coachPushData)
		state  string
		period bool // the period row is still there
	}{
		{"category muted, GREEN day", mute, green, false},
		{"no device token, GREEN day", noToken, green, false},
		{"no APNs client, GREEN day", func(s *Service, _ *coachPushData) { s.apns = nil }, green, false},
		{"control: category muted, RED day", mute, red, true},
		{"control: no device token, RED day", noToken, red, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			s, f, ap := coachPushRig(&now)
			c.setup(s, f)
			f.period = &guardrailPeriod{claimed: "2027-01-17", seen: "2027-01-17"}
			f.avail[13].State = c.state
			if c.state == red {
				f.avail[12].State = red // the same period, started on the claim day
			}
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: "2027-01-18"}}); err != nil {
				t.Fatal(err)
			}
			if (f.period != nil) != c.period {
				t.Fatalf("period %v after a %s day, want it kept = %t", f.period, c.state, c.period)
			}
			if len(f.observed) != 1 {
				t.Fatalf("observations %d, want one", len(f.observed))
			}
			if n := len(guardrailAlerts(ap)); n != 0 || guardrailClaims(f.claims) != 0 {
				t.Fatalf("guardrail pushes %d, claims %v: nothing may be claimed or sent", n, f.claims.claims)
			}
		})
	}
}

func TestEndOfDayScoredSendsNoPush(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly), Due: model.CoachDueEndOfDay}}); err != nil || len(ap.sent) != 0 {
		t.Fatal("end-of-day work must not send a push", err)
	}
}

type guardrailFlagStore struct {
	*coachPushData
	flags []model.FeatureFlag
}

func (f *guardrailFlagStore) Flags(context.Context) ([]model.FeatureFlag, error) { return f.flags, nil }

// "nutrition nobody" is the beta's state (owner, 2026-12-10, D433): nutrition.enabled at 0 % with an empty
// allow-list. The guardrail sends nothing to any account, even one listed for today.recommendation.
func TestGuardrailRecommendationRollout(t *testing.T) {
	for _, mode := range []string{"absent", "outside", "nutrition nobody", "listed"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			s, data, ap := coachPushRig(&now)
			data.claims.recipient.Prefs.Categories = map[string]bool{model.NotifyMorningScore: false}
			data.avail[13].State = periodization.AvailabilityRed
			nutrition := model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, RolloutPct: 100}
			f := &guardrailFlagStore{data, []model.FeatureFlag{nutrition}}
			recommendation := model.FeatureFlag{Key: model.FlagTodayRecommendation, Enabled: true, AllowUserIDs: []uuid.UUID{uuid.New()}}
			if mode == "listed" || mode == "nutrition nobody" {
				recommendation.AllowUserIDs = []uuid.UUID{data.user.ID}
			}
			if mode == "nutrition nobody" {
				f.flags[0].RolloutPct = 0
			}
			if mode != "absent" {
				f.flags = append(f.flags, recommendation)
			}
			s.Coach.St = f
			day := now.Format(time.DateOnly)
			event := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: data.user.ID, Day: day}}
			if err := s.Handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			_, claimed := data.claims.claims[key(day, model.NotifyCoachGuardrail)]
			want := 0
			if mode == "listed" {
				want = 1
			}
			if claimed != (want == 1) || ap.count(apns.PushAlert) != want || len(data.observed) != want {
				t.Fatalf("guardrail claim=%t alerts=%d observations=%d", claimed, ap.count(apns.PushAlert), len(data.observed))
			}
			if mode != "listed" {
				// D433: a guardrail skipped while the flag was off wrote no claim, so a redelivery of the same
				// day's event after the flag is on is its first send, under the claim (class 4: once only).
				// A further redelivery sends nothing.
				t.Run("redelivery after enable sends at most once", func(t *testing.T) {
					recommendation.AllowUserIDs = []uuid.UUID{data.user.ID}
					f.flags = []model.FeatureFlag{nutrition, recommendation}
					for range 2 {
						if err := s.Handle(t.Context(), event); err != nil {
							t.Fatal(err)
						}
					}
					_, claimed := data.claims.claims[key(day, model.NotifyCoachGuardrail)]
					if !claimed || ap.count(apns.PushAlert) != 1 {
						t.Fatalf("guardrail after enable: claim=%t alerts=%d, want one claim and one alert",
							claimed, ap.count(apns.PushAlert))
					}
				})
			}
		})
	}
}

func TestGuardrailRechecksRolloutAtWrite(t *testing.T) {
	for _, rollout := range []string{model.FlagNutrition, model.FlagTodayRecommendation, "read error"} {
		for _, when := range []string{"after claim", "before resend"} {
			t.Run(rollout+"/"+when, func(t *testing.T) {
				now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
				s, base, ap := quietNightRig(&now)
				all, _ := base.Flags(t.Context())
				closeGate := func() {
					base.rolloutRead = func() ([]model.FeatureFlag, error) {
						if rollout == "read error" {
							return nil, errors.New("unavailable")
						}
						fresh := append([]model.FeatureFlag(nil), all...)
						for i := range fresh {
							if fresh[i].Key == rollout {
								fresh[i].AllowUserIDs = nil
							}
						}
						return fresh, nil
					}
				}
				st := &afterGuardrailClaimStore{coachPushData: base}
				s.CoachStore = st
				want := 0
				if when == "after claim" {
					st.afterClaim = closeGate
				} else {
					want = 1
					s.apns = &expiringSender{fakeAPNs: ap, during: closeGate}
				}
				event := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: now.Format(time.DateOnly)}}
				err := s.Handle(t.Context(), event)
				if !st.claimed || guardrailClaims(base.claims) != 0 || len(guardrailAlerts(ap)) != want || base.period != nil {
					t.Fatalf("claimed=%t writes=%d want=%d period released=%t err=%v", st.claimed, len(guardrailAlerts(ap)), want, base.period == nil, err)
				}
				if rollout != "read error" {
					if err != nil {
						t.Fatalf("gated delivery: %v", err)
					}
					return
				}
				if !errors.Is(err, errPushFlagRead) {
					t.Fatalf("want retryable flag read error, got %v", err)
				}
				// Before a resend the first request already reached APNs and was refused
				// for an expired provider token. Only the recovered delivery is accepted.
				base.rolloutRead, st.afterClaim, s.apns = nil, nil, ap
				for range 2 {
					if err := s.Handle(t.Context(), event); err != nil {
						t.Fatal(err)
					}
				}
				accepted := base.claims.claims[key(event.Scored.Day, model.NotifyCoachGuardrail)]
				if accepted != 1 || base.period == nil || len(guardrailAlerts(ap)) != want+1 {
					t.Fatalf("after redelivery: accepted=%d period=%v total writes=%d", accepted, base.period, len(guardrailAlerts(ap)))
				}
			})
		}
	}
}
