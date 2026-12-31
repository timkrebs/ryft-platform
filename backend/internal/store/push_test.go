package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/testsupport"
	"github.com/timkrebs/ryft/internal/train"
)

// asNotify is the store as notify uses it: role ryft_notify, so a query its
// grants do not cover fails here.
func asNotify(t *testing.T, pool *pgxpool.Pool) *Store {
	t.Helper()
	return asPushRole(t, pool, "ryft_notify")
}

func asPushRole(t *testing.T, pool *pgxpool.Pool, role string) *Store {
	t.Helper()
	return asPushRoleWithPoolSize(t, pool, role, 4)
}

func asPushRoleWithPoolSize(t *testing.T, pool *pgxpool.Pool, role string, maxConns int) *Store {
	t.Helper()
	ctx := context.Background()
	pw := testsupport.RolePassword(role)
	if err := testsupport.WithRoleLock(ctx, func() error { return db.SetRolePassword(ctx, pool, role, pw) }); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, pw)
	p, err := db.Connect(ctx, u.String(), maxConns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return New(p)
}

func pushAccounts(t *testing.T) (*Store, *pgxpool.Pool, uuid.UUID, uuid.UUID) {
	t.Helper()
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return st, pool, a, b
}

func TestPushTokensMoveWithTheInstall(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	phone := uuid.New()
	regA := model.PushRegistration{Token: hexToken(a), Env: "sandbox", Locale: "de"}
	regB := model.PushRegistration{Token: hexToken(b), Env: "production", Locale: "en"}
	if err := st.RegisterPushToken(ctx, a, phone, regA); err != nil {
		t.Fatal(err)
	}
	regA.Token = hexToken(phone)
	if err := st.RegisterPushToken(ctx, a, phone, regA); err != nil {
		t.Fatal(err)
	}
	ns := asNotify(t, pool)
	if ra, err := ns.Recipient(ctx, a); err != nil || len(ra.Tokens) != 1 || ra.Tokens[0].Token != regA.Token {
		t.Fatalf("same-account token replacement: %+v, %v", ra.Tokens, err)
	}
	// The same install may get a new token when b signs in.
	if err := st.RegisterPushToken(ctx, b, phone, regB); err != nil {
		t.Fatal(err)
	}
	if ra, err := ns.Recipient(ctx, a); err != nil || len(ra.Tokens) != 0 {
		t.Fatalf("previous account's tokens: %+v, %v", ra.Tokens, err)
	}
	// Signing out of a cannot remove b's binding.
	if err := st.DeletePushToken(ctx, a, phone, time.Time{}); err != nil {
		t.Fatal(err)
	}
	rb, err := ns.Recipient(ctx, b)
	if err != nil || len(rb.Tokens) != 1 || rb.Tokens[0].DeviceID != phone ||
		rb.Tokens[0].Token != regB.Token || rb.Tokens[0].Env != regB.Env || rb.Tokens[0].Locale != regB.Locale {
		t.Fatalf("current account's binding: %+v, %v", rb.Tokens, err)
	}
	// b can sign out of the shared install and keep its other install.
	other := uuid.New()
	regB.Token = hexToken(other)
	if err := st.RegisterPushToken(ctx, b, other, regB); err != nil {
		t.Fatal(err)
	}
	if err := st.DeletePushToken(ctx, b, phone, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if rb, err := ns.Recipient(ctx, b); err != nil || len(rb.Tokens) != 1 || rb.Tokens[0].DeviceID != other {
		t.Fatalf("after sign-out, want only the other install: %+v, %v", rb.Tokens, err)
	}
	if _, err := ns.Recipient(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestConcurrentPushRegistrations(t *testing.T) {
	_, pool, a, b := pushAccounts(t)
	st := asPushRole(t, pool, "ryft_api")
	for _, tc := range []struct {
		name                  string
		sameToken, sameDevice bool
		swap                  bool
	}{
		{name: "same token and device", sameToken: true, sameDevice: true},
		{name: "same token across devices", sameToken: true},
		{name: "same device with different tokens", sameDevice: true},
		{name: "swapped tokens on different devices", swap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			for round := 0; round < 50; round++ {
				d1, d2 := uuid.New(), uuid.New()
				r1 := model.PushRegistration{Token: hexToken(uuid.New()), Env: "sandbox", Locale: "de"}
				r2 := model.PushRegistration{Token: hexToken(uuid.New()), Env: "sandbox", Locale: "en"}
				if tc.sameDevice {
					d2 = d1
				}
				if tc.sameToken {
					r2.Token = r1.Token
				}
				if tc.swap {
					if err := st.RegisterPushToken(ctx, a, d1, r2); err != nil {
						t.Fatal(err)
					}
					if err := st.RegisterPushToken(ctx, b, d2, r1); err != nil {
						t.Fatal(err)
					}
				}

				ready, start, done := make(chan struct{}, 2), make(chan struct{}), make(chan error, 2)
				register := func(user, device uuid.UUID, reg model.PushRegistration) {
					ready <- struct{}{}
					<-start
					done <- st.RegisterPushToken(ctx, user, device, reg)
				}
				go register(a, d1, r1)
				go register(b, d2, r2)
				<-ready
				<-ready
				close(start)
				err1, err2 := <-done, <-done
				if err1 != nil || err2 != nil {
					t.Fatalf("round %d: both registrations must succeed: %v, %v", round, err1, err2)
				}

				var rows, matching int
				if err := pool.QueryRow(ctx, `SELECT count(*),
					count(*) FILTER (WHERE (user_id, device_id, token) IN (($1,$2,$3), ($4,$5,$6)))
					FROM push_tokens WHERE device_id IN ($2,$5) OR token IN ($3,$6)`,
					a, d1, r1.Token, b, d2, r2.Token).Scan(&rows, &matching); err != nil {
					t.Fatal(err)
				}
				want := 1
				if tc.swap {
					want = 2
				}
				if rows != want || matching != want {
					t.Fatalf("round %d: %d bindings and %d match a registration, want %d of each", round, rows, matching, want)
				}
			}
		})
	}
}

func TestDropPushTokenUsesLoadedBinding(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ns := asNotify(t, pool)
	ctx := context.Background()
	phone := uuid.New()
	reg := model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}
	load := func(user uuid.UUID) model.PushToken {
		t.Helper()
		r, err := ns.Recipient(ctx, user)
		if err != nil || len(r.Tokens) != 1 {
			t.Fatalf("want one binding, got %+v, %v", r.Tokens, err)
		}
		return r.Tokens[0]
	}
	checkDrop := func(user uuid.UUID, token model.PushToken, want bool) {
		t.Helper()
		if deleted, err := ns.DropPushToken(ctx, user, token, time.Time{}); err != nil || deleted != want {
			t.Fatalf("DropPushToken deleted = %t, err = %v, want deleted = %t", deleted, err, want)
		}
	}

	if err := st.RegisterPushToken(ctx, a, phone, reg); err != nil {
		t.Fatal(err)
	}
	first := load(a)
	if err := st.RegisterPushToken(ctx, a, phone, reg); err != nil {
		t.Fatal(err)
	}
	checkDrop(a, first, false)
	refreshed := load(a)
	if !refreshed.UpdatedAt.After(first.UpdatedAt) {
		t.Fatal("re-registration must advance updated_at")
	}

	if err := st.RegisterPushToken(ctx, b, phone, reg); err != nil {
		t.Fatal(err)
	}
	checkDrop(a, refreshed, false)
	current := load(b)
	if current.Token != reg.Token || current.DeviceID != phone {
		t.Fatalf("unexpected transferred binding: %+v", current)
	}
	checkDrop(b, current, true)
	checkDrop(b, current, false)
	if r, err := ns.Recipient(ctx, b); err != nil || len(r.Tokens) != 0 {
		t.Fatalf("binding after drop: %+v, %v", r.Tokens, err)
	}
}

// onlyBinding is user's one push binding as notify reads it.
func onlyBinding(t *testing.T, ns *Store, user uuid.UUID) model.PushToken {
	t.Helper()
	r, err := ns.Recipient(context.Background(), user)
	if err != nil || len(r.Tokens) != 1 {
		t.Fatalf("want one binding of %s, got %+v, %v", user, r.Tokens, err)
	}
	return r.Tokens[0]
}

// D327: a 410's timestamp is when APNs found the token invalid. A binding
// registered at or after it is kept (the app registered the token again since);
// one registered before it goes. No timestamp: the exact row goes.
func TestDropPushTokenKeepsABindingRegisteredAfterTheInvalidation(t *testing.T) {
	st, pool, a, _ := pushAccounts(t)
	ns := asNotify(t, pool)
	ctx := context.Background()
	phone := uuid.New()
	if err := st.RegisterPushToken(ctx, a, phone, model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	tok := onlyBinding(t, ns, a)
	for _, since := range []time.Time{tok.UpdatedAt.Add(-time.Millisecond), tok.UpdatedAt} {
		if deleted, err := ns.DropPushToken(ctx, a, tok, since); err != nil || deleted {
			t.Fatalf("invalid since %v, registered %v: deleted = %t, %v", since, tok.UpdatedAt, deleted, err)
		}
	}
	onlyBinding(t, ns, a)
	if deleted, err := ns.DropPushToken(ctx, a, tok, tok.UpdatedAt.Add(time.Millisecond)); err != nil || !deleted {
		t.Fatalf("registered before the invalidation: deleted = %t, %v", deleted, err)
	}
}

// D327: notify can hold only the exact row it loaded (account, install, token
// and registration time).
func TestHoldPushBindingIsTheLoadedRow(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ns := asNotify(t, pool)
	ctx := context.Background()
	phone := uuid.New()
	reg := model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}
	check := func(user uuid.UUID, tok model.PushToken, want bool) {
		t.Helper()
		release, err := ns.HoldPushBinding(ctx, user, tok)
		if release != nil {
			release()
		}
		if want && (err != nil || release == nil) {
			t.Fatalf("HoldPushBinding: want a hold, got %v", err)
		}
		if !want && (!errors.Is(err, ErrPushBindingChanged) || release != nil) {
			t.Fatalf("HoldPushBinding: want ErrPushBindingChanged and no hold, got %v", err)
		}
	}
	if err := st.RegisterPushToken(ctx, a, phone, reg); err != nil {
		t.Fatal(err)
	}
	first := onlyBinding(t, ns, a)
	check(a, first, true)
	check(b, first, false)
	if err := st.RegisterPushToken(ctx, a, phone, reg); err != nil {
		t.Fatal(err)
	}
	check(a, first, false)
	second := onlyBinding(t, ns, a)
	check(a, second, true)
	if err := st.RegisterPushToken(ctx, b, phone, reg); err != nil {
		t.Fatal(err)
	}
	check(a, second, false)
	check(b, onlyBinding(t, ns, b), true)
}

func holdPushBinding(t *testing.T, ctx context.Context, ns *Store, user uuid.UUID, token model.PushToken) func() {
	t.Helper()
	release, err := ns.HoldPushBinding(ctx, user, token)
	if err != nil || release == nil {
		t.Fatalf("HoldPushBinding: want a hold, got %v", err)
	}
	return release
}

func TestPushBindingHoldBlocksHandoff(t *testing.T) {
	for _, name := range []string{"same token", "same install"} {
		t.Run(name, func(t *testing.T) {
			_, pool, a, b := pushAccounts(t)
			api, ns := asPushRole(t, pool, "ryft_api"), asNotify(t, pool)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			phone := uuid.New()
			reg := model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}
			if err := api.RegisterPushToken(ctx, a, phone, reg); err != nil {
				t.Fatal(err)
			}
			loaded := onlyBinding(t, ns, a)
			release := holdPushBinding(t, ctx, ns, a, loaded)
			defer release()

			otherPhone, otherReg := uuid.New(), reg
			if name == "same install" {
				otherPhone, otherReg.Token = phone, hexToken(uuid.New())
			}
			submitted, done := make(chan struct{}), make(chan error, 1)
			go func() {
				err := api.RegisterPushToken(ctx, b, otherPhone, otherReg)
				select {
				case <-submitted:
					done <- err
				default:
					done <- errors.Join(errors.New("registration returned before submission"), err)
				}
			}()
			waitForBlockedBackend(t, pool, "push token handoff", done)
			mustWait(t, "push token handoff", done)
			close(submitted)
			release()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("handoff did not finish after release")
			}

			if release, err := ns.HoldPushBinding(ctx, a, loaded); release != nil || !errors.Is(err, ErrPushBindingChanged) {
				if release != nil {
					release()
				}
				t.Fatalf("previous account: want ErrPushBindingChanged and no hold, got %v", err)
			}
			releaseNew := holdPushBinding(t, ctx, ns, b, onlyBinding(t, ns, b))
			releaseNew()
		})
	}
}

func TestHoldPushBindingBusy(t *testing.T) {
	st, pool, a, _ := pushAccounts(t)
	ns := asNotify(t, pool)
	ctx, cancel := context.WithTimeout(t.Context(), PushBindingLockWait+5*time.Second)
	defer cancel()
	phone := uuid.New()
	if err := st.RegisterPushToken(ctx, a, phone, model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	loaded := onlyBinding(t, ns, a)
	tx := begin(t, pool)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM push_tokens WHERE device_id=$1 FOR UPDATE`, phone); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	release, err := ns.HoldPushBinding(ctx, a, loaded)
	elapsed := time.Since(start)
	if release != nil {
		release()
	}
	if release != nil || !errors.Is(err, ErrPushBindingBusy) {
		t.Fatalf("want ErrPushBindingBusy and no hold, got %v", err)
	}
	if elapsed < PushBindingLockWait-500*time.Millisecond || elapsed > PushBindingLockWait+2*time.Second {
		t.Errorf("busy after %v, want close to %v", elapsed, PushBindingLockWait)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	release = holdPushBinding(t, ctx, ns, a, loaded)
	release()
}

func TestHoldPushBindingIsShared(t *testing.T) {
	st, pool, a, _ := pushAccounts(t)
	ns := asNotify(t, pool)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	phone := uuid.New()
	if err := st.RegisterPushToken(ctx, a, phone, model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	loaded := onlyBinding(t, ns, a)
	first := holdPushBinding(t, ctx, ns, a, loaded)
	defer first()
	second := holdPushBinding(t, ctx, ns, a, loaded)
	defer second()
}

func TestGuardedPushBindingKeepsAConnectionForNotify(t *testing.T) {
	st, pool, user, _ := pushAccounts(t)
	ns := asPushRoleWithPoolSize(t, pool, "ryft_notify", 2)
	setup := t.Context()
	if err := st.GrantConsent(setup, user, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	subject, err := ns.CoachSubject(setup, user)
	if err != nil || subject.Consent == nil {
		t.Fatalf("load admitting grant: %v", err)
	}
	phone := uuid.New()
	if err := st.RegisterPushToken(setup, user, phone, model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	loaded := onlyBinding(t, ns, user)
	const claimedOn, observedOn = "2027-01-18", "2027-01-19"
	if _, err := pool.Exec(setup, `INSERT INTO coach_guardrail_periods (user_id, claimed_on, seen_on)
		VALUES ($1, $2::date, $2::date)`, user, claimedOn); err != nil {
		t.Fatal(err)
	}
	setPush := func(enabled bool) {
		t.Helper()
		if _, _, err := st.PutFlag(setup, model.FeatureFlag{Key: model.FlagPushEnabled, Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	setRollout := func(key string, users ...uuid.UUID) {
		t.Helper()
		if _, _, err := st.PutFlag(setup, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: users}); err != nil {
			t.Fatal(err)
		}
	}
	setRollout(model.FlagNutrition, user)
	setRollout(model.FlagTodayRecommendation, user)
	nutritionOff := errors.New("nutrition rollout off")
	recommendationOff := errors.New("recommendation rollout off")
	checkRollout := func(all []model.FeatureFlag) error {
		if !flags.Enabled(all, model.FlagNutrition, user) {
			return nutritionOff
		}
		if !flags.Enabled(all, model.FlagTodayRecommendation, user) {
			return recommendationOff
		}
		return nil
	}
	setPush(true)
	releaseSlot, err := ns.PushBindingSlot(setup)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSlot()
	for _, tc := range []struct {
		key string
		err error
	}{{model.FlagNutrition, nutritionOff}, {model.FlagTodayRecommendation, recommendationOff}} {
		setRollout(tc.key)
		t.Run(tc.key+"_cleared", func(t *testing.T) {
			release, enabled, err := ns.HoldGuardedPushBinding(t.Context(), user, loaded, subject.Consent, func() error { return nil }, checkRollout)
			if release != nil {
				release()
				t.Fatal("refused rollout returned a binding hold")
			}
			if !errors.Is(err, tc.err) || enabled {
				t.Fatalf("refused rollout: enabled = %v, err = %v, want %v", enabled, err, tc.err)
			}
			if got := ns.pool.Stat().AcquiredConns(); got != 0 {
				t.Fatalf("refused rollout kept %d connections", got)
			}
		})
		setRollout(tc.key, user)
	}
	ctx, cancel := context.WithTimeout(setup, 2*time.Second) // all three calls must finish before the binding timeout
	defer cancel()
	acquire := func(ctx context.Context, wantEnabled bool) func() {
		t.Helper()
		release, enabled, err := ns.HoldGuardedPushBinding(ctx, user, loaded, subject.Consent, func() error { return nil }, checkRollout)
		if release != nil {
			t.Cleanup(release)
		}
		if err != nil || release == nil || enabled != wantEnabled {
			t.Fatalf("guarded binding: enabled = %v, want %v, err = %v", enabled, wantEnabled, err)
		}
		return release
	}
	release := acquire(ctx, true)
	defer release()
	if got := ns.pool.Stat().AcquiredConns(); got != 1 {
		t.Fatalf("guarded acquisition uses %d connections, want one", got)
	}
	if _, err := ns.Flags(ctx); err != nil {
		t.Fatalf("notify query during guarded hold: %v", err)
	}

	observed := make(chan error, 1)
	go func() {
		observed <- ns.ObserveGuardrailPeriod(ctx, user, GuardrailObservation{Day: observedOn}, subject.Consent)
	}()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		var waiting bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock'
			AND query LIKE 'SELECT pg_advisory_xact_lock(%')`).Scan(&waiting); err != nil {
			t.Fatalf("look for observer: %v", err)
		}
		if waiting {
			break
		}
		select {
		case err := <-observed:
			t.Fatalf("observer finished before release: %v", err)
		case <-ctx.Done():
			t.Fatal("observer never reached the grant lock")
		case <-poll.C:
		}
	}
	queried := make(chan error, 1)
	go func() {
		_, err := ns.Flags(ctx)
		queried <- err
	}()
	roundTrip := time.NewTimer(300 * time.Millisecond)
	defer roundTrip.Stop()
	select {
	case err := <-observed:
		t.Fatalf("observer finished before release: %v", err)
	case <-ctx.Done():
		t.Fatal("guarded attempt exceeded its deadline")
	case <-roundTrip.C:
		release()
	}
	for _, done := range []struct {
		name string
		ch   <-chan error
	}{{"observer", observed}, {"unrelated notify query", queried}} {
		select {
		case err := <-done.ch:
			if err != nil {
				t.Fatalf("%s: %v", done.name, err)
			}
		case <-ctx.Done():
			t.Fatalf("%s missed the deadline", done.name)
		}
	}
	var seenOn string
	if err := pool.QueryRow(ctx, `SELECT seen_on::text FROM coach_guardrail_periods WHERE user_id=$1`, user).Scan(&seenOn); err != nil || seenOn != observedOn {
		t.Fatalf("observer did not advance seen_on: %q, %v", seenOn, err)
	}

	setPush(false)
	flagCtx, cancelFlag := context.WithTimeout(setup, 2*time.Second)
	defer cancelFlag()
	// Leave only one connection available for both the hold and the flag read.
	spare, err := ns.pool.Acquire(flagCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer spare.Release()
	acquire(flagCtx, false)()
	if err := st.DeleteFlag(flagCtx, model.FlagPushEnabled); err != nil {
		t.Fatal(err)
	}
	acquire(flagCtx, true)()
	t.Run("rollout read error", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `REVOKE SELECT ON feature_flags FROM ryft_notify`); err != nil {
			t.Fatal(err)
		}
		release, _, err := ns.HoldGuardedPushBinding(t.Context(), user, loaded, subject.Consent, func() error { return nil }, checkRollout)
		if release != nil {
			release()
			t.Fatal("failed rollout read returned a binding hold")
		}
		if !errors.Is(err, ErrRolloutRead) {
			t.Fatalf("want ErrRolloutRead, got %v", err)
		}
	})
}

func TestPushBindingSlotCapacity(t *testing.T) {
	for _, tc := range []struct {
		maxConns int32
		want     int
	}{{1, 1}, {2, 1}, {4, 3}} {
		if got := pushBindingSlotCapacity(tc.maxConns); got != tc.want {
			t.Errorf("pool size %d: slot capacity = %d, want %d", tc.maxConns, got, tc.want)
		}
	}
}

func TestPushBindingSlotKeepsAConnectionForNotify(t *testing.T) {
	st, pool, user, _ := pushAccounts(t)
	ns := asPushRoleWithPoolSize(t, pool, "ryft_notify", 2)
	other := New(ns.pool)
	ctx := t.Context()
	phone := uuid.New()
	if err := st.RegisterPushToken(ctx, user, phone, model.PushRegistration{Token: hexToken(phone), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	loaded := onlyBinding(t, ns, user)
	releaseSlot, err := ns.PushBindingSlot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSlot()
	releaseBinding := holdPushBinding(t, ctx, ns, user, loaded)
	defer releaseBinding()

	type slotResult struct {
		release func()
		err     error
		waited  time.Duration
	}
	waitCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	results := make(chan slotResult, 2)
	for _, waiter := range []*Store{ns, other} {
		go func() {
			start := time.Now()
			release, err := waiter.PushBindingSlot(waitCtx)
			results <- slotResult{release, err, time.Since(start)}
		}()
	}
	queryCtx, cancelQuery := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancelQuery()
	if _, err := ns.Recipient(queryCtx, user); err != nil {
		t.Errorf("recipient query during binding hold: %v", err)
	}
	for range 2 {
		select {
		case result := <-results:
			if result.release != nil {
				result.release()
			}
			if result.release != nil || !errors.Is(result.err, ErrPushBindingDeferred) ||
				result.waited < 1500*time.Millisecond || result.waited >= 4*time.Second {
				t.Errorf("slot wait = %v, err = %v, want deferral after about 2 seconds", result.waited, result.err)
			}
		case <-waitCtx.Done():
			t.Fatal("slot wait exceeded 4 seconds")
		}
	}

	releaseBinding()
	releaseSlot()
	releaseSlot() // Idempotent even before another delivery takes the slot.
	reacquireCtx, cancelReacquire := context.WithTimeout(ctx, time.Second)
	defer cancelReacquire()
	reacquired, err := other.PushBindingSlot(reacquireCtx)
	if err != nil {
		t.Fatal(err)
	}
	reacquired()
}

// D327: a registration sent before its account signed out of an install can
// arrive after the next account registered there (a retry, a slow network).
// The access token's iat orders them: one account at a time is signed in on an
// install, so the stale request's token is older than the newer account's. It
// is ignored (ErrPushSuperseded), keyed by install or by token; a newer sign-in
// of the first account takes the install back. Without an iat (apikey mode, a
// row of an older revision) the order is unknown and the registration moves the
// binding as before.
func TestDelayedRegistrationKeepsTheNewerAccount(t *testing.T) {
	_, pool, a, b := pushAccounts(t)
	st := asPushRole(t, pool, "ryft_api")
	ns := asNotify(t, pool)
	ctx := context.Background()
	phone := uuid.New()
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	regA := model.PushRegistration{Token: hexToken(phone), Env: "production", Locale: "de", AuthIssuedAt: t0}
	regB := model.PushRegistration{Token: hexToken(phone), Env: "production", Locale: "en", AuthIssuedAt: t0.Add(20 * time.Minute)}
	if err := st.RegisterPushToken(ctx, a, phone, regA); err != nil {
		t.Fatal(err)
	}
	if err := st.DeletePushToken(ctx, a, phone, time.Time{}); err != nil { // a signs out
		t.Fatal(err)
	}
	if err := st.RegisterPushToken(ctx, b, phone, regB); err != nil {
		t.Fatal(err)
	}
	// b registers again from a request older than its newest: its iat stays the newest.
	older := regB
	older.AuthIssuedAt = t0.Add(10 * time.Minute)
	if err := st.RegisterPushToken(ctx, b, phone, older); err != nil {
		t.Fatal(err)
	}
	late := regA
	late.AuthIssuedAt = t0.Add(15 * time.Minute)
	for name, device := range map[string]uuid.UUID{"same install": phone, "same token, other install id": uuid.New()} {
		if err := st.RegisterPushToken(ctx, a, device, late); !errors.Is(err, ErrPushSuperseded) {
			t.Fatalf("%s: a's delayed registration: %v, want ErrPushSuperseded", name, err)
		}
	}
	if r, err := ns.Recipient(ctx, a); err != nil || len(r.Tokens) != 0 {
		t.Fatalf("a holds no binding: %+v, %v", r.Tokens, err)
	}
	if got := onlyBinding(t, ns, b); got.DeviceID != phone || got.Locale != "en" {
		t.Fatalf("b keeps the install: %+v", got)
	}

	// a signs in on the install again: a newer token than b's.
	regA.AuthIssuedAt = t0.Add(30 * time.Minute)
	if err := st.RegisterPushToken(ctx, a, phone, regA); err != nil {
		t.Fatal(err)
	}
	if r, err := ns.Recipient(ctx, b); err != nil || len(r.Tokens) != 0 || onlyBinding(t, ns, a).DeviceID != phone {
		t.Fatalf("a's newer sign-in takes the install: b %+v, %v", r.Tokens, err)
	}
	// No iat: the order is unknown, the registration moves the binding.
	regB.AuthIssuedAt = time.Time{}
	if err := st.RegisterPushToken(ctx, b, phone, regB); err != nil {
		t.Fatal(err)
	}
	if r, err := ns.Recipient(ctx, a); err != nil || len(r.Tokens) != 0 || onlyBinding(t, ns, b).DeviceID != phone {
		t.Fatalf("without an iat the binding moves: a %+v, %v", r.Tokens, err)
	}
}

// D327, Codex round 3 of #283: an account's own delayed registration under an
// install ID it used before (a reinstall gives the install a new ID, the APNs
// token stays) must not move the token back from its newer binding. Otherwise
// the moved row carries the older iat, and a signed-out account's delayed
// registration that is newer than it, but older than the binding it replaced,
// would take the token.
func TestDelayedSameAccountMoveKeepsTheNewerBinding(t *testing.T) {
	_, pool, a, b := pushAccounts(t)
	st := asPushRole(t, pool, "ryft_api")
	ns := asNotify(t, pool)
	ctx := context.Background()
	oldID, newID := uuid.New(), uuid.New()
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	token := hexToken(newID)
	current := model.PushRegistration{Token: token, Env: "production", Locale: "de", AuthIssuedAt: t0.Add(20 * time.Minute)}
	if err := st.RegisterPushToken(ctx, a, newID, current); err != nil {
		t.Fatal(err)
	}
	staleA := current
	staleA.AuthIssuedAt = t0.Add(5 * time.Minute)
	if err := st.RegisterPushToken(ctx, a, oldID, staleA); !errors.Is(err, ErrPushSuperseded) {
		t.Fatalf("a's delayed registration under the old install id: %v, want ErrPushSuperseded", err)
	}
	staleB := model.PushRegistration{Token: token, Env: "production", Locale: "en", AuthIssuedAt: t0.Add(10 * time.Minute)}
	if err := st.RegisterPushToken(ctx, b, oldID, staleB); !errors.Is(err, ErrPushSuperseded) {
		t.Fatalf("signed-out b's delayed registration: %v, want ErrPushSuperseded", err)
	}
	if r, err := ns.Recipient(ctx, b); err != nil || len(r.Tokens) != 0 {
		t.Fatalf("b holds no binding: %+v, %v", r.Tokens, err)
	}
	if got := onlyBinding(t, ns, a); got.DeviceID != newID || got.Token != token {
		t.Fatalf("a keeps the newer binding: %+v", got)
	}
	// A newer registration of a's under another install id still moves the token.
	moved := current
	moved.AuthIssuedAt = t0.Add(30 * time.Minute)
	if err := st.RegisterPushToken(ctx, a, oldID, moved); err != nil {
		t.Fatal(err)
	}
	if got := onlyBinding(t, ns, a); got.DeviceID != oldID {
		t.Fatalf("a's newer registration moves the token: %+v", got)
	}
}

func TestNotificationPrefs(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	u, _ := st.EnsureUser(ctx, Identity{ID: id})
	if len(u.Notifications.Categories) != 4 || !u.Notifications.Categories[model.NotifyPR] || u.Notifications.QuietHours != nil {
		t.Fatalf("defaults: %+v", u.Notifications)
	}
	var p model.NotificationPatch
	_ = json.Unmarshal([]byte(`{"categories": {"PR": false}, "quiet_hours": {"from": "22:30", "to": "06:45"}}`), &p)
	u, err := st.UpdateNotificationPrefs(ctx, id, p)
	if err != nil || u.Notifications.Categories[model.NotifyPR] || !u.Notifications.Categories[model.NotifySyncStale] ||
		*u.Notifications.QuietHours != (model.QuietHours{From: "22:30", To: "06:45"}) {
		t.Fatalf("set: %+v %v", u.Notifications, err)
	}
	p = model.NotificationPatch{}
	_ = json.Unmarshal([]byte(`{"categories": {"SYNC_STALE": false}}`), &p)
	if u, _ = st.UpdateNotificationPrefs(ctx, id, p); u.Notifications.Categories[model.NotifyPR] || u.Notifications.QuietHours == nil {
		t.Fatalf("categories merge, quiet hours stay: %+v", u.Notifications)
	}
	p = model.NotificationPatch{}
	_ = json.Unmarshal([]byte(`{"quiet_hours": null}`), &p)
	if u, _ = st.UpdateNotificationPrefs(ctx, id, p); u.Notifications.QuietHours != nil || u.Notifications.Categories[model.NotifySyncStale] {
		t.Fatalf("null clears the quiet hours only: %+v", u.Notifications)
	}
	if g, _, _ := st.GetUser(ctx, id); g.Notifications.Categories[model.NotifyPR] {
		t.Fatal("GET /v1/me shows them")
	}
}

func TestNotifyReadsAndClaims(t *testing.T) {
	st, pool, a, b := trainStore(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.UpsertSamples(ctx, a, []model.Sample{sample(now.Add(-21 * time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if err := st.RegisterPushToken(ctx, a, uuid.New(), model.PushRegistration{Token: hexToken(a), Env: "production", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	cands, err := ns.StaleCandidates(ctx, now)
	if err != nil || len(cands) != 1 || cands[0].LastSample == nil || !cands[0].LastSample.Equal(now.Add(-21*time.Hour)) || len(cands[0].Tokens) != 1 {
		t.Fatalf("stale candidates %+v %v", cands, err)
	}

	if err := ns.PushDelivered(ctx, hexToken(a)); err != nil {
		t.Fatalf("notify stamps a delivered push: %v", err)
	}
	var stamped bool
	if err := pool.QueryRow(ctx, `SELECT last_success_at IS NOT NULL FROM push_tokens WHERE token=$1`, hexToken(a)).Scan(&stamped); err != nil || !stamped {
		t.Fatalf("last_success_at: %v %v", stamped, err)
	}

	day := now.Format("2006-01-02")
	if ok, err := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); !ok || err != nil {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if ok, _ := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); ok {
		t.Fatal("the second claim of the day loses")
	}
	if err := ns.NotificationSent(ctx, a, day, model.NotifyMorningScore, 2); err != nil {
		t.Fatal(err)
	}
	if err := ns.ReleaseNotification(ctx, a, day, model.NotifyMorningScore); err != nil {
		t.Fatal(err)
	}
	if ok, _ := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); !ok {
		t.Fatal("a released claim can be taken again")
	}

	if _, err := ns.MorningScore(ctx, a, day); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no score yet: %v", err)
	}
	rec := 81
	if _, err := st.UpsertDailyScore(ctx, a, ScoreRow{DailyScore: model.DailyScore{Day: day, Recovery: &rec, State: model.StateBalanced}}); err != nil {
		t.Fatal(err)
	}
	if m, err := ns.MorningScore(ctx, a, day); err != nil || !m.HasRecovery {
		t.Fatalf("morning %+v %v", m, err)
	}

	// A completed session with a record, read as notify.
	s := newSession(squat, lift(0, 5, 100, t0), lift(1, 5, 100, t0.Add(3*time.Minute)))
	if _, err := st.SaveSession(ctx, a, s); err != nil {
		t.Fatal(err)
	}
	end := t0.Add(time.Hour)
	if err := st.CompleteSession(ctx, a, s.ID, Completion{EndedAt: end, MuscularTRIMP: 30, Strain: 7.4, VolumeKG: 1000,
		WorkoutID: train.SessionWorkoutID(a, s.ID)}); err != nil {
		t.Fatal(err)
	}
	set := s.Exercises[0].Sets[1]
	if err := st.ReplacePRs(ctx, a, squat, []model.PR{{ExerciseID: squat, Kind: model.PRE1RM, Value: 116.7, SetID: set.ID,
		SessionID: s.ID, AchievedAt: *set.CompletedAt}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ns.SessionNotice(ctx, b, s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other account session lookup: %v", err)
	}
	n, err := ns.SessionNotice(ctx, a, s.ID)
	if err != nil || n.Status != model.SessionCompleted || !n.HasRecord {
		t.Fatalf("session notice %+v %v", n, err)
	}
}

func TestPushNonceSwitch(t *testing.T) {
	_, pool, a, b := pushAccounts(t)
	st, ns := asPushRole(t, pool, "ryft_api"), asNotify(t, pool)
	phone := uuid.New()
	nonce := uuid.NewString()
	reg := model.PushRegistration{Token: hexToken(phone), Env: "production", Locale: "de", PushNonce: &nonce, AuthIssuedAt: time.Now().UTC()}
	register := func(user uuid.UUID, r model.PushRegistration) {
		t.Helper()
		if err := st.RegisterPushToken(t.Context(), user, phone, r); err != nil {
			t.Fatal(err)
		}
	}
	register(a, reg)
	first := onlyBinding(t, ns, a)
	if first.PushNonce != nonce {
		t.Fatal("nonce missing")
	}
	legacy := reg
	legacy.PushNonce = nil
	if err := st.RegisterPushToken(t.Context(), a, phone, legacy); !errors.Is(err, ErrPushSuperseded) {
		t.Fatal("downgrade accepted")
	}
	newer := reg
	fresh := uuid.NewString()
	newer.PushNonce = &fresh
	newer.AuthIssuedAt = reg.AuthIssuedAt.Add(time.Minute)
	register(a, newer)
	if err := st.RegisterPushToken(t.Context(), a, phone, reg); !errors.Is(err, ErrPushSuperseded) {
		t.Fatal("old session overwrote nonce")
	}
	if err := st.DeletePushToken(t.Context(), a, phone, reg.AuthIssuedAt); err != nil {
		t.Fatal(err)
	}
	held := onlyBinding(t, ns, a)
	if held.PushNonce != fresh {
		t.Fatal("nonce not rotated")
	}
	wrong := held
	wrong.PushNonce = nonce
	if release, err := ns.HoldPushBinding(t.Context(), a, wrong); !errors.Is(err, ErrPushBindingChanged) {
		if release != nil {
			release()
		}
		t.Fatal("wrong nonce held")
	}
	newer.AuthIssuedAt = newer.AuthIssuedAt.Add(time.Minute)
	register(b, newer)
	if release, err := ns.HoldPushBinding(t.Context(), a, held); !errors.Is(err, ErrPushBindingChanged) {
		if release != nil {
			release()
		}
		t.Fatal("previous account held")
	}
	if err := st.DeletePushToken(t.Context(), a, phone, reg.AuthIssuedAt); err != nil {
		t.Fatal(err)
	}
	only := onlyBinding(t, ns, b)
	if only.PushNonce != fresh {
		t.Fatal("delayed logout affected new binding")
	}
	if err := st.DeletePushToken(t.Context(), b, phone, newer.AuthIssuedAt); err != nil {
		t.Fatal(err)
	}
	if release, err := ns.HoldPushBinding(t.Context(), b, only); !errors.Is(err, ErrPushBindingChanged) {
		if release != nil {
			release()
		}
		t.Fatal("current logout did not remove the binding")
	}
}
