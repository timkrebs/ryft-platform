package notify

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

type senderFunc func(context.Context, apns.Notification) (apns.Result, error)

func (f senderFunc) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	return f(ctx, n)
}

// D424: each attempt uses one hold for the grant lock, binding row and flag, then checks the clock again.
func TestGuardrailTakesTheGrantLockBeforeTheBindingHold(t *testing.T) {
	attempt := []string{"grant-lock", "clock", "row", "flag", "clock", "write", "transaction release"}
	for _, tc := range []struct {
		name   string
		wrap   func(*fakeAPNs) sender
		passes int
	}{
		{"send", nil, 1},
		{"transport retry", func(ap *fakeAPNs) sender { return &retryingSender{fakeAPNs: ap} }, 2},
		{"expired provider token resend", func(ap *fakeAPNs) sender { return &expiringSender{fakeAPNs: ap} }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ap, accepted, held, _, err := guardedSend(t, nil, nil, tc.wrap)
			if accepted != 1 || err != nil || held || len(ap.sent) != tc.passes {
				t.Fatalf("accepted %d, err %v, held %v, requests %d", accepted, err, held, len(ap.sent))
			}
			want := []string{"slot"}
			for range tc.passes {
				want = append(want, attempt...)
			}
			want = append(want, "delivered aaaa", "slot release")
			if !slices.Equal(f.trace, want) {
				t.Fatalf("lock trace\n got %v\nwant %v", f.trace, want)
			}
		})
	}
	t.Run("unguarded", func(t *testing.T) {
		now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
		s, base, ap := coachPushRig(&now)
		f := &recordingBindingStore{fakeStore: base.claims}
		s.St = f
		s.apns = senderFunc(func(ctx context.Context, n apns.Notification) (apns.Result, error) {
			f.trace = append(f.trace, "send")
			return ap.Send(ctx, n)
		})
		day := now.Format(time.DateOnly)
		r := base.claims.recipient
		if err := s.deliver(t.Context(), &r, model.NotifyMorningScore, day, apns.PushAlert,
			func(string) ([]byte, string, time.Time) {
				return Message{Category: model.NotifyMorningScore, Day: day}.Payload(), "", time.Time{}
			}); err != nil {
			t.Fatal(err)
		}
		want := []string{"slot", "hold aaaa", "send", "release aaaa", "delivered aaaa", "slot release"}
		if !slices.Equal(f.trace, want) {
			t.Fatalf("lock trace\n got %v\nwant %v", f.trace, want)
		}
	})
}

// retryingSender asks BeforeWrite twice, as a transport retry does, with no BeforeResend between.
type retryingSender struct {
	*fakeAPNs
	during   func()
	retryErr error
}

func (e *retryingSender) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	if res, err := e.fakeAPNs.Send(ctx, n); err != nil {
		return res, err
	}
	if e.during != nil {
		e.during()
	}
	res, err := e.fakeAPNs.Send(ctx, n)
	e.retryErr = err
	return res, err
}

func TestGuardrailTransportRetryHonorsPushKillSwitch(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, base, ap := quietNightRig(&now)
	base.claims.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: true}}
	retry := &retryingSender{fakeAPNs: ap, during: func() { base.claims.flags[0].Enabled = false }}
	s.apns = retry
	disabled := metrics.PushNotifications.WithLabelValues("coach", "disabled")
	failed := metrics.PushNotifications.WithLabelValues("coach", "failed")
	beforeDisabled, beforeFailed := testutil.ToFloat64(disabled), testutil.ToFloat64(failed)
	all, err := base.Flags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.guardrailDelivery(t.Context(), model.ScoredEvent{UserID: base.user.ID, Day: now.Format(time.DateOnly)}, all); err != nil {
		t.Fatalf("disabled retry should leave the delivery gated: %v", err)
	}
	if !errors.Is(retry.retryErr, errPushDisabled) || len(ap.sent) != 1 {
		t.Fatalf("retry error %v, requests written %d, want push disabled and one request", retry.retryErr, len(ap.sent))
	}
	if guardrailClaims(base.claims) != 0 || base.period != nil || len(base.claims.dropped) != 0 {
		t.Fatal("disabled retry must give back the claim and period and keep the token")
	}
	if testutil.ToFloat64(disabled)-beforeDisabled != 1 || testutil.ToFloat64(failed) != beforeFailed {
		t.Fatal("disabled retry must count as disabled and not failed")
	}
}

// guardedSend traces the store's acquisition and the transport for one device.
func guardedSend(t *testing.T, mayGo func(int) bool, setup func(*coachPushData, *fakeStore, *fakeAPNs),
	wrap func(*fakeAPNs) sender) (f *recordingBindingStore, ap *fakeAPNs, accepted int, held bool, tokens int, lastErr error) {
	t.Helper()
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, base, ap := coachPushRig(&now)
	f = &recordingBindingStore{fakeStore: base.claims}
	s.St = f
	base.onGuardedStep = func(step string) { f.trace = append(f.trace, step) }
	ap.onSend = func(apns.Notification) { f.trace = append(f.trace, "write") }
	grant := base.user.Consent
	if setup != nil {
		setup(base, base.claims, ap)
	}
	if wrap != nil {
		s.apns = wrap(ap)
	}
	clockReads := 0
	gate := &writeGate{grant: grant, mayGo: func() bool {
		f.trace = append(f.trace, "clock")
		clockReads++
		return mayGo == nil || mayGo(clockReads)
	}}
	r := base.claims.recipient
	day := now.Format(time.DateOnly)
	accepted, lastErr, held = s.sendAll(t.Context(), &r, model.NotifyCoachGuardrail, apns.PushAlert, false, time.Time{}, gate,
		func(string) ([]byte, string, time.Time) {
			m := Message{Category: model.NotifyCoachGuardrail, Day: day}
			return m.Payload(), m.Category + "-" + day, m.Expiration()
		})
	return f, ap, accepted, held, len(r.Tokens), lastErr
}

// A refusal rolls back the transaction with no request. A transport failure still counts as an APNs error.
func TestGuardedWriteRefusalsReleaseEverythingAndSendNothing(t *testing.T) {
	errCounter := metrics.APNsResponses.WithLabelValues(apns.PushAlert, "error")
	for _, tc := range []struct {
		name     string
		mayGo    func(int) bool
		setup    func(*coachPushData, *fakeStore, *fakeAPNs)
		trace    []string
		wantErr  func(error) bool
		wantHeld bool
		counted  float64
	}{
		{name: "binding changed after the lock",
			setup:   func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.move("aaaa") },
			trace:   []string{"slot", "grant-lock", "clock", "row", "transaction release", "slot release"},
			wantErr: func(err error) bool { return err == nil }},
		{name: "binding unreadable after the lock",
			setup:   func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.checkErr = errors.New("read failed") },
			trace:   []string{"slot", "grant-lock", "clock", "row", "transaction release", "slot release"},
			wantErr: func(err error) bool { var read bindingReadError; return errors.As(err, &read) }},
		{name: "the clock turns during the hold", mayGo: func(read int) bool { return read == 1 },
			trace:    []string{"slot", "grant-lock", "clock", "row", "flag", "clock", "transaction release", "slot release"},
			wantErr:  func(err error) bool { return err == nil },
			wantHeld: true},
		{name: "the grant is withdrawn",
			setup:   func(base *coachPushData, _ *fakeStore, _ *fakeAPNs) { base.user.Consent = nil },
			trace:   []string{"slot", "slot release"},
			wantErr: func(err error) bool { return errors.Is(err, store.ErrConsentRequired) }},
		{name: "the gate holds the send", mayGo: func(int) bool { return false },
			trace:    []string{"slot", "grant-lock", "clock", "transaction release", "slot release"},
			wantErr:  func(err error) bool { return err == nil },
			wantHeld: true},
		{name: "the flag is disabled",
			setup: func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) {
				st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
			},
			trace:    []string{"slot", "grant-lock", "clock", "row", "flag", "transaction release", "slot release"},
			wantErr:  func(err error) bool { return err == nil },
			wantHeld: true},
		{name: "the flag cannot be read",
			setup:   func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.flagsErr = errors.New("read failed") },
			trace:   []string{"slot", "grant-lock", "clock", "row", "flag", "transaction release", "slot release"},
			wantErr: func(err error) bool { return errors.Is(err, errPushFlagRead) }},
		{name: "control: a transport failure counts as an error",
			setup:   func(_ *coachPushData, _ *fakeStore, ap *fakeAPNs) { ap.down = true },
			trace:   []string{"slot", "grant-lock", "clock", "row", "flag", "clock", "transaction release", "slot release"},
			wantErr: func(err error) bool { return err != nil && !noRequestSent(err) },
			counted: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := testutil.ToFloat64(errCounter)
			f, ap, accepted, held, tokens, lastErr := guardedSend(t, tc.mayGo, tc.setup, nil)
			if !slices.Equal(f.trace, tc.trace) {
				t.Fatalf("lock trace\n got %v\nwant %v", f.trace, tc.trace)
			}
			if accepted != 0 || !tc.wantErr(lastErr) || held != tc.wantHeld || (held && tokens != 1) {
				t.Fatalf("accepted %d, err %v, held %v, tokens %d", accepted, lastErr, held, tokens)
			}
			if len(ap.sent) != 0 {
				t.Fatalf("APNs saw %d requests", len(ap.sent))
			}
			if got := testutil.ToFloat64(errCounter) - before; got != tc.counted {
				t.Fatalf("apns_responses error counted %v, want %v", got, tc.counted)
			}
		})
	}
}
