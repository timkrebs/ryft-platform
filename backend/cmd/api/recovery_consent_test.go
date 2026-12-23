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

// A journal save is a write of health data behind the consent gate (D464): after a withdrawal it answers 403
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
// consent_required (D464): once with the withdrawal committing right after authentication loaded the user, once with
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

// An account that never consented gets, on the journal save and the two behavior writes, the answer a check-in gets
// (403 consent_required, the same body), and nothing is stored; the reads and the DELETE of its own behavior stay
// open (D464).
func TestJournalAndBehaviorWritesWithoutAnyConsent(t *testing.T) {
	rr := newRecoveryRig(t)
	ctx := context.Background()
	never := rr.user(true)
	rr.flags(nil, []uuid.UUID{never})
	ref := rr.do(never, http.MethodPut, checkins+"2026-11-26", night("2026-11-26", 7, 6))
	if ref.Code != http.StatusForbidden || errorCode(t, ref.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("the check-in without consent: %d %s", ref.Code, ref.Body)
	}
	path, body := journalSave()
	writes := []struct {
		name, method, path string
		body               any
	}{{"journal PUT", http.MethodPut, path, body}}
	for _, w := range behaviorWrites() {
		writes = append(writes, struct {
			name, method, path string
			body               any
		}{"behaviors " + w.name, w.method, "/v1/behaviors", w.body})
	}
	// The same answer as the check-in's: status, code and message (each body has its own request_id).
	answer := func(resp *httptest.ResponseRecorder) (int, string, string) {
		t.Helper()
		var e struct{ Error, Code string }
		if err := json.Unmarshal(resp.Body.Bytes(), &e); err != nil {
			t.Fatalf("%v: %s", err, resp.Body)
		}
		return resp.Code, e.Code, e.Error
	}
	refCode, refKey, refMsg := answer(ref)
	for _, w := range writes {
		resp := rr.do(never, w.method, w.path, w.body)
		if code, key, msg := answer(resp); code != refCode || key != refKey || msg != refMsg {
			t.Fatalf("%s without any consent: %d %s, want the check-in's %d %s", w.name, resp.Code, resp.Body, ref.Code, ref.Body)
		}
	}
	if days, entries := rr.journalRows(never); days != 0 || entries != 0 {
		t.Fatalf("refused saves stored %d days and %d answers", days, entries)
	}
	if own, choices := rr.behaviorRows(never); own != 0 || choices != 0 {
		t.Fatalf("refused writes stored %d own behaviors and %d choices", own, choices)
	}
	// What the account holds (say from a build before the gate) stays readable and removable.
	mine := uuid.New()
	if _, err := rr.pool.Exec(ctx, `INSERT INTO behaviors (id, user_id, slug, name_en, name_de, kind, category)
		VALUES ($1, $2, 'mine', 'Mine', 'Meins', 'yes_no', 'custom')`, mine, never); err != nil {
		t.Fatal(err)
	}
	rr.call(never, http.MethodGet, "/v1/behaviors", nil, http.StatusOK, nil)
	rr.call(never, http.MethodGet, "/v1/behaviors/impact", nil, http.StatusOK, nil)
	rr.call(never, http.MethodGet, path, nil, http.StatusOK, nil)
	rr.call(never, http.MethodDelete, "/v1/behaviors/"+mine.String(), nil, http.StatusNoContent, nil)
}

// behaviorWrite is one of the two writes of /v1/behaviors with a body that is valid: the PATCH that turns one
// built-in off and another on, and the POST of a custom behavior with a fresh id.
type behaviorWrite struct {
	name, method string
	body         map[string]any
	want         int // the status of a served write
}

func behaviorWrites() []behaviorWrite {
	return []behaviorWrite{
		{"PATCH", http.MethodPatch, map[string]any{"enabled": map[string]bool{
			behavior.BuiltinID("alcohol").String(): false, behavior.BuiltinID("sauna").String(): true}}, http.StatusOK},
		{"POST", http.MethodPost, map[string]any{"id": uuid.NewString(), "name": "Late meeting", "kind": "yes_no"}, http.StatusCreated},
	}
}

// behaviorRows counts the user's own behaviors and the user's choices (the PATCH and the POST both store some).
func (rr *recoveryRig) behaviorRows(user uuid.UUID) (own, choices int) {
	rr.t.Helper()
	ctx := context.Background()
	if err := rr.pool.QueryRow(ctx, `SELECT count(*) FROM behaviors WHERE user_id=$1`, user).Scan(&own); err != nil {
		rr.t.Fatal(err)
	}
	if err := rr.pool.QueryRow(ctx, `SELECT count(*) FROM user_behaviors WHERE user_id=$1`, user).Scan(&choices); err != nil {
		rr.t.Fatal(err)
	}
	return own, choices
}

// The two writes of /v1/behaviors are writes of health data behind the consent gate (D464; which behaviors a user
// tracks and a custom behavior's name): after a withdrawal they answer 403 consent_required (on and warn; off serves
// them) before the body is read and store nothing, the reads and the DELETE of one's own behavior stay open, and after
// a new grant both are stored.
func TestBehaviorWritesNeedConsent(t *testing.T) {
	var h *handler
	rr := newRecoveryRig(t, func(captured *handler) { h = captured })
	ctx := context.Background()
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn, config.ModeOff} {
		t.Run(string(mode), func(t *testing.T) {
			h.beta.Consent = mode
			user := rr.user()
			// An own behavior made while consented: the DELETE of it must work after the withdrawal.
			mine := uuid.New()
			rr.call(user, http.MethodPost, "/v1/behaviors", map[string]any{"id": mine.String(), "name": "Mine", "kind": "yes_no"}, http.StatusCreated, nil)
			if err := rr.st.RevokeConsent(ctx, user); err != nil {
				t.Fatal(err)
			}
			ownBefore, choicesBefore := rr.behaviorRows(user)
			if ownBefore != 1 || choicesBefore != 1 {
				t.Fatalf("before the writes: %d own behaviors and %d choices, want 1 and 1", ownBefore, choicesBefore)
			}

			for _, w := range behaviorWrites() {
				resp := rr.do(user, w.method, "/v1/behaviors", w.body)
				if mode == config.ModeOff {
					if resp.Code != w.want {
						t.Fatalf("%s, consent off, withdrawn: %d %s, want %d (served)", w.name, resp.Code, resp.Body, w.want)
					}
					continue
				}
				if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
					t.Fatalf("%s, withdrawn, consent %s: %d %s", w.name, mode, resp.Code, resp.Body)
				}
				// The body is not read before the gate: a body that does not parse is refused the same way.
				if resp := rr.do(user, w.method, "/v1/behaviors", "{not json"); resp.Code != http.StatusForbidden {
					t.Fatalf("%s, an unparsable body without consent: %d %s, want 403", w.name, resp.Code, resp.Body)
				}
			}
			own, choices := rr.behaviorRows(user)
			if mode == config.ModeOff {
				if own != 2 || choices != 4 { // the served PATCH adds two choices, the served POST a behavior and its choice
					t.Fatalf("consent off: %d own behaviors and %d choices, want 2 and 4", own, choices)
				}
				return
			}
			if own != ownBefore || choices != choicesBefore {
				t.Fatalf("refused writes changed the rows: %d own behaviors and %d choices, want %d and %d", own, choices, ownBefore, choicesBefore)
			}

			// The read and the erasure of one's own data stay open.
			rr.call(user, http.MethodGet, "/v1/behaviors", nil, http.StatusOK, nil)
			rr.call(user, http.MethodDelete, "/v1/behaviors/"+mine.String(), nil, http.StatusNoContent, nil)

			// Granted again: the user is read with the new consent and both writes are stored.
			if err := rr.st.GrantConsent(ctx, user, rr.policy, nil); err != nil {
				t.Fatal(err)
			}
			for _, w := range behaviorWrites() {
				rr.call(user, w.method, "/v1/behaviors", w.body, w.want, nil)
			}
			if own, choices := rr.behaviorRows(user); own != 2 || choices != 4 { // the archived one stays a row
				t.Fatalf("after a new grant: %d own behaviors and %d choices, want 2 and 4", own, choices)
			}
		})
	}
}

// A write of /v1/behaviors that was admitted on a consent that is withdrawn by the time it writes stores nothing and
// answers consent_required (D464): once with the withdrawal committing right after authentication loaded the user,
// once with a user value that carries the old grant (what a request queued behind the withdrawal holds).
func TestBehaviorWritesRefuseAConsentRevokedAfterAdmission(t *testing.T) {
	var h *handler
	rr := newRecoveryRig(t, func(captured *handler) { h = captured })
	ctx := context.Background()

	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} { // warn acts as on for these writes
		h.beta.Consent = mode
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
		for _, w := range behaviorWrites() {
			user := rr.user()
			raw, err := json.Marshal(w.body)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(w.method, "/v1/behaviors", bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer "+user.String())
			resp := httptest.NewRecorder()
			srv.ServeHTTP(resp, req)
			if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
				t.Fatalf("%s, consent %s, withdrawn after admission: %d %s", w.name, mode, resp.Code, resp.Body)
			}
			if own, choices := rr.behaviorRows(user); own != 0 || choices != 0 {
				t.Fatalf("%s, consent %s: a refused write stored %d own behaviors and %d choices", w.name, mode, own, choices)
			}
		}
	}

	// The handlers with the user as it was read before the withdrawal (the gate lets it in, the store's recheck refuses).
	h.beta.Consent = config.ModeOn
	writes := behaviorWrites()
	for i, fn := range []http.HandlerFunc{h.patchBehaviors, h.createBehavior} {
		w := writes[i]
		user := rr.user()
		stale, err := rr.st.EnsureUser(ctx, store.Identity{ID: user})
		if err != nil || stale.Consent == nil {
			t.Fatalf("%s: the user read with consent: %+v %v", w.name, stale.Consent, err)
		}
		if err := rr.st.RevokeConsent(ctx, user); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(w.body)
		if err != nil {
			t.Fatal(err)
		}
		resp := call(t, fn, stale, w.method, "/v1/behaviors", string(raw))
		if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
			t.Fatalf("%s, a stale grant: %d %s", w.name, resp.Code, resp.Body)
		}
		if own, choices := rr.behaviorRows(user); own != 0 || choices != 0 {
			t.Fatalf("%s, a stale grant stored %d own behaviors and %d choices", w.name, own, choices)
		}
	}
}
