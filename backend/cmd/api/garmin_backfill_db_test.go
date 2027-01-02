package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/connect/providertest"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/sealed"
	"github.com/timkrebs/ryft/internal/store"
)

// bfPG is the route through the admin chain on a migrated database (skips without RYFT_TEST_POSTGRES_URL): a
// connected account with a consent naming the provider, a live token and the flag on.
type bfPG struct {
	t        *testing.T
	pool     *pgxpool.Pool
	prov     *bfProvider
	srvURL   string
	chain    http.Handler
	user     uuid.UUID
	path     string
	from, to string
}

func newBFPG(t *testing.T) *bfPG { return newBFPGWith(t, nil) }

// newBFPGWith is newBFPG with the backfill config that load gives for the fake provider's URL (nil: a usable one); the
// provider's endpoints come from it as connectRegistry makes them.
func newBFPGWith(t *testing.T, load func(srvURL string) config.GarminBackfill) *bfPG {
	t.Helper()
	pool := testPool(t)
	ctx := t.Context()
	st := store.New(pool)
	prov := &bfProvider{status: http.StatusAccepted}
	srv := providertest.Server(t, prov)
	gb := config.GarminBackfill{Limits: true, MaxDays: 3, MaxAgeDays: 111, Spacing: 33 * time.Second, // invented limits
		Templates: map[string]config.BackfillTemplate{connect.KindSleep: {Method: http.MethodPost, URL: srv.URL + "/redeliver?a={start}&b={end}"}}}
	if load != nil {
		gb = load(srv.URL)
	}
	endpoints := map[string]garmin.BackfillEndpoint{}
	for kind, tm := range gb.Templates {
		endpoints[kind] = garmin.BackfillEndpoint{Method: tm.Method, URL: tm.URL}
	}
	p := garmin.New(garmin.Config{Client: srv.Client(), Backfill: endpoints})
	reg, err := connect.NewRegistry(p)
	if err != nil {
		t.Fatal(err)
	}
	key, err := sealed.ParseKey(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	h := quietHandler()
	h.st = st
	cfg := config.Connect{Providers: []string{"garmin"}, GarminPreview: true, Caps: map[string]int{"garmin": 1}, GarminBackfill: gb}
	h.conn = newConnectAPI(st, reg, cfg, key, config.Beta{PrivacyPolicyVersion: bfPolicy}, nil, h.log)

	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, bfPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagConnectGarmin, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	enc, err := h.conn.seal(bfToken, adAccess("garmin", user))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id,provider,provider_user_id,status,permissions,policy_version,connected_at)
		VALUES ($1,'garmin',$2,'connected','{HEALTH_EXPORT}',$3,now()-interval '30 days')`, user, "puid-"+user.String()[:8], bfPolicy); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connection_tokens (user_id,provider,access_enc,access_expires_at,refresh_due_at)
		VALUES ($1,'garmin',$2,now()+interval '6 hours',now()+interval '3 days')`, user, enc); err != nil {
		t.Fatal(err)
	}
	clients := httpx.NewClientKeys(1)
	today := time.Now().UTC()
	return &bfPG{t: t, pool: pool, prov: prov, srvURL: srv.URL, user: user,
		chain: httpx.Instrument(h.log, clients, adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Clients: clients, Timeout: 15 * time.Second})),
		path:  "/v1/admin/users/" + user.String()[:8] + "/garmin/backfill",
		from:  today.AddDate(0, 0, -10).Format(time.DateOnly), to: today.AddDate(0, 0, -8).Format(time.DateOnly)}
}

func (g *bfPG) ask(extra string) model.GarminBackfillAnswer {
	a := do(g.chain, http.MethodPost, g.path, testAdminKey, `{"type":"sleep","from":"`+g.from+`","to":"`+g.to+`"`+extra+`}`)
	var out model.GarminBackfillAnswer
	if a.status != 200 || json.Unmarshal([]byte(a.body), &out) != nil {
		g.t.Errorf("%d %s", a.status, a.body)
	}
	return out
}

func (g *bfPG) exec(sql string) {
	g.t.Helper()
	if _, err := g.pool.Exec(g.t.Context(), sql, g.user); err != nil {
		g.t.Fatal(err)
	}
}

type bfAuditRow struct{ requestID, details string }

func (g *bfPG) auditRows() []bfAuditRow {
	g.t.Helper()
	rows, err := g.pool.Query(g.t.Context(), `SELECT COALESCE(request_id,''), details::text FROM admin_audit WHERE target_user=$1 ORDER BY id`, g.user)
	if err != nil {
		g.t.Fatal(err)
	}
	defer rows.Close()
	var out []bfAuditRow
	for rows.Next() {
		var r bfAuditRow
		if err := rows.Scan(&r.requestID, &r.details); err != nil {
			g.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// The key reaches the route; the store's reads (link, token row, consent naming the provider); the claim row before
// the call and the answer's row after it, one request id; Δ2 from admin_audit: inside the spacing too_soon, an
// overlapping one after it already_requested, with repeat accepted, and a lost answer row (the claim alone) still
// refuses. The audit rows hold the days, the type and the state, never a token or anything of the provider's.
func TestGarminBackfillThroughTheAdminChainOnPostgres(t *testing.T) {
	g := newBFPG(t)
	if a := g.ask(""); a.State != model.BackfillReady || g.prov.calls() != 0 {
		t.Fatalf("dry run: %s", a.State)
	}
	if a := g.ask(`,"dry_run":false`); a.State != model.BackfillAccepted || g.prov.calls() != 1 {
		t.Fatalf("request: %s", a.State)
	}
	rows := g.auditRows()
	if len(rows) != 3 || !strings.Contains(rows[1].details, `"state": "requested"`) || !strings.Contains(rows[2].details, `"state": "accepted"`) ||
		rows[1].requestID == "" || rows[1].requestID != rows[2].requestID || !strings.Contains(rows[2].details, `"from": "`+g.from+`"`) {
		t.Fatalf("claim and answer rows: %v", rows)
	}
	// The answer's row lost (as a failed final write leaves it): the claim alone keeps the guard.
	g.exec(`DELETE FROM admin_audit WHERE target_user=$1 AND details->>'state'='accepted'`)
	if a := g.ask(`,"dry_run":false`); a.State != model.BackfillTooSoon || a.RetryAfterSeconds == nil || g.prov.calls() != 1 {
		t.Fatalf("inside the spacing: %s", a.State)
	}
	g.exec(`UPDATE admin_audit SET at = at - interval '2 minutes' WHERE target_user=$1`)
	if a := g.ask(`,"dry_run":false`); a.State != model.BackfillAlreadyRequested || a.EarlierRequests == nil || *a.EarlierRequests != 1 || g.prov.calls() != 1 {
		t.Fatalf("overlap with the claim alone: %s", a.State)
	}
	if a := g.ask(`,"dry_run":false,"repeat":true`); a.State != model.BackfillAccepted || g.prov.calls() != 2 {
		t.Fatalf("repeat: %s", a.State)
	}
	rows = g.auditRows() // ready, requested (answer lost), too_soon, already_requested, requested, accepted
	if len(rows) != 6 || !strings.Contains(rows[4].details, `"state": "requested"`) || !strings.Contains(rows[5].details, `"state": "accepted"`) ||
		strings.Contains(rows[2].details, `"requested"`) || strings.Contains(rows[3].details, `"requested"`) {
		t.Fatalf("audit rows: %v", rows)
	}
	var all strings.Builder
	for _, r := range rows {
		all.WriteString(r.details + "\n")
	}
	for _, secret := range []string{bfToken, g.srvURL, "redeliver", "provider body text"} {
		if strings.Contains(all.String(), secret) {
			t.Fatalf("the audit holds %q", secret)
		}
	}
	// The removed link refuses, with no call and no change to the connection.
	g.exec(`DELETE FROM connections WHERE user_id=$1`)
	g.exec(`UPDATE admin_audit SET at = at - interval '2 minutes' WHERE target_user=$1`)
	if a := g.ask(`,"dry_run":false,"repeat":true`); a.State != model.BackfillNotConnected || g.prov.calls() != 2 {
		t.Fatalf("removed link: %s", a.State)
	}
}

// R4: two requests at once for one account are serialised by the account's lock; the first claims and calls (slowly),
// the second sees the claim and is too_soon. Exactly one provider call.
func TestGarminBackfillConcurrentRequestsCallOnceOnPostgres(t *testing.T) {
	g := newBFPG(t)
	g.prov.onRequest = func() { time.Sleep(300 * time.Millisecond) }
	var wg sync.WaitGroup
	states := make([]string, 2)
	for i := range states {
		wg.Go(func() { states[i] = g.ask(`,"dry_run":false`).State })
	}
	wg.Wait()
	accepted, tooSoon := 0, 0
	for _, s := range states {
		switch s {
		case model.BackfillAccepted:
			accepted++
		case model.BackfillTooSoon:
			tooSoon++
		}
	}
	if g.prov.calls() != 1 || accepted != 1 || tooSoon != 1 {
		t.Fatalf("calls %d, states %v", g.prov.calls(), states)
	}
}
