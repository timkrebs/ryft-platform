package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// guardrailClaims are the COACH_GUARDRAIL claims the store holds.
func guardrailClaims(st *fakeStore) int {
	n := 0
	for k := range st.claims {
		if strings.HasSuffix(k, "/"+model.NotifyCoachGuardrail) {
			n++
		}
	}
	return n
}

// guardrailAlerts are the alerts sent for COACH_GUARDRAIL.
func guardrailAlerts(ap *fakeAPNs) []apns.Notification {
	var out []apns.Notification
	for _, n := range ap.sent {
		if n.PushType == apns.PushAlert && bytes.Contains(n.Payload, []byte(model.NotifyCoachGuardrail)) {
			out = append(out, n)
		}
	}
	return out
}

// coachLogRun handles one scored event with the real logx handler and the fields notify's main
// attaches (cmd/notify fieldsOf: the user and the request), and returns every line written.
func coachLogRun(t *testing.T, setup func(*coachPushData, *fakeStore, *fakeAPNs)) (lines []map[string]any, raw []string, ap *fakeAPNs, err error) {
	t.Helper()
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	var logs bytes.Buffer
	s.Log = logx.NewWriter(&logs, "notify", slog.LevelDebug)
	f.avail[13].State = periodization.AvailabilityRed
	setup(f, f.claims, ap)
	ctx := logx.WithFields(t.Context(), &logx.Fields{UserID: f.user.ID.String(), RequestID: "req-1"})
	err = s.Handle(ctx, events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}})
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			t.Fatalf("not a JSON line: %s", line)
		}
		lines, raw = append(lines, m), append(raw, line)
	}
	return lines, raw, ap, err
}

// D361: nothing the guardrail did is written next to a user. A line with user_id says nothing
// of coach or guardrail; a line about the coach push carries no user, request, day, device or
// reason; and no line carries a value, a code or the day of the guardrail path.
func TestNoCoachValueInLogs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setup     func(*coachPushData, *fakeStore, *fakeAPNs)
		wantErr   bool
		wantLine  string // the line about the coach push (without a user) the path must write; "" none
		wantSends int    // guardrail alerts handed to APNs
	}{
		{name: "sent", setup: func(*coachPushData, *fakeStore, *fakeAPNs) {}, wantSends: 1},
		{name: "refused", setup: func(_ *coachPushData, _ *fakeStore, ap *fakeAPNs) { ap.refuse = true }, wantLine: "apns refused", wantSends: 1},
		{name: "refused, busy", setup: func(_ *coachPushData, _ *fakeStore, ap *fakeAPNs) { ap.refuse, ap.status = true, 429 },
			wantErr: true, wantLine: "apns refused", wantSends: 1},
		{name: "binding changed", setup: func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.move("aaaa") }},
		{name: "binding unreadable", setup: func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.checkErr = errors.New("db down") },
			wantErr: true, wantLine: "check push binding"},
		{name: "binding busy", setup: func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.checkErr = store.ErrPushBindingBusy },
			wantErr: true, wantLine: "check push binding"},
		{name: "rollout read failed", setup: func(f *coachPushData, _ *fakeStore, _ *fakeAPNs) {
			f.onGuardedStep = func(step string) {
				if step == "flag" {
					f.rolloutRead = func() ([]model.FeatureFlag, error) { return nil, errors.New("private") }
				}
			}
		}, wantErr: true, wantLine: "push flag unavailable"},
		{name: "brief read failed", setup: func(f *coachPushData, _ *fakeStore, _ *fakeAPNs) { f.failBrief = true }, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines, raw, ap, err := coachLogRun(t, tc.setup)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %t", err, tc.wantErr)
			}
			if got := len(guardrailAlerts(ap)); got != tc.wantSends {
				t.Fatalf("guardrail alerts = %d, want %d", got, tc.wantSends)
			}
			if tc.name == "brief read failed" && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "6.0")) {
				t.Fatalf("the error text carries brief values: %v", err)
			}
			coachLines, found := 0, tc.wantLine == ""
			for i, line := range lines {
				// Timestamp fractions can contain the same digits as a brief value.
				stamp, content, ok := strings.Cut(raw[i], ",")
				if !ok || !strings.HasPrefix(stamp, `{"time":`) {
					t.Fatalf("expected the leading log timestamp: %s", raw[i])
				}
				text := strings.ToLower(content)
				if _, hasUser := line["user_id"]; hasUser && (strings.Contains(text, "coach") || strings.Contains(text, "guardrail")) {
					t.Errorf("a line with user_id names the coach: %s", raw[i])
				}
				if line["category"] == "coach" {
					coachLines++
					for k := range line {
						switch k {
						case "time", "level", "msg", "service", "category", "status", "sqlstate", "class":
						default:
							t.Errorf("a coach line carries %q: %s", k, raw[i])
						}
					}
					found = found || line["msg"] == tc.wantLine
				}
				for _, sensitive := range []string{model.NotifyCoachGuardrail, "availability_red", "recover", "6.0", "10.0", "private"} {
					if strings.Contains(content, sensitive) {
						t.Errorf("a line contains %q: %s", sensitive, raw[i])
					}
				}
			}
			if !found {
				t.Errorf("no coach line %q was written, the test would pass vacuously", tc.wantLine)
			}
			if tc.wantLine == "" && coachLines != 0 {
				t.Errorf("the path wrote %d coach lines, want none", coachLines)
			}
		})
	}
}

func TestGuardrailIsDeliverNowOrNever(t *testing.T) {
	_, _, ap, err := coachLogRun(t, func(*coachPushData, *fakeStore, *fakeAPNs) {})
	alerts := guardrailAlerts(ap)
	if err != nil || len(alerts) != 1 || alerts[0].Expiration != apns.Immediately {
		t.Fatalf("guardrail alerts = %+v, %v", alerts, err)
	}
}

// Quiet hours never defer the guardrail. With the morning alert muted, they drop it without
// a claim and the next day sends it; with the morning alert deferring, the redelivery runs the
// guardrail again once quiet hours end.
func TestGuardrailQuietHoursNeverDeferTheEvent(t *testing.T) {
	quiet := &model.QuietHours{From: "23:00", To: "09:00"}

	t.Run("morning muted", func(t *testing.T) {
		now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
		s, f, ap := coachPushRig(&now)
		f.claims.recipient.Prefs = model.NotificationPrefs{QuietHours: quiet, Categories: map[string]bool{model.NotifyMorningScore: false}}
		f.avail[13].State = periodization.AvailabilityRed
		send := func() error {
			return s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}})
		}
		err := send()
		if _, deferred := events.Deferred(err); err != nil || deferred || len(guardrailAlerts(ap)) != 0 || guardrailClaims(f.claims) != 0 {
			t.Fatalf("quiet-hours guardrail: err %v, alerts %d, claims %v", err, len(guardrailAlerts(ap)), f.claims.claims)
		}
		now = now.Add(26 * time.Hour) // the next day, outside quiet hours
		if err := send(); err != nil || len(guardrailAlerts(ap)) != 1 {
			t.Fatalf("the next day: err %v, alerts %d", err, len(guardrailAlerts(ap)))
		}
	})

	t.Run("morning deferring", func(t *testing.T) {
		now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
		s, f, ap := coachPushRig(&now)
		f.claims.recipient.Prefs = model.NotificationPrefs{QuietHours: quiet}
		f.avail[13].State = periodization.AvailabilityRed
		ev := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}}
		err := s.Handle(t.Context(), ev)
		if after, deferred := events.Deferred(err); !deferred || after != time.Hour || len(guardrailAlerts(ap)) != 0 || guardrailClaims(f.claims) != 0 {
			t.Fatalf("first delivery: err %v, alerts %d, claims %v", err, len(guardrailAlerts(ap)), f.claims.claims)
		}
		now = now.Add(90 * time.Minute) // the redelivery, quiet hours over
		if err := s.Handle(t.Context(), ev); err != nil || len(guardrailAlerts(ap)) != 1 || ap.count(apns.PushAlert) != 2 {
			t.Fatalf("redelivery: err %v, alerts %d of %d", err, len(guardrailAlerts(ap)), ap.count(apns.PushAlert))
		}
	})
}

func TestGuardrailBindingDeferralReleasesClaimAndPeriod(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, f, ap := coachPushRig(&now)
	f.avail[13].State = periodization.AvailabilityRed
	f.claims.recipient.Prefs = model.NotificationPrefs{Categories: map[string]bool{model.NotifyMorningScore: false}}
	day := now.Format(time.DateOnly)
	f.claims.claims[key(day, Refresh)] = 1 // The morning refresh already sent.
	var logs bytes.Buffer
	s.Log = logx.NewWriter(&logs, "notify", slog.LevelDebug)
	ctx := logx.WithFields(t.Context(), &logx.Fields{UserID: f.user.ID.String(), RequestID: "req-1"})
	ev := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: day}}
	release := takeFakeBindingSlot(t, f.claims)
	requireBindingDeferred(t, s.Handle(ctx, ev))
	if guardrailClaims(f.claims) != 0 || f.period != nil || len(ap.sent) != 0 {
		t.Fatal("deferred guardrail left a claim or period or submitted a push")
	}
	requireOnlyDecisionLogs(t, logs.String(), 2)
	release()
	for range 2 {
		if err := s.Handle(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if guardrailClaims(f.claims) != 1 || f.period == nil || len(guardrailAlerts(ap)) != 1 {
		t.Fatal("guardrail retry must send once and record the claim and period")
	}
	for _, line := range requireOnlyDecisionLogs(t, logs.String(), 6) {
		if line["category"] != Refresh && line["category"] != model.NotifyMorningScore {
			t.Errorf("unexpected decision on the scored event: %v", line)
		}
	}
}

// A refusal is final for the guardrail, as it is for the other categories: APNs answering 400
// or 403 leaves the claim, counts the push failed and does not error the event, so Pub/Sub does
// not redeliver it to the DLQ. Only a transport error, 429 and 5xx release the claim and retry.
func TestGuardrailRefusalIsFinal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		down      bool
		status    int
		wantErr   bool
		wantClaim int // guardrail claims left after the first delivery
	}{
		{name: "400", status: 400, wantClaim: 1},
		{name: "403", status: 403, wantClaim: 1},
		{name: "429", status: 429, wantErr: true},
		{name: "500", status: 500, wantErr: true},
		{name: "503", status: 503, wantErr: true},
		{name: "transport error", down: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			s, f, ap := coachPushRig(&now)
			f.avail[13].State = periodization.AvailabilityRed
			ap.refuse, ap.status, ap.down = tc.status != 0, tc.status, tc.down
			ev := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: f.user.ID, Day: now.Format(time.DateOnly)}}
			err := s.Handle(t.Context(), ev)
			if (err != nil) != tc.wantErr || guardrailClaims(f.claims) != tc.wantClaim {
				t.Fatalf("first delivery: err %v, claims %d, want error %t and %d claims", err, guardrailClaims(f.claims), tc.wantErr, tc.wantClaim)
			}
			// The redelivery, APNs well again: a refusal sends nothing more; a retryable failure sends once.
			ap.refuse, ap.down = false, false
			before := len(guardrailAlerts(ap))
			if err := s.Handle(t.Context(), ev); err != nil {
				t.Fatalf("redelivery: %v", err)
			}
			wantMore := 1
			if !tc.wantErr {
				wantMore = 0
			}
			if got := len(guardrailAlerts(ap)) - before; got != wantMore || guardrailClaims(f.claims) != 1 {
				t.Fatalf("redelivery sent %d guardrail alerts (want %d), claims %d (want 1)", got, wantMore, guardrailClaims(f.claims))
			}
		})
	}
}
