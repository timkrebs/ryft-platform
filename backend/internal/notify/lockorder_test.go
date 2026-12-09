package notify

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

// orderCoachStore writes the guardrail's grant lock into the delivery's trace.
type orderCoachStore struct {
	*coachPushData
	trace *[]string
}

func (f *orderCoachStore) LockHealthGrant(ctx context.Context, user uuid.UUID, grant *model.Consent) (func(), error) {
	release, err := f.coachPushData.LockHealthGrant(ctx, user, grant)
	if err != nil {
		return nil, err
	}
	*f.trace = append(*f.trace, "grant-lock")
	return sync.OnceFunc(func() {
		*f.trace = append(*f.trace, "grant-unlock")
		release()
	}), nil
}

// D424: account deletion and merge take the user's grant lock (lockApply) and then the push_tokens row.
// A guarded delivery must take them in that order on the send and on every resend: the binding hold of
// the push has to come after the grant lock, and be given back once APNs answered (and before a resend).
// The unguarded deliveries around it (the silent refresh, the morning score) take their hold in check,
// before the request, as before (D429).
func TestGuardrailTakesTheGrantLockBeforeTheBindingHold(t *testing.T) {
	// the three pushes of one scored event; "answer" is APNs taking the request, "hold"/"release" the row
	refresh := []string{"slot", "hold aaaa", "answer refresh", "release aaaa", "delivered aaaa", "slot release"}
	morning := []string{"slot", "hold aaaa", "answer morning", "release aaaa", "delivered aaaa", "slot release"}
	morningResent := []string{"slot",
		"hold aaaa", "answer morning", "release aaaa", // the first request, the hold given back for the resend's check
		"hold aaaa", "answer morning", "release aaaa", // check takes a fresh hold before the resend
		"delivered aaaa", "slot release"}
	guardrail := []string{"slot",
		"grant-lock", "hold aaaa", "grant-unlock", "answer guardrail", "release aaaa",
		"delivered aaaa", "slot release"}
	guardrailResent := []string{"slot",
		"grant-lock", "hold aaaa", "grant-unlock", "answer guardrail", "release aaaa", // released before the resend's check
		"grant-lock", "hold aaaa", "grant-unlock", "answer guardrail", "release aaaa", // the lock first again, then the row
		"delivered aaaa", "slot release"}

	for _, tc := range []struct {
		name   string
		resend bool
		want   []string
		alerts int // guardrail requests to APNs
	}{
		{"send", false, slices.Concat(refresh, morning, guardrail), 1},
		{"expired provider token resend", true, slices.Concat(refresh, morningResent, guardrailResent), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			s, base, ap := coachPushRig(&now)
			base.avail[13].State = periodization.AvailabilityRed
			f := &recordingBindingStore{fakeStore: base.claims}
			s.St = f
			s.CoachStore = &orderCoachStore{coachPushData: base, trace: &f.trace}
			if tc.resend {
				s.apns = &expiringSender{fakeAPNs: ap}
			}
			ap.onSend = func(n apns.Notification) {
				kind := "morning"
				switch {
				case n.PushType == apns.PushBackground:
					kind = "refresh"
				case bytes.Contains(n.Payload, []byte(model.NotifyCoachGuardrail)):
					kind = "guardrail"
				}
				f.trace = append(f.trace, "answer "+kind)
			}
			day := now.Format(time.DateOnly)
			if err := s.Handle(t.Context(), events.NotifyMessage{Scored: &model.ScoredEvent{UserID: base.user.ID, Day: day}}); err != nil {
				t.Fatal(err)
			}
			if n := len(guardrailAlerts(ap)); n != tc.alerts {
				t.Fatalf("guardrail requests to APNs %d, want %d", n, tc.alerts)
			}
			if !slices.Equal(f.trace, tc.want) {
				t.Fatalf("lock trace\n got %v\nwant %v", f.trace, tc.want)
			}
		})
	}
}

// retryingSender is the transport's GotConn-twice retry (apns.go: GetConn releases the permit, GotConn
// asks BeforeWrite again) with no BeforeResend between the two calls.
type retryingSender struct{ *fakeAPNs }

func (e *retryingSender) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	for range 2 {
		release, err := n.BeforeWrite(ctx)
		if err != nil {
			return apns.Result{}, err
		}
		release() // the transport gives the permit back at GetConn, the row hold stays with the attempt
	}
	return apns.Result{Status: http.StatusOK}, nil
}

// guardedSend runs sendAll for one guardrail push to one device. The gate's lock goes through the rig's
// orderCoachStore, so the permit records "grant-lock" and "grant-unlock" in the delivery's trace; lock,
// when set, replaces it (it gets the real lock as its argument).
func guardedSend(t *testing.T, late func() bool, lock func(context.Context, func(context.Context) (func(), error)) (func(), error),
	setup func(*coachPushData, *fakeStore, *fakeAPNs), wrap func(*fakeAPNs) sender) (f *recordingBindingStore, ap *fakeAPNs, accepted int, lastErr error, held bool) {
	t.Helper()
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	s, base, ap := coachPushRig(&now)
	f = &recordingBindingStore{fakeStore: base.claims}
	s.St = f
	oc := &orderCoachStore{coachPushData: base, trace: &f.trace}
	grant := base.user.Consent
	if setup != nil {
		setup(base, base.claims, ap)
	}
	if wrap != nil {
		s.apns = wrap(ap)
	}
	gate := &writeGate{late: late, lock: func(ctx context.Context) (func(), error) {
		take := func(ctx context.Context) (func(), error) { return oc.LockHealthGrant(ctx, base.user.ID, grant) }
		if lock != nil {
			return lock(ctx, take)
		}
		return take(ctx)
	}}
	r := base.claims.recipient
	day := now.Format(time.DateOnly)
	accepted, lastErr, held = s.sendAll(t.Context(), &r, model.NotifyCoachGuardrail, apns.PushAlert, false, gate,
		func(string) ([]byte, string, time.Time) {
			m := Guardrail(day)
			return m.Payload(), m.Category + "-" + day, m.Expiration()
		})
	return f, ap, accepted, lastErr, held
}

func occurrences(trace []string, entry string) int {
	n := 0
	for _, e := range trace {
		if e == entry {
			n++
		}
	}
	return n
}

// D424: the transport asks BeforeWrite again on its own retry, with the first attempt's row hold still
// there. The first hold must go back before the second grant lock is waited for, or the row would be held
// while lockApply is taken: the order account deletion cannot see through two connections.
func TestGuardedWriteRetryGivesBackTheRowBeforeTheNextGrantLock(t *testing.T) {
	f, _, accepted, lastErr, _ := guardedSend(t, func() bool { return true }, nil, nil,
		func(ap *fakeAPNs) sender { return &retryingSender{ap} })
	if lastErr != nil || accepted != 1 {
		t.Fatalf("accepted %d, err %v", accepted, lastErr)
	}
	want := []string{"slot",
		"grant-lock", "hold aaaa", "grant-unlock",
		"release aaaa", // the first hold goes back before the second lock
		"grant-lock", "hold aaaa", "grant-unlock",
		"release aaaa", "delivered aaaa", "slot release"}
	if !slices.Equal(f.trace, want) {
		t.Fatalf("lock trace\n got %v\nwant %v", f.trace, want)
	}
}

// A refused guarded write sends nothing, gives the permit and the row back, counts no APNs response, and
// a real transport failure still counts as an error.
func TestGuardedWriteRefusalsReleaseEverythingAndSendNothing(t *testing.T) {
	errCounter := metrics.APNsResponses.WithLabelValues(apns.PushAlert, "error")
	for _, tc := range []struct {
		name     string
		late     func() bool
		lock     func(context.Context, func(context.Context) (func(), error)) (func(), error)
		setup    func(*coachPushData, *fakeStore, *fakeAPNs)
		trace    []string
		wantErr  func(error) bool
		wantHeld bool
		counted  float64 // "error" responses counted
	}{
		{name: "binding changed after the lock",
			setup:   func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.move("aaaa") },
			trace:   []string{"slot", "grant-lock", "binding failed aaaa", "grant-unlock", "slot release"},
			wantErr: func(err error) bool { return err == nil }},
		{name: "binding unreadable after the lock",
			setup:   func(_ *coachPushData, st *fakeStore, _ *fakeAPNs) { st.checkErr = errors.New("read failed") },
			trace:   []string{"slot", "grant-lock", "binding failed aaaa", "grant-unlock", "slot release"},
			wantErr: func(err error) bool { var read bindingReadError; return errors.As(err, &read) }},
		{name: "the clock turns during the hold", late: func() bool { return false },
			trace:    []string{"slot", "grant-lock", "hold aaaa", "release aaaa", "grant-unlock", "slot release"},
			wantErr:  func(err error) bool { return err == nil },
			wantHeld: true},
		{name: "the grant is withdrawn",
			setup:   func(base *coachPushData, _ *fakeStore, _ *fakeAPNs) { base.user.Consent = nil },
			trace:   []string{"slot", "slot release"},
			wantErr: func(err error) bool { return errors.Is(err, store.ErrConsentRequired) }},
		{name: "the gate holds the send",
			lock:     func(context.Context, func(context.Context) (func(), error)) (func(), error) { return nil, errGated },
			trace:    []string{"slot", "slot release"},
			wantErr:  func(err error) bool { return err == nil },
			wantHeld: true},
		{name: "control: a transport failure counts as an error",
			setup:   func(_ *coachPushData, _ *fakeStore, ap *fakeAPNs) { ap.down = true },
			trace:   []string{"slot", "grant-lock", "hold aaaa", "grant-unlock", "release aaaa", "slot release"},
			wantErr: func(err error) bool { return err != nil && !noRequestSent(err) },
			counted: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			late := tc.late
			if late == nil {
				late = func() bool { return true }
			}
			before := testutil.ToFloat64(errCounter)
			f, ap, accepted, lastErr, held := guardedSend(t, late, tc.lock, tc.setup, nil)
			if !slices.Equal(f.trace, tc.trace) {
				t.Fatalf("lock trace\n got %v\nwant %v", f.trace, tc.trace)
			}
			if occurrences(f.trace, "grant-lock") != occurrences(f.trace, "grant-unlock") {
				t.Fatalf("a grant permit was not released: %v", f.trace)
			}
			if occurrences(f.trace, "hold aaaa") != occurrences(f.trace, "release aaaa") {
				t.Fatalf("a row hold was not released: %v", f.trace)
			}
			if accepted != 0 || !tc.wantErr(lastErr) || held != tc.wantHeld {
				t.Fatalf("accepted %d, err %v, held %v", accepted, lastErr, held)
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
