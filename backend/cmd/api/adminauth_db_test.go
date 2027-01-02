package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// adminDB is the real chain (CORS, limit, bearer check, audit, routes) on a migrated Postgres, with an
// operator who has a row, one who has none and one whose account was deleted.
type adminDB struct {
	t                      *testing.T
	pool                   *pgxpool.Pool
	st                     *store.Store
	jwks                   *jwksStub
	srv                    http.Handler
	op, op2, noRow, tombed uuid.UUID
	target                 model.User // an app user the routes can act on
	startedAt              time.Time
}

func newAdminDB(t *testing.T, origins ...string) *adminDB {
	t.Helper()
	return newAdminDBLog(t, quietHandler().log, origins...)
}

// newAdminDBLog is newAdminDB logging to log.
func newAdminDBLog(t *testing.T, log *slog.Logger, origins ...string) *adminDB {
	t.Helper()
	pool := testPool(t)
	st := store.New(pool)
	h := quietHandler()
	h.st, h.log, h.binding = st, log, fixedBinding(bindOK)
	d := &adminDB{t: t, pool: pool, st: st, jwks: newJWKSStub(t, false), op: uuid.New(), op2: uuid.New(), noRow: uuid.New(), tombed: uuid.New(),
		startedAt: time.Now().Add(-time.Second)}
	ctx := context.Background()
	for _, q := range []struct {
		sql string
		id  uuid.UUID
	}{
		{`INSERT INTO admin_accounts (user_id, note) VALUES ($1, 'operator')`, d.op},
		{`INSERT INTO admin_accounts (user_id, note) VALUES ($1, 'second operator')`, d.op2},
		{`INSERT INTO admin_accounts (user_id, note) VALUES ($1, 'deleted operator')`, d.tombed},
		{`INSERT INTO deleted_users (id) VALUES ($1)`, d.tombed},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.id); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if d.target, err = st.EnsureUser(ctx, store.Identity{ID: uuid.New()}); err != nil {
		t.Fatal(err)
	}
	// Instrument as in main: the request id and the matched route (the audit's action) come from it, and
	// it reads the client with the same ClientKeys as the admin limit (app.Deps.Clients).
	clients := httpx.NewClientKeys(1)
	d.srv = httpx.Instrument(h.log, clients, adminRoutes(h, adminOptions{Key: testAdminKey, Verifier: d.jwks.verifier(t), Origins: origins,
		Limiter: wide(), Clients: clients, Timeout: 5 * time.Second}))
	return d
}

func (d *adminDB) token(sub uuid.UUID, mod func(jwt.MapClaims)) string {
	c := adminClaims(sub)
	if mod != nil {
		mod(c)
	}
	return d.jwks.sign(d.t, c)
}

func TestAdminPutFlagRejectsDeletedUserIDs(t *testing.T) {
	d := newAdminDB(t)
	ctx := context.Background()
	const key = "test.allowlist"
	const path = "/v1/admin/flags/" + key
	before, _, err := d.st.PutFlag(ctx, model.FeatureFlag{Key: key, RolloutPct: 10, AllowUserIDs: []uuid.UUID{d.target.ID}})
	if err != nil {
		t.Fatal(err)
	}
	put := func(id uuid.UUID) answer {
		body := fmt.Sprintf(`{"enabled":true,"rollout_pct":25,"allow_user_ids":[%q,%q]}`, d.target.ID.String(), id.String())
		return do(d.srv, http.MethodPut, path, testAdminKey, body)
	}

	invalid := adminReq("invalid")
	a := put(d.tombed)
	var failure struct {
		Error string `json:"error"`
	}
	if a.status != http.StatusBadRequest || json.Unmarshal([]byte(a.body), &failure) != nil || !strings.Contains(failure.Error, d.tombed.String()) {
		t.Fatalf("PUT with deleted id %s: %d %s", d.tombed, a.status, a.body)
	}
	if got := adminReq("invalid") - invalid; got != 1 {
		t.Errorf("invalid admin requests increased by %v, want 1", got)
	}
	all, err := d.st.Flags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(f model.FeatureFlag) bool { return f.Key == key })
	if i < 0 {
		t.Fatalf("flag %s missing after rejected PUT", key)
	}
	after := all[i]
	if after.Enabled != before.Enabled || after.RolloutPct != before.RolloutPct ||
		!slices.Equal(after.AllowUserIDs, before.AllowUserIDs) || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("flag changed after rejected PUT: before %+v, after %+v", before, after)
	}

	neverSeen := uuid.New()
	a = put(neverSeen)
	var updated model.FeatureFlag
	if a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &updated) != nil ||
		!slices.Equal(updated.AllowUserIDs, []uuid.UUID{d.target.ID, neverSeen}) {
		t.Fatalf("PUT with never-seen id %s: %d %s", neverSeen, a.status, a.body)
	}
}

// audit lists the audit rows since the test began.
func (d *adminDB) audit() []model.AuditRecord {
	d.t.Helper()
	rows, err := d.st.AuditSince(context.Background(), d.startedAt, 1000)
	if err != nil {
		d.t.Fatal(err)
	}
	return rows
}

type adminRouteCall struct {
	method, path, body string
	keyOnly            bool
}

// calls is every route of adminRoutes with a request that reaches its handler, and its class (design §4.3).
func (d *adminDB) calls() []adminRouteCall {
	u8 := d.target.ID.String()[:8]
	return []adminRouteCall{
		{"GET", "/v1/admin/flags", "", false},
		{"GET", "/v1/admin/evaluation/metrics", "", true},
		{"PUT", "/v1/admin/flags/zz.matrix", `{"enabled": false, "rollout_pct": 0}`, true},
		{"DELETE", "/v1/admin/flags/zz.matrix", "", true},
		{"GET", "/v1/admin/plus/sandbox-testers", "", false},
		{"PUT", "/v1/admin/plus/sandbox-testers/" + d.target.ID.String(), `{"reason":"review fixture"}`, true},
		{"DELETE", "/v1/admin/plus/sandbox-testers/" + d.target.ID.String(), "", true},
		{"POST", "/v1/admin/invites", `{"note": "matrix"}`, false},
		{"GET", "/v1/admin/invites", "", false},
		{"DELETE", "/v1/admin/invites/RYFT-2222-2222", "", false},
		{"GET", "/v1/admin/feedback", "", false},
		{"POST", "/v1/admin/feedback/1/resolve", "", false},
		{"GET", "/v1/admin/users", "", false},
		{"GET", "/v1/admin/users/" + u8, "", true},
		{"POST", "/v1/admin/users/" + u8 + "/access", "", false},
		{"DELETE", "/v1/admin/users/" + u8 + "/access", "", false},
		{"POST", "/v1/admin/users/" + u8 + "/block", `{"reason":"matrix"}`, false},
		{"DELETE", "/v1/admin/users/" + u8 + "/block", `{"reason":"matrix"}`, false},
		{"GET", "/v1/admin/maintenance", "", false},
		{"POST", "/v1/admin/maintenance/push", `{"reason":"matrix"}`, false},
		{"DELETE", "/v1/admin/maintenance/push", `{"reason":"matrix"}`, false},
		{"POST", "/v1/admin/users/ffffffff/merge-into/fffffffe", "", true},
		{"POST", "/v1/admin/users/" + u8 + "/resync-hint", "", true},
		{"DELETE", "/v1/admin/users/" + u8 + "/health-data", "", true}, // a short id is 404: the route takes the whole id
		{"POST", "/v1/admin/users/" + u8 + "/garmin/backfill", `{"type":"sleep","from":"2026-01-01","to":"2026-01-02"}`, true},
		{"GET", "/v1/admin/users/" + u8 + "/plus", "", true},
		{"GET", "/v1/admin/users/" + u8 + "/nutrition-recognition", "", true},
		{"POST", "/v1/admin/users/" + u8 + "/plus", `{"until":"invalid","reason":"support"}`, false},
		{"POST", "/v1/admin/users/" + u8 + "/plus/revoke", `{"reason":"support"}`, false},
		{"POST", "/v1/admin/users/" + u8 + "/plus/purchases/1/unbind", "", true},
		{"POST", "/v1/admin/users/" + u8 + "/plus/link", `{"order_id":"MQ00000001"}`, true},
		{"GET", "/v1/admin/nutrition/recognition/corrections", "", true},
		{"GET", "/v1/admin/audit", "", false},
	}
}

// Every route is in exactly one class, and the classification is the design's table (§4.3): the page may
// reach what it needs and nothing destructive. Adding a route without saying who may call it fails here.
func TestAdminRoutesAreClassified(t *testing.T) {
	want := map[string]bool{ // pattern -> key-only
		"GET /v1/admin/evaluation/metrics": true,
		"GET /v1/admin/flags":              false, "PUT /v1/admin/flags/{key}": true, "DELETE /v1/admin/flags/{key}": true,
		"GET /v1/admin/plus/sandbox-testers":              false,
		"PUT /v1/admin/plus/sandbox-testers/{user_id}":    true,
		"DELETE /v1/admin/plus/sandbox-testers/{user_id}": true,
		"POST /v1/admin/invites":                          false, "GET /v1/admin/invites": false, "DELETE /v1/admin/invites/{code}": false,
		"GET /v1/admin/feedback": false, "POST /v1/admin/feedback/{id}/resolve": false,
		"GET /v1/admin/users": false, "GET /v1/admin/users/{id}": true,
		"POST /v1/admin/users/{id}/access": false, "DELETE /v1/admin/users/{id}/access": false,
		// D469: the launch controls, reached like …/access (the key or an MFA token).
		"POST /v1/admin/users/{id}/block": false, "DELETE /v1/admin/users/{id}/block": false,
		"GET /v1/admin/maintenance": false, "POST /v1/admin/maintenance/{scope}": false, "DELETE /v1/admin/maintenance/{scope}": false,
		"POST /v1/admin/users/{id}/merge-into/{to}": true, "POST /v1/admin/users/{id}/resync-hint": true,
		// The owner's Garmin re-delivery: it calls the provider with the account's token, so the key alone.
		"POST /v1/admin/users/{id}/garmin/backfill":                                 true,
		"GET /v1/admin/audit":                                                       false,
		"GET /v1/admin/users/{id}/plus":                                             true,
		"GET /v1/admin/users/{id}/nutrition-recognition":                            true,
		"GET /v1/admin/nutrition/recognition/corrections":                           true,
		"POST /v1/admin/users/{id}/plus":                                            false,
		"POST /v1/admin/users/{id}/plus/revoke":                                     false,
		"POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind": true,
		"POST /v1/admin/users/{id}/plus/link":                                       true,
		"DELETE /v1/admin/users/{id}/health-data":                                   true,
	}
	got := map[string]bool{}
	for _, r := range (admin{}).routes() {
		if _, dup := got[r.pattern]; dup {
			t.Errorf("%s is registered twice", r.pattern)
		}
		got[r.pattern] = !r.tokenOK
	}
	for p, k := range got {
		if w, ok := want[p]; !ok {
			t.Errorf("%s is a new admin route: add it to this table with its class (key-only or token), and to docs/API.md → Admin routes", p)
		} else if w != k {
			t.Errorf("%s: key-only %v, the design says %v", p, k, w)
		}
	}
	for p := range want {
		if _, ok := got[p]; !ok {
			t.Errorf("%s is gone", p)
		}
	}
}

// T1.3: every admin route × every kind of bearer → the expected status, the key-only routes with a token
// → 403 (no code) and an audit row naming the user, the key still works everywhere.
func TestAdminRouteMatrix(t *testing.T) {
	d := newAdminDB(t)
	calls := d.calls()
	if len(calls) != len((admin{}).routes()) {
		t.Fatalf("the matrix has %d calls for %d routes", len(calls), len((admin{}).routes()))
	}
	covered := make(map[string]bool)
	for _, c := range calls { // every route of the table is called
		found := false
		for _, r := range (admin{}).routes() {
			p := r.pattern
			if strings.HasPrefix(p, c.method+" ") && sameShape(strings.TrimPrefix(p, c.method+" "), c.path) && !r.tokenOK == c.keyOnly {
				if covered[p] {
					t.Fatalf("duplicate admin matrix case: %s", p)
				}
				covered[p], found = true, true
			}
		}
		if !found {
			t.Errorf("%s %s does not match a route of the table with its class", c.method, c.path)
		}
	}

	bearers := []struct {
		name   string
		bearer string
		// want says the outcome for a token route and for a key-only route.
		tokenRoute, keyRoute string
	}{
		{"no bearer", "", "401", "401"},
		{"garbage", "garbage", "401", "401"},
		{"an app user's token", d.jwks.sign(t, appClaims(uuid.New())), "401", "401"},
		{"an app user's token with a top-level admin role", d.jwks.sign(t, func() jwt.MapClaims { c := appClaims(uuid.New()); c["role"] = "admin"; return c }()), "401", "401"},
		{"role in user_metadata only", d.jwks.sign(t, func() jwt.MapClaims {
			c := adminClaims(d.op)
			c["app_metadata"] = map[string]any{}
			c["user_metadata"] = map[string]any{"role": "admin"}
			return c
		}()), "401", "401"},
		{"an operator claim without a row", d.token(d.noRow, nil), "401", "401"},
		{"a deleted operator (row and tombstone)", d.token(d.tombed, nil), "401", "401"},
		{"an operator, aal1", d.token(d.op, func(c jwt.MapClaims) { c["aal"] = "aal1"; delete(c, "amr") }), "mfa", "mfa"},
		{"an operator, TOTP 13 h old", d.token(d.op, func(c jwt.MapClaims) {
			c["amr"] = []map[string]any{{"method": "totp", "timestamp": time.Now().Add(-13 * time.Hour).Unix()}}
		}), "mfa", "mfa"},
		{"an operator, aal2 and fresh", d.token(d.op, nil), "handler", "key-only"},
		{"the key", testAdminKey, "handler", "handler"},
	}
	for _, b := range bearers {
		for _, c := range calls {
			a := do(d.srv, c.method, c.path, b.bearer, c.body)
			want := b.tokenRoute
			if c.keyOnly {
				want = b.keyRoute
			}
			ctx := b.name + ": " + c.method + " " + c.path
			switch want {
			case "401":
				if a.status != 401 || a.code() != "" || a.header.Get("WWW-Authenticate") != `Bearer realm="ryft-admin"` {
					t.Errorf("%s: %d %s", ctx, a.status, a.body)
				}
			case "mfa":
				if a.status != 403 || a.code() != model.CodeMFARequired {
					t.Errorf("%s: %d %s", ctx, a.status, a.body)
				}
			case "key-only":
				if a.status != 403 || a.code() != "" || !strings.Contains(a.body, "this route needs the admin key") {
					t.Errorf("%s: %d %s", ctx, a.status, a.body)
				}
			case "handler":
				if a.status == 401 || a.status == 403 || a.status == 503 || a.status == 500 {
					t.Errorf("%s: %d %s, want the handler's own answer", ctx, a.status, a.body)
				}
			}
		}
	}
}

// sameShape reports whether path is an instance of the ServeMux pattern ({x} matches one segment).
func sameShape(pattern, path string) bool {
	ps, as := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(ps) != len(as) {
		return false
	}
	for i := range ps {
		wildcard := strings.HasPrefix(ps[i], "{") && strings.HasSuffix(ps[i], "}")
		if !wildcard && ps[i] != as[i] {
			return false
		}
	}
	return true
}

// The audit names who acted (D157): the user id for a token, the fingerprint for the key; a refused
// key-only attempt is recorded, a refused bearer is not.
func TestAdminAuditNamesTheActor(t *testing.T) {
	d := newAdminDB(t)
	tok := d.token(d.op, nil)
	reqs := []struct {
		method, path, bearer string
		want                 int
	}{
		{"GET", "/v1/admin/users", tok, 200},
		{"PUT", "/v1/admin/flags/zz.nope", tok, 403},
		{"POST", "/v1/admin/users/" + d.target.ID.String()[:8] + "/resync-hint", tok, 403},
		{"GET", "/v1/admin/flags", testAdminKey, 200},
		{"GET", "/v1/admin/flags", "garbage", 401},
		{"GET", "/v1/admin/users", d.token(d.noRow, nil), 401},
	}
	for _, r := range reqs {
		if a := do(d.srv, r.method, r.path, r.bearer, `{"enabled": true, "rollout_pct": 0}`); a.status != r.want {
			t.Fatalf("%s %s: %d %s, want %d", r.method, r.path, a.status, a.body, r.want)
		}
	}
	rows := d.audit()
	if len(rows) != 4 {
		t.Fatalf("four authorized calls, four rows (the 401s are not audited): %+v", rows)
	}
	// Newest first.
	type row struct {
		kind, id, action string
		status           int
	}
	var got []row
	for _, r := range rows {
		id := ""
		if r.Actor.ID != nil {
			id = *r.Actor.ID
		}
		got = append(got, row{r.Actor.Kind, id, r.Action, r.Status})
		if r.RequestID == "" {
			t.Errorf("an audit row carries the request id: %+v", r)
		}
	}
	slices.Reverse(got)
	want := []row{
		{"user", d.op.String(), "GET /v1/admin/users", 200},
		{"user", d.op.String(), "PUT /v1/admin/flags/{key}", 403},
		{"user", d.op.String(), "POST /v1/admin/users/{id}/resync-hint", 403},
		{"key", keyFingerprint(testAdminKey), "GET /v1/admin/flags", 200},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("audit rows (oldest first):\n%+v\nwant\n%+v", got, want)
	}
	for _, r := range rows {
		if (r.Actor.Kind == "user") != (r.KeyFingerprint == "") {
			t.Errorf("key_fingerprint is empty exactly for user actors: %+v", r)
		}
	}

	// And GET /v1/admin/audit shows the same, as the contract documents (API.md → The actor).
	a := do(d.srv, "GET", "/v1/admin/audit?since="+d.startedAt.UTC().Format(time.RFC3339), tok, "")
	var list []model.AuditRecord
	if a.status != 200 || json.Unmarshal([]byte(a.body), &list) != nil || len(list) < 4 {
		t.Fatalf("audit: %d %s", a.status, a.body)
	}
	if !strings.Contains(a.body, `"actor":{"kind":"user","id":"`+d.op.String()+`"}`) || !strings.Contains(a.body, `"actor":{"kind":"key","id":"`+keyFingerprint(testAdminKey)+`"}`) {
		t.Errorf("the audit answer does not carry the actors: %s", a.body)
	}
}

// A token that passes through the chain is a working admin: the page's calls succeed (design §7.4).
func TestAdminTokenReachesThePageRoutes(t *testing.T) {
	d := newAdminDB(t)
	tok := d.token(d.op, nil)
	inv := do(d.srv, "POST", "/v1/admin/invites", tok, `{"note": "from the page", "max_uses": 1}`)
	var created model.BetaInvite
	if inv.status != 201 || json.Unmarshal([]byte(inv.body), &created) != nil || created.Code == "" {
		t.Fatalf("create invite: %d %s", inv.status, inv.body)
	}
	if a := do(d.srv, "GET", "/v1/admin/invites", tok, ""); a.status != 200 || !strings.Contains(a.body, created.Code) {
		t.Fatalf("list invites: %d %s", a.status, a.body)
	}
	if a := do(d.srv, "POST", "/v1/admin/users/"+d.target.ID.String()[:8]+"/access", tok, ""); a.status != 204 {
		t.Fatalf("grant: %d %s", a.status, a.body)
	}
	if a := do(d.srv, "GET", "/v1/admin/flags", tok, ""); a.status != 200 {
		t.Fatalf("flags: %d %s", a.status, a.body)
	}
	if a := do(d.srv, "DELETE", "/v1/admin/invites/"+created.Code, tok, ""); a.status != 204 {
		t.Fatalf("delete invite: %d %s", a.status, a.body)
	}
	// Deleting the row ends the session on the next call; the key is unaffected.
	if _, err := d.pool.Exec(context.Background(), `DELETE FROM admin_accounts WHERE user_id = $1`, d.op); err != nil {
		t.Fatal(err)
	}
	if a := do(d.srv, "GET", "/v1/admin/flags", tok, ""); a.status != 401 {
		t.Fatalf("after the row is deleted: %d %s", a.status, a.body)
	}
	if a := do(d.srv, "GET", "/v1/admin/flags", testAdminKey, ""); a.status != 200 {
		t.Fatalf("the key: %d", a.status)
	}
}
