package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The bench's api key, built at runtime so no key-shaped literal sits in the tree.
var ingestControlsKey = "ingest-" + strings.Repeat("i", 24)

// Every route of ingest's user chain is classified: both uploads pause with sync, none is on the narrow path.
func TestEveryIngestRouteIsClassified(t *testing.T) {
	patterns := (&handler{}).userRoutes().Patterns()
	if len(patterns) != 3 {
		t.Fatalf("routes: %v", patterns)
	}
	for _, p := range patterns {
		c, ok := ingestControls[p]
		switch {
		case !ok:
			t.Errorf("%s is not classified: add it to ingestControls", p)
		case c.Narrow || c.Config:
			t.Errorf("%s: ingest serves no route of the narrow path", p)
		case strings.HasPrefix(p, "POST ") && c.Scope != model.ScopeSync:
			t.Errorf("%s: an upload pauses with sync, not %q", p, c.Scope)
		}
	}
	if len(ingestControls) != len(patterns) {
		t.Errorf("ingestControls classifies routes ingest does not register: %v", ingestControls)
	}
}

type ingestLaunch struct {
	t      *testing.T
	mux    http.Handler
	user   model.User
	pauses []model.AdminMaintenancePause
}

// newIngestLaunch is ingest's mux on a closed pool for one fixed user: a request the controls let through fails
// later (the database), never with one of their codes.
func newIngestLaunch(t *testing.T, builds config.AppMinBuild) *ingestLaunch {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://ingest@127.0.0.1:1/ryft")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	l := &ingestLaunch{t: t, user: model.User{TZ: "UTC", BetaAccess: true}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &handler{st: store.New(pool), log: log, builds: builds,
		beta: config.Beta{Gate: config.ModeOn, Consent: config.ModeOn, PrivacyPolicyVersion: "2026-10-26"},
		loadUser: func(_ context.Context, p auth.Principal) (model.User, error) {
			u := l.user
			u.ID = p.UserID
			return u, nil
		},
		pauses: func(context.Context) ([]model.AdminMaintenancePause, error) { return l.pauses, nil }}
	l.mux = newMux(h, log, auth.NewAPIKey(ingestControlsKey, uuid.New()), http.NotFoundHandler())
	return l
}

func (l *ingestLaunch) sync(path string, headers ...string) (int, model.APIError, http.Header) {
	l.t.Helper()
	return l.syncBody(path, `{"device_id":"`+uuid.NewString()+`","samples":[],"sleep":[],"workouts":[]}`, headers...)
}

func (l *ingestLaunch) syncBody(path, body string, headers ...string) (int, model.APIError, http.Header) {
	l.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+ingestControlsKey+":"+uuid.NewString())
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	l.mux.ServeHTTP(rec, req)
	var e model.APIError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return rec.Code, e, rec.Header()
}

func ingestCode(e model.APIError) string {
	if e.Code == nil {
		return ""
	}
	return *e.Code
}

// A blocked account: both uploads answer 403 account_blocked, before the pause, the minimum and the gates; a
// paused sync answers 503 maintenance before the invite and consent gates; below the hard minimum 403
// update_required before a pause; absent state uploads as before.
func TestIngestLaunchControls(t *testing.T) {
	l := newIngestLaunch(t, config.AppMinBuild{Soft: "20261220", Hard: "20261210"})
	paths := []string{"/v1/sync", "/v1/wearables/healthkit/sync"}
	at := time.Now()

	// A blocked account's upload is decided from its page (SEC3), so the chain's answers come first: below the hard
	// minimum update_required, paused maintenance; then a page with anything but deletions is account_blocked,
	// before the invite and consent gates.
	l.user = model.User{TZ: "UTC", BlockedAt: &at} // no access, no consent either
	l.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeSync, RetryAfterSec: 300}}
	if _, e, _ := l.sync("/v1/sync", model.HeaderAppBuild, "20261201"); ingestCode(e) != model.CodeUpdateRequired {
		t.Errorf("blocked + hard + paused: %+v", e)
	}
	if _, e, _ := l.sync("/v1/sync"); ingestCode(e) != model.CodeMaintenance {
		t.Errorf("blocked + paused: %+v", e)
	}
	l.pauses = nil
	for _, p := range paths {
		if status, e, _ := l.sync(p); status != 403 || ingestCode(e) != model.CodeAccountBlocked {
			t.Errorf("%s blocked, an empty page: %d %+v", p, status, e)
		}
	}
	if _, e, _ := l.syncBody("/v1/sync", `{"device_id":"`+uuid.NewString()+`","samples":[],"sleep":[],"workouts":[],"deleted":[{"kind":"sample","id":"`+uuid.NewString()+`"}]}`); ingestCode(e) != model.CodeInviteRequired {
		t.Errorf("blocked, deletions only: the gates answer next, got %+v", e)
	}
	l.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeSync, RetryAfterSec: 300}}
	l.user.BlockedAt = nil
	if _, e, _ := l.sync("/v1/sync", model.HeaderAppBuild, "20261201"); ingestCode(e) != model.CodeUpdateRequired {
		t.Errorf("hard + paused: %+v", e)
	}
	for _, p := range paths {
		status, e, hdr := l.sync(p)
		if status != 503 || ingestCode(e) != model.CodeMaintenance || e.Scope == nil || *e.Scope != model.ScopeSync ||
			e.State == nil || *e.State != model.MaintenancePaused || hdr.Get("Retry-After") != "300" {
			t.Errorf("%s paused, no access, no consent: %d %v %+v", p, status, hdr, e)
		}
	}
	l.pauses = []model.AdminMaintenancePause{{Scope: model.ScopeTraining, RetryAfterSec: 300}}
	if _, e, _ := l.sync("/v1/sync"); ingestCode(e) != model.CodeInviteRequired {
		t.Errorf("another scope paused: %+v", e)
	}
	l.pauses = nil
	l.user.BetaAccess = true
	if _, e, _ := l.sync("/v1/sync", model.HeaderAppBuild, "20261215"); ingestCode(e) != model.CodeConsentRequired {
		t.Errorf("below soft only, no consent: %+v", e)
	}
}

func TestAlreadyStored(t *testing.T) {
	dup := model.SyncIgnored{}
	dup.Workouts.Duplicate = 1
	for _, c := range []struct {
		name                     string
		samples, sleep, workouts int
		applied                  store.Applied
		ignored                  model.SyncIgnored
		want                     bool
	}{
		{"a repeat", 0, 0, 0, store.Applied{}, dup, true},
		{"an empty page", 0, 0, 0, store.Applied{}, model.SyncIgnored{}, false},
		{"a new sample", 1, 0, 0, store.Applied{}, dup, false},
		{"a deletion", 0, 0, 0, store.Applied{Deleted: model.SyncDeleted{Samples: 1}}, dup, false},
		{"a fold", 0, 0, 0, store.Applied{Folded: 1}, dup, false},
	} {
		if got := alreadyStored(c.samples, c.sleep, c.workouts, c.applied, c.ignored); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
