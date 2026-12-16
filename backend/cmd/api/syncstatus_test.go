package main

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestTodayState(t *testing.T) {
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	scored := now.Add(-time.Hour)
	fresh := map[string]time.Time{"hr": now.Add(-10 * time.Minute)}
	for _, c := range []struct {
		name string
		st   store.SyncState
		want string
	}{
		{"queued", store.SyncState{Latest: fresh, Pending: []string{"2026-10-21"}, TodayScoredAt: &scored, TodayHasSleep: true}, "pending"},
		{"scored with a night", store.SyncState{Latest: fresh, TodayScoredAt: &scored, TodayHasSleep: true}, "scored"},
		{"scored, no night yet", store.SyncState{Latest: fresh, TodayScoredAt: &scored}, "waiting_for_sleep"},
		{"fresh data, no score yet", store.SyncState{Latest: fresh}, "pending"},
		{"nothing for 21 h", store.SyncState{Latest: map[string]time.Time{"hr": now.Add(-21 * time.Hour)}, TodayScoredAt: &scored}, "stale"},
		{"never any data", store.SyncState{Latest: map[string]time.Time{}}, "stale"},
		{"another day pending only", store.SyncState{Latest: fresh, Pending: []string{"2026-10-19"}, TodayScoredAt: &scored, TodayHasSleep: true}, "scored"},
	} {
		if got := todayState(c.st, "2026-10-21", now); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestGateFor(t *testing.T) {
	current := &model.Consent{PolicyVersion: "2026-10-20"}
	h := &handler{beta: config.Beta{Gate: config.ModeWarn, Consent: config.ModeWarn, PrivacyPolicyVersion: "2026-10-20"}}
	if g := h.gateFor(model.User{}); g == nil || *g != "invite_required" {
		t.Fatalf("warn still says what is missing, the invite first: %v", g)
	}
	if g := h.gateFor(model.User{BetaAccess: true}); g == nil || *g != "consent_required" {
		t.Fatalf("consent: %v", g)
	}
	if g := h.gateFor(model.User{BetaAccess: true, Consent: current}); g != nil {
		t.Fatalf("nothing missing: %v", *g)
	}
	h.beta = config.Beta{Gate: config.ModeOff, Consent: config.ModeOff}
	if g := h.gateFor(model.User{}); g != nil {
		t.Fatalf("both off: %v", *g)
	}
}

func TestImportComplete(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pending       []string
		sources       []model.SyncSource
		consentBlocks bool
		want          bool
	}{
		{name: "nothing pending", want: true},
		{name: "old unscored day", pending: []string{"2025-12-01"}},
		{name: "provider delivery", sources: []model.SyncSource{{Status: model.SyncSourceOK}, {Status: model.SyncSourcePending}}},
		{name: "provider error does not block scoring", sources: []model.SyncSource{{Status: model.SyncSourceError}}, want: true},
		{name: "consent blocks with an empty queue", consentBlocks: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := importComplete(store.SyncState{Pending: tc.pending}, tc.sources, tc.consentBlocks); got != tc.want {
				t.Errorf("complete = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestImportConsentBlocks(t *testing.T) {
	const current = "2026-12-01"
	for _, mode := range []config.Mode{config.ModeOff, config.ModeWarn, config.ModeOn} {
		h := &handler{beta: config.Beta{Consent: mode, PrivacyPolicyVersion: current}}
		for _, tc := range []struct {
			name    string
			consent *model.Consent
		}{
			{"no grant", nil},
			{"older grant", &model.Consent{PolicyVersion: "2026-11-28"}},
			{"current grant", &model.Consent{PolicyVersion: current}},
		} {
			t.Run(string(mode)+"/"+tc.name, func(t *testing.T) {
				want := mode == config.ModeOn && tc.consent == nil
				if got := h.importConsentBlocks(model.User{Consent: tc.consent}); got != want {
					t.Errorf("consent blocks scoring = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestSyncStatusCacheConsentAndExpiry(t *testing.T) {
	c := syncCache{entries: map[uuid.UUID]syncEntry{}}
	u := uuid.New()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	c.put(u, syncEntry{at: now, status: model.SyncStatus{ImportCoverage: &model.ImportCoverage{Complete: true}}, uploadConsentBlocks: true})
	if got, ok := c.get(u, now.Add(9*time.Second), false, true); !ok || got.ImportCoverage == nil || !got.ImportCoverage.Complete {
		t.Fatal("coverage must be cached for the same account and consent state")
	}
	if _, ok := c.get(u, now, true, true); ok {
		t.Error("an answer from before consent was withdrawn must miss the cache")
	}
	if _, ok := c.get(u, now, false, false); ok {
		t.Error("a change to upload consent alone must miss the cache")
	}
	if _, ok := c.get(uuid.New(), now, false, true); ok {
		t.Error("another account must miss the cache")
	}
	if _, ok := c.get(u, now.Add(10*time.Second), false, true); ok {
		t.Error("the answer must expire after 10 seconds")
	}
}
