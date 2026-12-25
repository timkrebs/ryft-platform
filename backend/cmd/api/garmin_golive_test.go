package main

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The Garmin routes as they run once privacy 2026-12-23 is in force with the preview off and a cap of 100 (D466,
// deploy/run/config.env): ConnectGate{Policy: "2026-12-23", Preview: false}, garmin served. The provider is the
// fake under Garmin's name; no Garmin address or id is involved.

const (
	goLiveStart   = "/v1/me/connections/garmin/start"
	goLiveConfirm = "/v1/me/connections/garmin/confirm"
)

func newGoLiveRig(t *testing.T) *connRig {
	t.Helper()
	rg := newConnRig(t, withGarminPolicy)
	rg.conn.cfg.Caps["garmin"] = 100
	g := rg.conn.connectGate()
	if g.Policy != "2026-12-23" || g.Preview || g.PreviewOn("garmin") || !g.Open("garmin") {
		t.Fatalf("not the go-live configuration: %+v", g)
	}
	return rg
}

// connectRows counts what a connect attempt can leave for the account: the connection, its tokens, a pending grant.
func connectRows(t *testing.T, rg *connRig, u uuid.UUID) int {
	t.Helper()
	return rowsOf(t, rg.pool, `SELECT (SELECT count(*) FROM connections WHERE user_id=$1)
		+ (SELECT count(*) FROM connection_tokens WHERE user_id=$1)
		+ (SELECT count(*) FROM connection_pending WHERE user_id=$1)`, u)
}

func wantConsentRequired(t *testing.T, rg *connRig, u uuid.UUID, path string, body any) {
	t.Helper()
	if w := rg.do(u, "POST", path, body); w.Code != 403 || codeOf(w) != model.CodeConsentRequired {
		t.Fatalf("%s: %d %s, want 403 %s", path, w.Code, w.Body, model.CodeConsentRequired)
	}
}

// Cases 1 and 11: start, callback and confirm for an account with a 2026-12-23 grant (one connection, history
// "none" in both lists); an older grant (2026-12-17, 2026-12-08) is 403 consent_required with nothing stored,
// whether the account is on the connect.garmin allow-list or not.
func TestGarminGoLiveFlowAndOlderGrants(t *testing.T) {
	// D466: with the preview off, connect.garmin decides nothing; a disabled flag row changes nothing either.
	t.Run("2026-12-23 grant without the flag", func(t *testing.T) {
		rg := newGoLiveRig(t)
		u := rg.account()
		rg.flag("garmin")
		conn := rg.connectAccount(u, "garmin")
		if conn.Status != model.ConnectionConnected || connectRows(t, rg, u) != 3 {
			t.Fatalf("connection %+v", conn)
		}
	})
	t.Run("2026-12-23 grant", func(t *testing.T) {
		rg := newGoLiveRig(t)
		u := rg.account()
		list := decode[model.ConnectionsResponse](t, rg.do(u, "GET", "/v1/me/connections", nil), 200)
		if len(list.Connections) != 0 || len(list.Available) != 1 || list.Available[0].Provider != "garmin" || !list.Available[0].Accepting ||
			list.Available[0].History != model.ConnectionHistoryNone {
			t.Fatalf("before: %+v", list)
		}
		conn := rg.connectAccount(u, "garmin")
		if conn.Status != model.ConnectionConnected || conn.Provider != "garmin" || conn.History != model.ConnectionHistoryNone || conn.ProviderUserID == nil {
			t.Fatalf("confirm: %+v", conn)
		}
		if n := rowsOf(t, rg.pool, `SELECT count(*) FROM connections WHERE user_id=$1 AND provider='garmin' AND status='connected' AND policy_version='2026-12-23'`, u); n != 1 {
			t.Fatalf("%d connections", n)
		}
		if n := rowsOf(t, rg.pool, `SELECT count(*) FROM connection_tokens WHERE user_id=$1 AND provider='garmin'`, u); n != 1 {
			t.Fatalf("%d token rows", n)
		}
		w := rg.do(u, "GET", "/v1/me/connections", nil)
		after := decode[model.ConnectionsResponse](t, w, 200)
		if len(after.Connections) != 1 || after.Connections[0].History != model.ConnectionHistoryNone || len(after.Available) != 1 ||
			after.Available[0].History != model.ConnectionHistoryNone {
			t.Fatalf("after: %+v", after)
		}
		// API.md, Connections: `history` "none", only data from the connection on.
		if n := strings.Count(w.Body.String(), `"history":"none"`); n != 2 {
			t.Fatalf("%d history fields on the wire: %s", n, w.Body)
		}
	})
	for _, grant := range []string{"2026-12-17", "2026-12-08"} {
		for _, listed := range []bool{false, true} {
			t.Run(grant+"/listed="+strconv.FormatBool(listed), func(t *testing.T) {
				rg := newGoLiveRig(t)
				u := rg.account(true)
				if err := rg.st.GrantConsent(t.Context(), u, grant, nil); err != nil {
					t.Fatal(err)
				}
				if listed {
					rg.flag("garmin", u)
				}
				wantConsentRequired(t, rg, u, goLiveStart, nil)
				wantConsentRequired(t, rg, u, goLiveConfirm, model.ConnectConfirmPost{Ticket: connect.NewTicket()})
				if n := connectRows(t, rg, u) + rowsOf(t, rg.pool, `SELECT count(*) FROM connection_states WHERE user_id=$1`, u); n != 0 {
					t.Fatalf("%d rows stored", n)
				}
				if len(rg.other.Calls()) != 0 {
					t.Fatalf("the provider was called: %+v", rg.other.Calls())
				}
			})
		}
	}
	// Review of D466: Garmin needs the grant even with general consent enforcement off.
	t.Run("2026-12-08 grant with enforcement off", func(t *testing.T) {
		rg := newGoLiveRig(t)
		rg.conn.beta.Consent = config.ModeOff
		u := rg.account(true)
		if err := rg.st.GrantConsent(t.Context(), u, "2026-12-08", nil); err != nil {
			t.Fatal(err)
		}
		wantConsentRequired(t, rg, u, goLiveStart, nil)
		wantConsentRequired(t, rg, u, goLiveConfirm, model.ConnectConfirmPost{Ticket: connect.NewTicket()})
		if n := connectRows(t, rg, u); n != 0 {
			t.Fatalf("%d rows stored", n)
		}
	})
	// The grant falls back to an older text between start and callback: the callback exchanges nothing and stores
	// nothing (status=error, reason no_consent).
	t.Run("older grant before the callback", func(t *testing.T) {
		rg := newGoLiveRig(t)
		u := rg.account()
		st := decode[model.ConnectStart](t, rg.do(u, "POST", goLiveStart, nil), 200)
		if err := rg.st.GrantConsent(t.Context(), u, "2026-12-17", nil); err != nil {
			t.Fatal(err)
		}
		au, err := url.Parse(st.AuthorizeURL)
		if err != nil {
			t.Fatal(err)
		}
		w := rg.do(uuid.Nil, "GET", au.RequestURI(), nil)
		loc, _ := url.Parse(w.Header().Get("Location"))
		if w.Code != 302 || loc == nil || loc.Query().Get("status") != model.CallbackError || loc.Query().Get("ticket") != "" {
			t.Fatalf("callback: %d %s", w.Code, w.Header().Get("Location"))
		}
		if n := connectRows(t, rg, u); n != 0 || len(rg.other.Calls()) != 0 {
			t.Fatalf("%d rows stored, provider calls %+v", n, rg.other.Calls())
		}
	})
	// The grant falls back to 2026-12-08 between callback and confirm: 403, no connection; the ticket stays usable and
	// confirms once the account consents to 2026-12-23 again (API.md: a consent refusal leaves the ticket usable).
	t.Run("older grant before the confirm", func(t *testing.T) {
		rg := newGoLiveRig(t)
		u := rg.account()
		_, loc := rg.begin(u, "garmin")
		ticket := model.ConnectConfirmPost{Ticket: loc.Query().Get("ticket")}
		if err := rg.st.GrantConsent(t.Context(), u, "2026-12-08", nil); err != nil {
			t.Fatal(err)
		}
		wantConsentRequired(t, rg, u, goLiveConfirm, ticket)
		if n := rowsOf(t, rg.pool, `SELECT (SELECT count(*) FROM connections WHERE user_id=$1) + (SELECT count(*) FROM connection_tokens WHERE user_id=$1)`, u); n != 0 {
			t.Fatalf("%d connection rows after a refused confirm", n)
		}
		if err := rg.st.GrantConsent(t.Context(), u, "2026-12-23", nil); err != nil {
			t.Fatal(err)
		}
		if c := decode[model.Connection](t, rg.do(u, "POST", goLiveConfirm, ticket), 200); c.Status != model.ConnectionConnected {
			t.Fatalf("confirm after the new grant: %+v", c)
		}
	})
}

// Preview off under 2026-12-17 (main before #431): that text does not name Garmin, so Garmin is served to no
// account, allow-listed or not (D455, D466).
func TestGarminNotServedUnderAnUnnamedPolicyWithThePreviewOff(t *testing.T) {
	rg := newConnRig(t, func(b *config.Beta, _ *config.AppAttest) { b.PrivacyPolicyVersion = "2026-12-17" })
	if g := rg.conn.connectGate(); g.Preview || g.Open("garmin") {
		t.Fatalf("gate %+v", g)
	}
	for _, flag := range []string{"absent", "disabled", "listed"} {
		listed, unlisted := rg.account(), rg.account() // fresh accounts: the start budget is per account
		switch flag {
		case "disabled":
			rg.flag("garmin")
		case "listed":
			rg.flag("garmin", listed)
		}
		for _, u := range []uuid.UUID{listed, unlisted} {
			if l := decode[model.ConnectionsResponse](t, rg.do(u, "GET", "/v1/me/connections", nil), 200); len(l.Available) != 0 {
				t.Fatalf("flag %s: available %+v", flag, l.Available)
			}
			if w := rg.do(u, "POST", goLiveStart, nil); w.Code != 404 || codeOf(w) != model.CodeUnknownProvider {
				t.Fatalf("flag %s: start %d %s", flag, w.Code, w.Body)
			}
			if w := rg.do(u, "POST", goLiveConfirm, model.ConnectConfirmPost{Ticket: connect.NewTicket()}); w.Code != 404 || codeOf(w) != model.CodeUnknownProvider {
				t.Fatalf("flag %s: confirm %d %s", flag, w.Code, w.Body)
			}
			if n := connectRows(t, rg, u) + rowsOf(t, rg.pool, `SELECT count(*) FROM connection_states WHERE user_id=$1`, u); n != 0 {
				t.Fatalf("flag %s: %d rows stored", flag, n)
			}
		}
	}
}

// Case 2: cap 100 counts the live connections and the open starts of the other accounts. With 99 connected and one
// account's start open, the 101st start is refused 409 connection_limit (accepting false), stores no state, and the
// holder's own repeat start never meets the cap.
func TestGarminGoLiveCapOf100(t *testing.T) {
	rg := newGoLiveRig(t)
	for i := range 99 {
		u := rg.account(true)
		if _, err := rg.pool.Exec(t.Context(), `INSERT INTO connections (user_id, provider, provider_user_id, status, permissions, policy_version)
			VALUES ($1,'garmin',$2,'connected','{HEALTH_EXPORT}','2026-12-23')`, u, "synthetic-cap-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	last, over := rg.account(), rg.account()
	// The 100th place: an open start.
	decode[model.ConnectStart](t, rg.do(last, "POST", goLiveStart, nil), 200)
	if l := decode[model.ConnectionsResponse](t, rg.do(over, "GET", "/v1/me/connections", nil), 200); len(l.Available) != 1 || l.Available[0].Accepting {
		t.Fatalf("the 101st account is offered a place: %+v", l.Available)
	}
	if w := rg.do(over, "POST", goLiveStart, nil); w.Code != 409 || codeOf(w) != model.CodeConnectionLimit {
		t.Fatalf("the 101st start: %d %s", w.Code, w.Body)
	}
	if n := rowsOf(t, rg.pool, `SELECT count(*) FROM connection_states WHERE user_id=$1`, over); n != 0 {
		t.Fatalf("%d states stored for the refused start", n)
	}
	if w := rg.do(last, "POST", goLiveStart, nil); w.Code != 200 {
		t.Fatalf("the holder's repeat start: %d %s", w.Code, w.Body)
	}
}
