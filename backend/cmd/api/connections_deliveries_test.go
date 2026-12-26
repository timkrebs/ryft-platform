package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// GET /v1/me/connections → connections[].deliveries (D468 step 3b) through the api's mux, on a fake store: the store's
// state per provider, unknown on a failed read with the list still 200, known and empty for a revoked connection and
// one without deliveries, nothing read for another account or an account without connections.

type deliveriesStore struct {
	connectStore
	rows   map[uuid.UUID][]store.ConnectionRow
	state  map[uuid.UUID]map[string]*model.ConnectionDeliveries
	err    error
	reads  []uuid.UUID
	hang   bool               // Deliveries waits for its context
	cancel context.CancelFunc // with hang: called first (the client hangs up)
}

func (s *deliveriesStore) ConnectPreviewAccount(context.Context, uuid.UUID) (bool, error) {
	return false, nil
}
func (s *deliveriesStore) Flags(context.Context) ([]model.FeatureFlag, error) { return nil, nil }
func (s *deliveriesStore) Accepting(context.Context, uuid.UUID, string, int) (bool, error) {
	return true, nil
}
func (s *deliveriesStore) Connections(_ context.Context, u uuid.UUID) ([]store.ConnectionRow, error) {
	return s.rows[u], nil
}
func (s *deliveriesStore) Deliveries(ctx context.Context, u uuid.UUID) (map[string]*model.ConnectionDeliveries, error) {
	s.reads = append(s.reads, u)
	if s.hang {
		if s.cancel != nil {
			s.cancel()
		}
		<-ctx.Done()
		return nil, fmt.Errorf("read: %w", ctx.Err())
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.state[u], nil
}

func newDeliveriesRig(t *testing.T, st *deliveriesStore) (*connRig, *connectAPI) {
	t.Helper()
	rg := &connRig{t: t, logs: &lockedBuffer{}}
	log := logx.NewWriter(rg.logs, "api", slog.LevelDebug)
	reg, err := connect.NewRegistry(fake.New("x"))
	if err != nil {
		t.Fatal(err)
	}
	beta := config.Beta{Gate: config.ModeOff, Consent: config.ModeOff, PrivacyPolicyVersion: connPolicy}
	c := newConnectAPI(st, reg, config.Connect{Fake: true, Providers: []string{"fake"}, Caps: map[string]int{"fake": 5}}, nil, beta, nil, log)
	h := &handler{conn: c, log: log, beta: beta}
	mux := newMux(h, muxOptions{log: log, verifier: tokenVerifier{}, ready: func(context.Context) error { return nil }, tick: http.NotFoundHandler(),
		gate: beta.Gate, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey, clients: httpx.NewClientKeys(1),
		loadUser: func(_ context.Context, p auth.Principal) (model.User, error) { return model.User{ID: p.UserID}, nil }})
	rg.srv = httpx.Instrument(log, nil, mux)
	return rg, c
}

func stamp(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// rawConnections is the list's connections as raw JSON objects, to check keys and nulls as the app sees them.
func rawConnections(t *testing.T, body []byte) []map[string]json.RawMessage {
	t.Helper()
	var out struct {
		Connections []map[string]json.RawMessage `json:"connections"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out.Connections
}

func TestConnectionsListDeliveries(t *testing.T) {
	u, other := uuid.New(), uuid.New()
	connected := stamp(t, "2026-12-20T07:10:00Z")
	applied := &model.ConnectionDeliveries{State: model.DeliveriesKnown, LastAppliedAt: ptr(stamp(t, "2026-12-26T05:02:14Z")),
		Kinds: []model.DeliveryKindState{
			{Kind: "hrv", State: model.DeliveryApplied, At: stamp(t, "2026-12-26T05:02:09Z")},
			{Kind: "sleep", State: model.DeliveryApplied, At: stamp(t, "2026-12-26T05:02:11Z")},
		}}
	st := &deliveriesStore{
		rows: map[uuid.UUID][]store.ConnectionRow{
			u: {
				{Provider: "fake", Status: model.ConnectionConnected, ConnectedAt: connected, Permissions: []string{}},
				{Provider: "garmin", Status: model.ConnectionNeedsReauth, ConnectedAt: connected, Permissions: []string{}},
				{Provider: "polar", Status: model.ConnectionRevoked, ConnectedAt: connected, Permissions: []string{}},
			},
			other: {{Provider: "fake", Status: model.ConnectionConnected, ConnectedAt: connected, Permissions: []string{}}},
		},
		state: map[uuid.UUID]map[string]*model.ConnectionDeliveries{
			// garmin is not served in this rig: its provides is [], so its stored kinds are not listed.
			u: {"fake": applied, "garmin": {State: model.DeliveriesKnown,
				Kinds: []model.DeliveryKindState{{Kind: "sleep", State: model.DeliveryHeld, At: connected}}}, "polar": {State: model.DeliveriesKnown, LastAppliedAt: ptr(connected),
				Kinds: []model.DeliveryKindState{{Kind: "sleep", State: model.DeliveryFailed, At: connected}}}},
			other: {"fake": {State: model.DeliveriesKnown, Kinds: []model.DeliveryKindState{{Kind: "sleep", State: model.DeliveryHeld, At: connected}}}},
		},
	}
	rg, _ := newDeliveriesRig(t, st)

	t.Run("known per provider; revoked and without deliveries known and empty", func(t *testing.T) {
		st.reads = nil
		known := testutil.ToFloat64(metrics.ConnectDeliveriesReads.WithLabelValues(model.DeliveriesKnown))
		w := rg.do(u, http.MethodGet, "/v1/me/connections", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		got := rawConnections(t, w.Body.Bytes())
		want := map[string]string{
			"fake":   `{"state":"known","kinds":[{"kind":"hrv","state":"applied","at":"2026-12-26T05:02:09Z"},{"kind":"sleep","state":"applied","at":"2026-12-26T05:02:11Z"}],"last_applied_at":"2026-12-26T05:02:14Z"}`,
			"garmin": `{"state":"known","kinds":[],"last_applied_at":null}`,
			"polar":  `{"state":"known","kinds":[],"last_applied_at":null}`,
		}
		if len(got) != len(want) {
			t.Fatalf("connections: %s", w.Body)
		}
		for _, c := range got {
			var p string
			_ = json.Unmarshal(c["provider"], &p)
			if string(c["deliveries"]) != want[p] {
				t.Errorf("%s deliveries:\n got %s\nwant %s", p, c["deliveries"], want[p])
			}
		}
		if len(st.reads) != 1 || st.reads[0] != u {
			t.Fatalf("deliveries read for %v, want one read for the caller", st.reads)
		}
		if testutil.ToFloat64(metrics.ConnectDeliveriesReads.WithLabelValues(model.DeliveriesKnown)) != known+1 {
			t.Error("known read not counted")
		}
	})

	t.Run("another account sees its own only", func(t *testing.T) {
		st.reads = nil
		got := decode[model.ConnectionsResponse](t, rg.do(other, http.MethodGet, "/v1/me/connections", nil), http.StatusOK)
		if len(got.Connections) != 1 || got.Connections[0].Deliveries == nil || len(got.Connections[0].Deliveries.Kinds) != 1 ||
			got.Connections[0].Deliveries.Kinds[0].State != model.DeliveryHeld || len(st.reads) != 1 || st.reads[0] != other {
			t.Fatalf("other account: %+v, reads %v", got.Connections, st.reads)
		}
	})

	t.Run("no connections reads nothing", func(t *testing.T) {
		st.reads = nil
		got := decode[model.ConnectionsResponse](t, rg.do(uuid.New(), http.MethodGet, "/v1/me/connections", nil), http.StatusOK)
		if len(got.Connections) != 0 || len(st.reads) != 0 {
			t.Fatalf("connections %+v, reads %v", got.Connections, st.reads)
		}
	})

	t.Run("a failed read is unknown, the list still 200, the log names the class only", func(t *testing.T) {
		sentinel := "sentinel-" + uuid.NewString()
		st.err = fmt.Errorf("read: %w", &pgconn.PgError{Code: "57014", Message: sentinel, Detail: sentinel})
		defer func() { st.err = nil }()
		unknown := testutil.ToFloat64(metrics.ConnectDeliveriesReads.WithLabelValues(model.DeliveriesUnknown))
		w := rg.do(u, http.MethodGet, "/v1/me/connections", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		got := rawConnections(t, w.Body.Bytes())
		if len(got) != 3 {
			t.Fatalf("connections: %s", w.Body)
		}
		for _, c := range got {
			var p string
			_ = json.Unmarshal(c["provider"], &p)
			want := `{"state":"unknown","kinds":[],"last_applied_at":null}`
			if p == "polar" { // revoked: known and empty, whatever the read did
				want = `{"state":"known","kinds":[],"last_applied_at":null}`
			}
			if string(c["deliveries"]) != want {
				t.Errorf("%s deliveries after a failed read: %s", p, c["deliveries"])
			}
		}
		if testutil.ToFloat64(metrics.ConnectDeliveriesReads.WithLabelValues(model.DeliveriesUnknown)) != unknown+1 {
			t.Error("unknown read not counted")
		}
		logs := rg.logs.String()
		if strings.Contains(logs, sentinel) || strings.Contains(w.Body.String(), sentinel) {
			t.Fatalf("the error's text reached the log or the body:\n%s", logs)
		}
		// The line adds the operation and the class; the rest are logx's request fields every line of a request has.
		var line map[string]any
		for _, l := range strings.Split(strings.TrimSpace(logs), "\n") {
			if strings.Contains(l, `"msg":"connect deliveries read failed"`) {
				if err := json.Unmarshal([]byte(l), &line); err != nil {
					t.Fatal(err)
				}
			}
		}
		if line == nil || line["op"] != "connect_deliveries_read" || line["sqlstate"] != "57014" {
			t.Fatalf("no class line: %s", logs)
		}
		for key := range line {
			switch key {
			case "time", "level", "msg", "service", "op", "sqlstate", "request_id", "user_id", "route":
			default:
				t.Errorf("log attribute %q: %v", key, line)
			}
		}
	})
}

// A read slower than deliveriesTimeout answers unknown (counted, WARN class timeout); a client that hung up is
// neither counted nor logged.
func TestDeliveriesReadTimeoutAndHangUp(t *testing.T) {
	u := uuid.New()
	st := &deliveriesStore{hang: true, rows: map[uuid.UUID][]store.ConnectionRow{
		u: {{Provider: "fake", Status: model.ConnectionConnected, ConnectedAt: time.Now(), Permissions: []string{}}}}}
	rg, _ := newDeliveriesRig(t, st)
	prev := deliveriesTimeout
	deliveriesTimeout = 20 * time.Millisecond
	t.Cleanup(func() { deliveriesTimeout = prev })
	unknown := func() float64 {
		return testutil.ToFloat64(metrics.ConnectDeliveriesReads.WithLabelValues(model.DeliveriesUnknown))
	}

	before := unknown()
	w := rg.do(u, http.MethodGet, "/v1/me/connections", nil)
	got := rawConnections(t, w.Body.Bytes())
	if w.Code != http.StatusOK || len(got) != 1 || string(got[0]["deliveries"]) != `{"state":"unknown","kinds":[],"last_applied_at":null}` {
		t.Fatalf("timeout: %d %s", w.Code, w.Body)
	}
	if unknown() != before+1 || !strings.Contains(rg.logs.String(), `"class":"timeout"`) {
		t.Fatalf("timeout not counted or logged: %s", rg.logs)
	}

	before, lines := unknown(), strings.Count(rg.logs.String(), "connect deliveries read failed")
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodGet, "/v1/me/connections", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+u.String())
	st.cancel = cancel // the client hangs up during the read
	rg.srv.ServeHTTP(httptest.NewRecorder(), r)
	if len(st.reads) != 2 {
		t.Fatalf("the hang-up request did not reach the read: %v", st.reads)
	}
	if unknown() != before || strings.Count(rg.logs.String(), "connect deliveries read failed") != lines {
		t.Fatalf("a hang-up was counted or logged: %s", rg.logs)
	}
}

// The confirm's answer is toModel's: no deliveries key (the app reads the list).
func TestConfirmAnswerOmitsDeliveries(t *testing.T) {
	_, c := newDeliveriesRig(t, &deliveriesStore{})
	m := c.toModel(store.ConnectionRow{Provider: "fake", Status: model.ConnectionConnected, ConnectedAt: time.Now()})
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if m.Deliveries != nil || strings.Contains(string(raw), "deliveries") {
		t.Fatalf("confirm's Connection carries deliveries: %s", raw)
	}
}

func TestDeliveriesOf(t *testing.T) {
	some := &model.ConnectionDeliveries{State: model.DeliveriesKnown, Kinds: []model.DeliveryKindState{
		{Kind: "hrv", State: model.DeliveryFailed}, {Kind: "sleep", State: model.DeliveryApplied}}}
	all := map[string]*model.ConnectionDeliveries{"fake": some}
	both, sleep := []string{"hrv", "sleep"}, []string{"sleep"}
	for _, tt := range []struct {
		name     string
		all      map[string]*model.ConnectionDeliveries
		row      store.ConnectionRow
		provides []string
		state    string
		kinds    []string
	}{
		{"connected with deliveries", all, store.ConnectionRow{Provider: "fake", Status: model.ConnectionConnected}, both, model.DeliveriesKnown, both},
		{"needs_reauth with deliveries", all, store.ConnectionRow{Provider: "fake", Status: model.ConnectionNeedsReauth}, both, model.DeliveriesKnown, both},
		{"only the kinds provided", all, store.ConnectionRow{Provider: "fake", Status: model.ConnectionConnected}, sleep, model.DeliveriesKnown, sleep},
		{"provides nothing", all, store.ConnectionRow{Provider: "fake", Status: model.ConnectionConnected}, []string{}, model.DeliveriesKnown, nil},
		{"revoked hides any rows", all, store.ConnectionRow{Provider: "fake", Status: model.ConnectionRevoked}, both, model.DeliveriesKnown, nil},
		{"none kept", all, store.ConnectionRow{Provider: "garmin", Status: model.ConnectionConnected}, both, model.DeliveriesKnown, nil},
		{"failed read", nil, store.ConnectionRow{Provider: "fake", Status: model.ConnectionConnected}, both, model.DeliveriesUnknown, nil},
		{"failed read, revoked stays known", nil, store.ConnectionRow{Provider: "fake", Status: model.ConnectionRevoked}, both, model.DeliveriesKnown, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := deliveriesOf(tt.all, tt.row, tt.provides)
			var kinds []string
			for _, k := range d.Kinds {
				kinds = append(kinds, k.Kind)
			}
			if d.State != tt.state || d.Kinds == nil || !slices.Equal(kinds, tt.kinds) || (len(tt.kinds) == 0 && d.LastAppliedAt != nil && tt.all == nil) {
				t.Fatalf("%+v", d)
			}
		})
	}
	if len(some.Kinds) != 2 {
		t.Fatal("deliveriesOf changed the store's value")
	}
}
