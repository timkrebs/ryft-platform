package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitlistEntry(i int) WaitlistEntry {
	return WaitlistEntry{Address: fmt.Sprintf("test%d@example.invalid", i), Locale: "de", Notice: "wl-2026-12-21",
		Confirm: sha256.Sum256([]byte(fmt.Sprint("confirm", i))), Remove: sha256.Sum256([]byte(fmt.Sprint("remove", i)))}
}

func TestWaitlistLifecycle(t *testing.T) {
	s, pool := testStore(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	add := func(e WaitlistEntry, at time.Time, want bool) {
		t.Helper()
		if ok, err := s.JoinWaitlist(ctx, e, at); err != nil || ok != want {
			t.Fatalf("join=%v want %v err %v", ok, want, err)
		}
	}
	count := func(want int) {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_waitlist.entries`).Scan(&n); err != nil || n != want {
			t.Fatalf("rows=%d want %d err %v", n, want, err)
		}
	}
	a, b, c := waitlistEntry(1), waitlistEntry(2), waitlistEntry(3)
	add(a, now, true)
	dup := b
	dup.Address = "TEST1@example.invalid"
	add(dup, now.Add(23*time.Hour), false)
	if ok, err := s.ConfirmWaitlist(ctx, a.Confirm, now.Add(24*time.Hour)); err != nil || ok {
		t.Fatal("late confirmation", err)
	}
	if err := s.PurgeWaitlist(ctx, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	count(0)
	now = now.Add(25 * time.Hour)
	for _, e := range []WaitlistEntry{a, b, c} {
		add(e, now, true)
	}
	if ok, err := s.ConfirmWaitlist(ctx, a.Remove, now); err != nil || ok {
		t.Fatal("wrong purpose", err)
	}
	for _, want := range []bool{true, false} {
		if ok, err := s.ConfirmWaitlist(ctx, a.Confirm, now); err != nil || ok != want {
			t.Fatal("confirmation/replay", err)
		}
		if err := s.RemoveWaitlist(ctx, b.Remove); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveWaitlist(ctx, a.Confirm); err != nil {
		t.Fatal(err)
	}
	count(2)
	if err := s.PurgeWaitlist(ctx, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	count(1)
	if err := s.PurgeWaitlist(ctx, WaitlistEnd()); err != nil {
		t.Fatal(err)
	}
	count(0)
	add(a, WaitlistEnd(), false)
}

func TestWaitlistConcurrent(t *testing.T) {
	s, _ := testStore(t)
	now := WaitlistEnd().Add(-48 * time.Hour)
	ctx := t.Context()
	e := waitlistEntry(1)
	var wg sync.WaitGroup
	var joins, claims atomic.Int32
	for range 16 {
		wg.Go(func() {
			if ok, err := s.JoinWaitlist(ctx, e, now); err != nil {
				t.Error(err)
			} else if ok {
				joins.Add(1)
			}
		})
	}
	wg.Wait()
	if joins.Load() != 1 {
		t.Fatal("duplicate mail")
	}
	if ok, err := s.ConfirmWaitlist(ctx, e.Confirm, now); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := s.JoinWaitlist(ctx, waitlistEntry(2), now); err != nil || !ok {
		t.Fatal(err)
	}
	for range 16 {
		wg.Go(func() {
			claim, err := s.ClaimWaitlist(ctx, now)
			if err != nil {
				t.Error(err)
			} else if claim != "" {
				if err := s.DispatchWaitlist(ctx, claim, func() time.Time { return now }, func(address, locale string) bool {
					if address != e.Address || locale != e.Locale {
						t.Error("wrong recipient")
					}
					claims.Add(1)
					return false
				}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatal("duplicate or lost claim")
	}
	if ok, err := s.JoinWaitlist(ctx, e, now.Add(time.Hour)); err != nil || ok {
		t.Fatal("stale collector", err)
	}
}

func TestWaitlistThrottle(t *testing.T) {
	s, _ := testStore(t)
	now := WaitlistEnd().Add(-time.Hour)
	for i := range waitlistLimit {
		if ok, err := s.JoinWaitlist(t.Context(), waitlistEntry(i), now); err != nil || !ok {
			t.Fatal(err)
		}
	}
	if _, err := s.JoinWaitlist(t.Context(), waitlistEntry(99), now); !errors.Is(err, ErrWaitlistBusy) {
		t.Fatal("missing throttle", err)
	}
	if ok, err := s.JoinWaitlist(t.Context(), waitlistEntry(99), now.Add(time.Minute)); err != nil || !ok {
		t.Fatal(err)
	}
}

func TestWaitlistClaimWithdrawalRetryCrash(t *testing.T) {
	s, pool := testStore(t)
	now := WaitlistEnd().Add(-48 * time.Hour)
	ctx := t.Context()
	for i := range 3 {
		e := waitlistEntry(i)
		if ok, err := s.JoinWaitlist(ctx, e, now); err != nil || !ok {
			t.Fatal(err)
		}
		if ok, err := s.ConfirmWaitlist(ctx, e.Confirm, now); err != nil || !ok {
			t.Fatal(err)
		}
	}
	claim := func(at time.Time, want string) {
		t.Helper()
		if got, err := s.ClaimWaitlist(ctx, at); err != nil || got != want {
			t.Fatal("unexpected claim", err)
		}
	}
	a, b, c := waitlistEntry(0), waitlistEntry(1), waitlistEntry(2)
	claim(now, a.Address)
	if err := s.RemoveWaitlist(ctx, a.Remove); err != nil {
		t.Fatal(err)
	}
	unexpected := func(string, string) bool { t.Fatal("unexpected dispatch"); return false }
	if err := s.DispatchWaitlist(ctx, a.Address, func() time.Time { return now }, unexpected); err != nil {
		t.Fatal(err)
	}
	claim(now, b.Address)
	var sent int
	if err := s.DispatchWaitlist(ctx, b.Address, func() time.Time { return now }, func(string, string) bool { sent++; return true }); err != nil || sent != 1 {
		t.Fatal("retry", err)
	}
	claim(now, c.Address) // simulate process death during send
	claim(now, "")
	later := now.Add(time.Hour)
	if err := s.PurgeWaitlist(ctx, later); err != nil {
		t.Fatal(err)
	}
	claim(later, b.Address)
	if err := s.DispatchWaitlist(ctx, b.Address, func() time.Time { return later }, func(string, string) bool { sent++; return false }); err != nil || sent != 2 {
		t.Fatal("completion", err)
	}
	if err := s.DispatchWaitlist(ctx, b.Address, func() time.Time { return later }, unexpected); err != nil {
		t.Fatal(err)
	}
	claim(later, "")
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM ryft_waitlist.entries").Scan(&n); err != nil || n != 0 {
		t.Fatal("retained rows", err)
	}
}

func TestWaitlistBusyLaunchClosesCollection(t *testing.T) {
	s, _ := testStore(t)
	now := WaitlistEnd().Add(-time.Hour)
	for i := range waitlistLimit {
		if ok, err := s.JoinWaitlist(t.Context(), waitlistEntry(i), now); err != nil || !ok {
			t.Fatal(err)
		}
	}
	if _, err := s.ClaimWaitlist(t.Context(), now); !errors.Is(err, ErrWaitlistBusy) {
		t.Fatal("missing throttle", err)
	}
	if ok, err := s.JoinWaitlist(t.Context(), waitlistEntry(99), now.Add(time.Minute)); err != nil || ok {
		t.Fatal("closure rolled back", err)
	}
}

func TestWaitlistDispatchRechecksClock(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	e := waitlistEntry(1)
	now := WaitlistEnd().Add(-time.Minute)
	if ok, err := s.JoinWaitlist(ctx, e, now); err != nil || !ok {
		t.Fatal("join", err)
	}
	if ok, err := s.ConfirmWaitlist(ctx, e.Confirm, now); err != nil || !ok {
		t.Fatal("confirm", err)
	}
	address, err := s.ClaimWaitlist(ctx, now)
	if err != nil || address == "" {
		t.Fatal("claim", err)
	}
	// Simulate reaching midnight between durable claim and row lock.
	if err := s.DispatchWaitlist(ctx, address, WaitlistEnd, func(string, string) bool { t.Fatal("late handoff"); return false }); err != nil {
		t.Fatal(err)
	}
}
