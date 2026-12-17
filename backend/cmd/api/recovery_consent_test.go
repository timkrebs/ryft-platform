package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/behavior"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// A consent withdrawn after the request was admitted but before the write commits answers consent_required, as the
// gate does, and stores nothing (D300). Postgres: RYFT_TEST_POSTGRES_URL.

func TestRecoveryWritesRefuseAConsentRevokedAfterAdmission(t *testing.T) {
	var h *handler
	rr := newRecoveryRig(t, func(captured *handler) { h = captured })
	ctx := context.Background()
	user := rr.user()
	rr.flags(nil, []uuid.UUID{user})
	wake := time.Date(2026, 11, 26, 6, 0, 0, 0, time.UTC)
	workout := uuid.New()
	if _, err := rr.pool.Exec(ctx, `INSERT INTO workouts (id, user_id, activity, start_at, end_at, source)
		VALUES ($1, $2, 'running', $3, $4, 'Watch')`, workout, user, wake.Add(-20*time.Hour), wake.Add(-19*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// The same chain as the rig's, except that the withdrawal commits right after authentication loaded the user
	// (so the request is admitted on a consent that is gone by the time the write runs).
	revoke := false
	beta := h.beta
	mux := newMux(h, muxOptions{log: h.log, verifier: nutritionVerifier{}, ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: beta.Gate, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey,
		clients: httpx.NewClientKeys(1),
		loadUser: func(ctx context.Context, p auth.Principal) (model.User, error) {
			u, err := ensureUser(rr.st)(ctx, p)
			if err == nil && revoke {
				err = rr.st.RevokeConsent(ctx, p.UserID)
			}
			return u, err
		}})
	srv := httpx.Instrument(h.log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))
	send := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+user.String())
		resp := httptest.NewRecorder()
		srv.ServeHTTP(resp, req)
		return resp
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := rr.pool.QueryRow(ctx, query, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	grant := func() {
		t.Helper()
		if err := rr.st.GrantConsent(ctx, user, nutritionPolicy, nil); err != nil {
			t.Fatal(err)
		}
	}

	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} { // warn acts as on for these writes
		h.beta.Consent = mode
		for _, c := range []struct {
			name, method, path, table string
			body                      any
		}{
			{"check-in", http.MethodPut, checkins + "2026-11-26", "recovery_checkins", night("2026-11-26", 7, 6)},
			{"session RPE", http.MethodPut, "/v1/workouts/" + workout.String() + "/rpe", "workout_ratings", map[string]any{"session_rpe": 8}},
		} {
			rows := `SELECT count(*) FROM ` + c.table + ` WHERE user_id=$1`
			grant()
			revoke = true
			resp := send(c.method, c.path, c.body)
			revoke = false
			if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
				t.Fatalf("%s, consent %s, revoked after admission: %d %s", c.name, mode, resp.Code, resp.Body)
			}
			if n := count(rows); n != 0 {
				t.Fatalf("%s, consent %s: a refused write left %d rows", c.name, mode, n)
			}
			// Consent regranted, nothing withdrawn: the write goes through (a 200 and a row).
			grant()
			if resp := send(c.method, c.path, c.body); resp.Code != http.StatusOK {
				t.Fatalf("%s, consent %s, consented: %d %s", c.name, mode, resp.Code, resp.Body)
			}
			if n := count(rows); n != 1 {
				t.Fatalf("%s, consent %s: %d rows after the write, want 1", c.name, mode, n)
			}
			if _, err := rr.pool.Exec(ctx, `DELETE FROM `+c.table+` WHERE user_id=$1`, user); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// journalSave is the PUT of one yes/no answer (alcohol) for yesterday, and the path it goes to.
func journalSave() (path string, body map[string]any) {
	day := time.Now().UTC().AddDate(0, 0, -1).Format(dayLayout)
	return "/v1/journal/" + day, map[string]any{"entries": []map[string]any{
		{"behavior_id": behavior.BuiltinID("alcohol").String(), "value_bool": true}}}
}

// journalRows counts the user's stored journal days and answers.
func (rr *recoveryRig) journalRows(user uuid.UUID) (days, entries int) {
	rr.t.Helper()
	ctx := context.Background()
	if err := rr.pool.QueryRow(ctx, `SELECT count(*) FROM journal_days WHERE user_id=$1`, user).Scan(&days); err != nil {
		rr.t.Fatal(err)
	}
	if err := rr.pool.QueryRow(ctx, `SELECT count(*) FROM journal_entries WHERE user_id=$1`, user).Scan(&entries); err != nil {
		rr.t.Fatal(err)
	}
	return days, entries
}

// A journal save is a write of health data behind the consent gate (D442): after a withdrawal it answers 403
// consent_required (on and warn; off serves it) before the body is read and stores no day and no answer, the read of
// a day stays open, and after a new grant (the user read again) the save is stored.
func TestJournalSaveNeedsConsent(t *testing.T) {
	var h *handler
	rr := newRecoveryRig(t, func(captured *handler) { h = captured })
	ctx := context.Background()
	path, body := journalSave()
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn, config.ModeOff} {
		t.Run(string(mode), func(t *testing.T) {
			h.beta.Consent = mode
			user := rr.user()
			if err := rr.st.RevokeConsent(ctx, user); err != nil {
				t.Fatal(err)
			}
			resp := rr.do(user, http.MethodPut, path, body)
			if mode == config.ModeOff {
				if resp.Code != http.StatusOK {
					t.Fatalf("consent off, withdrawn: %d %s, want the save served", resp.Code, resp.Body)
				}
				if days, entries := rr.journalRows(user); days != 1 || entries != 1 {
					t.Fatalf("consent off: %d days and %d answers stored, want 1 and 1", days, entries)
				}
				return
			}
			if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
				t.Fatalf("withdrawn, consent %s: %d %s", mode, resp.Code, resp.Body)
			}
			if days, entries := rr.journalRows(user); days != 0 || entries != 0 {
				t.Fatalf("a refused save stored %d days and %d answers", days, entries)
			}
			// The body is not read before the gate: a body that does not parse is refused the same way.
			if resp := rr.do(user, http.MethodPut, path, "{not json"); resp.Code != http.StatusForbidden {
				t.Fatalf("an unparsable body without consent: %d %s, want 403", resp.Code, resp.Body)
			}
			rr.call(user, http.MethodGet, path, nil, http.StatusOK, nil) // reading stays open

			// Granted again: the user is read with the new consent and the save is stored.
			if err := rr.st.GrantConsent(ctx, user, rr.policy, nil); err != nil {
				t.Fatal(err)
			}
			rr.call(user, http.MethodPut, path, body, http.StatusOK, nil)
			if days, entries := rr.journalRows(user); days != 1 || entries != 1 {
				t.Fatalf("after a new grant: %d days and %d answers, want 1 and 1", days, entries)
			}
		})
	}
}

// A journal save that was admitted on a consent that is withdrawn by the time it writes stores nothing and answers
// consent_required (D442): once with the withdrawal committing right after authentication loaded the user, once with
// a user value that carries the old grant (what a request that was queued behind the withdrawal holds).
func TestJournalSaveRefusesAConsentRevokedAfterAdmission(t *testing.T) {
	var h *handler
	rr := newRecoveryRig(t, func(captured *handler) { h = captured })
	ctx := context.Background()
	path, body := journalSave()

	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} { // warn acts as on for this write
		h.beta.Consent = mode
		user := rr.user()
		mux := newMux(h, muxOptions{log: h.log, verifier: nutritionVerifier{}, ready: func(context.Context) error { return nil },
			tick: http.NotFoundHandler(), gate: h.beta.Gate, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey,
			clients: httpx.NewClientKeys(1),
			loadUser: func(ctx context.Context, p auth.Principal) (model.User, error) {
				u, err := ensureUser(rr.st)(ctx, p)
				if err == nil {
					err = rr.st.RevokeConsent(ctx, p.UserID)
				}
				return u, err
			}})
		srv := httpx.Instrument(h.log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+user.String())
		resp := httptest.NewRecorder()
		srv.ServeHTTP(resp, req)
		if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
			t.Fatalf("consent %s, withdrawn after admission: %d %s", mode, resp.Code, resp.Body)
		}
		if days, entries := rr.journalRows(user); days != 0 || entries != 0 {
			t.Fatalf("consent %s: a refused save stored %d days and %d answers", mode, days, entries)
		}
	}

	// The handler with the user as it was read before the withdrawal (the gate lets it in, the store's recheck refuses).
	h.beta.Consent = config.ModeOn
	user := rr.user()
	stale, err := rr.st.EnsureUser(ctx, store.Identity{ID: user})
	if err != nil || stale.Consent == nil {
		t.Fatalf("the user read with consent: %+v %v", stale.Consent, err)
	}
	if err := rr.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp := call(t, h.putJournal, stale, http.MethodPut, path, string(raw), "day", path[len("/v1/journal/"):])
	if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("a stale grant: %d %s", resp.Code, resp.Body)
	}
	if days, entries := rr.journalRows(user); days != 0 || entries != 0 {
		t.Fatalf("a stale grant stored %d days and %d answers", days, entries)
	}
}
