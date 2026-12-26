package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

var testSegment = strings.Repeat("a", 48)
var oldSegment = strings.Repeat("b", 48)

const testDelivery = `{"hrv":[{"userId":"synthetic-user","summaryId":"synthetic-record","lastNightAvg":987.65}]}`

func garminMux(t *testing.T, rg *hookRig, served, enabled bool) http.Handler {
	t.Helper()
	var cfg config.Connect
	if served {
		cfg.Providers = []string{"garmin"}
	}
	var err error
	rg.hook.reg, err = pushRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if enabled {
		types := rg.hook.garmin.Types
		if types == nil {
			types = map[string]bool{"sleeps": true, "hrv": true, "deregistrations": true, "permissions": true}
		}
		rg.hook.garmin = config.GarminPush{Types: types, Segment: testSegment, Previous: oldSegment, CIDRs: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::1/128")}, MaxBytes: max(512, rg.hook.garmin.MaxBytes), CloudRun: true}
	}
	rg.hook.clients = httpx.NewClientKeys(2)
	mux := http.NewServeMux()
	mux.HandleFunc("/", httpx.NotFound)
	if err := rg.hook.register(mux, nil); err != nil {
		t.Fatal(err)
	}
	return httpx.Instrument(rg.hook.log, rg.hook.clients, httpx.RecordRoutes(mux))
}

func delivery(route, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/connect/garmin/"+testSegment+"/"+route, strings.NewReader(body))
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", "192.0.2.5, 198.51.100.1")
	return r
}

func TestGarminDarkAndRotation(t *testing.T) {
	for _, on := range [][2]bool{{false, false}, {false, true}, {true, false}, {true, true}} {
		rg := newGarminHookRig(t)
		srv := garminMux(t, rg, on[0], on[1])
		for _, seg := range []string{testSegment, oldSegment} {
			r := delivery("hrv", testDelivery)
			r.URL.Path = strings.Replace(r.URL.Path, testSegment, seg, 1)
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, r)
			if on[0] && on[1] {
				label := "current"
				if seg == oldSegment {
					label = "previous"
				}
				if w.Code != 200 || !strings.Contains(rg.log.String(), `"segment":"`+label+`"`) {
					t.Error("valid segment refused or match missing")
				}
			} else if w.Code != 404 || strings.Contains(rg.log.String(), "connect push") {
				t.Error("receiver registered while dark")
			}
			if strings.Contains(rg.log.String(), seg) {
				t.Error("access path leaked")
			}
		}
		if rg.flush != 0 || len(rg.st.applied)+len(rg.st.held) != 0 || rg.st.bumps != 0 || len(rg.events) != len(rg.st.stored) {
			t.Error("processed inline")
		}
	}
}

func TestGarminRefusals(t *testing.T) {
	for _, reason := range []string{"method", "scheme", "segment", "timeout", "address", "too_large", "chunked", "bad_body", "unknown_user", "not_shared", "no_consent", "busy", "error", "accepted", "mixed"} {
		t.Run(reason, func(t *testing.T) {
			rg := newGarminHookRig(t)
			srv := garminMux(t, rg, true, true)
			r := delivery("hrv", testDelivery)
			switch reason {
			case "method":
				r.Method = http.MethodGet
			case "scheme":
				r.Header.Del("X-Forwarded-Proto")
			case "segment":
				r.URL.Path = strings.Replace(r.URL.Path, testSegment, testSegment+"0", 1)
			case "timeout":
				r.Body = io.NopCloser(timeoutReader{})
			case "address":
				r.Header.Set("X-Forwarded-For", "192.0.2.9, 2001:db8::2, 198.51.100.1")
			case "too_large":
				r.ContentLength = 513
			case "chunked":
				r = delivery("hrv", testDelivery+strings.Repeat(" ", 512))
				r.ContentLength = -1
			case "bad_body":
				r = delivery("sleeps", testDelivery)
			case "busy":
				for range cap(rg.hook.slots) {
					rg.hook.slots <- struct{}{}
				}
			case "error":
				rg.st.storeErr = errors.New("synthetic-store-error")
			case "unknown_user", "not_shared", "no_consent":
				rg.st.outcomes = func([]store.HookItem) []store.HookOutcome { return []store.HookOutcome{store.HookOutcome(reason)} }
			case "accepted":
				r.Header.Set("X-Forwarded-For", "2001:db8::1, 198.51.100.1")
			case "mixed":
				r = delivery("hrv", strings.Replace(testDelivery, "[", `[{"kind":"activity"},{"userId":"unknown","summaryId":"another"},`, 1))
				rg.st.outcomes = func([]store.HookItem) []store.HookOutcome {
					return []store.HookOutcome{store.HookUnknownUser, store.HookDuplicate}
				}
			}
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, r)
			log := rg.log.String()
			switch reason {
			case "busy", "error":
				want := 503
				if reason == "busy" {
					want = 429
					if len(rg.st.stored) != 0 {
						t.Error("stored while busy")
					}
				}
				if reason == "error" && !strings.Contains(log, `"error_class":"store"`) {
					t.Error("missing safe failure class")
				}
				if w.Code != want || w.Header().Get("Retry-After") == "" {
					t.Error("lost retry")
				}
			case "accepted", "mixed":
				if w.Code != 200 || len(rg.st.stored) != 1 || rg.flush != 0 || !strings.Contains(log, `"unversioned":`) {
					t.Error("not stored first")
				}
			default:
				want := httptest.NewRecorder()
				want.Header().Set(httpx.RequestIDHeader, w.Header().Get(httpx.RequestIDHeader))
				httpx.NotFound(want, r)
				if reason == "chunked" {
					reason = "too_large"
				}
				if w.Code != 404 || w.Body.String() != want.Body.String() || !reflect.DeepEqual(w.Header(), want.Header()) || !strings.Contains(log, `"reason":"`+reason+`"`) {
					t.Error("refusal differs or missing reason")
				}
			}
			for _, s := range []string{testSegment, "192.0.2.", "synthetic-user", "synthetic-record", "987.65", "synthetic-store-error", "not-a-route"} {
				if strings.Contains(log+w.Body.String(), s) {
					t.Error("leak")
				}
			}
		})
	}
}

func TestGarminNoticesAndHold(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	rg := newGarminHookRig(t)
	st := store.New(pool)
	rg.hook.st = st
	srv := garminMux(t, rg, true, true)
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	// A grant to the general text: it no longer covers Garmin (D455), so data is refused until a 2026-12-23 grant.
	if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO connections (user_id,provider,provider_user_id,status,permissions,policy_version)
 VALUES ($1,'garmin','synthetic-user','needs_reauth','{}','2026-12-23')`, user); err != nil {
		t.Fatal(err)
	}
	send := func(route, item string, want int) model.InboxReceivedEvent {
		t.Helper()
		n := len(rg.events)
		w := httptest.NewRecorder()
		key := route
		if route == "permissions" {
			key = "userPermissionsChange"
		}
		srv.ServeHTTP(w, delivery(route, `{"`+key+`":[`+item+`]}`))
		if w.Code != want {
			t.Fatalf("%s: %d", route, w.Code)
		}
		if want != 200 {
			if len(rg.events) != n {
				t.Fatal("refusal emitted")
			}
			return model.InboxReceivedEvent{}
		}
		if len(rg.events) != n+1 {
			t.Fatal("event count")
		}
		e, err := events.DecodeInboxReceived(rg.events[n].Key, rg.events[n].Body)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := rg.hook.consume(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		return e
	}
	start := rg.now.Add(-time.Hour)
	data := fmt.Sprintf(`{"userId":"synthetic-user","summaryId":"synthetic-record","calendarDate":%q,"startTimeInSeconds":%d,"startTimeOffsetInSeconds":3600,"durationInSeconds":1200,"lastNightAvg":23,"unexpected":"private-value"}`,
		start.Add(80*time.Minute).Format(time.DateOnly), start.Unix())
	send("hrv", data, 404)
	send("permissions", `{"userId":"synthetic-user","summaryId":"item","changeTimeInSeconds":7,"permissions":["HEALTH_EXPORT","ACTIVITY_EXPORT"]}`, 200)
	// Exercise StoreInbox's locked grant check with an otherwise eligible link: the 2026-12-08 grant is refused.
	daily, dailySrv := dailyRig(t, "2026-12-23")
	daily.hook.st = st
	daily.hook.minPolicy = "2026-12-23"
	w := httptest.NewRecorder()
	dailySrv.ServeHTTP(w, delivery("dailies", testDaily))
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM provider_inbox WHERE user_id=$1 AND kind='daily'`, user).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if w.Code != 404 || count != 0 || len(daily.events) != 0 || !strings.Contains(daily.log.String(), `"reason":"no_consent"`) {
		t.Fatal("daily stored under an older grant or incorrect refusal")
	}
	send("hrv", data, 404)
	if err := st.GrantConsent(ctx, user, "2026-12-23", nil); err != nil {
		t.Fatal(err)
	}
	e := send("hrv", data, 200)
	if row, err := st.InboxRow(ctx, e.InboxID); err != nil || row.State != "held" || len(row.Payload) == 0 || strings.Count(rg.log.String(), "unexpected") != 1 || strings.Contains(rg.log.String(), "private-value") {
		t.Fatal("hold or unknown field log")
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InboxRow(ctx, e.InboxID); !errors.Is(err, store.ErrNotFound) {
		t.Error("held row survived withdrawal")
	}
	notice := send("deregistrations", `{"userId":"synthetic-user"}`, 200)
	if _, err := st.InboxRow(ctx, notice.InboxID); !errors.Is(err, store.ErrNotFound) {
		t.Error("deregistration retained its key")
	}
	send("hrv", data, 404)
	for _, id := range []string{"unknown", "synthetic-user"} {
		before := len(rg.events)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, delivery("deregistrations", fmt.Sprintf(`{"deregistrations":[{"userId":%q}]}`, id)))
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM provider_inbox WHERE provider='garmin' AND kind='deregistration'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || count != 0 || len(rg.events) != before {
			t.Error("unknown or closed connection should acknowledge without storing or emitting")
		}
	}
}

func TestGarminConsumerHoldsWithoutScoring(t *testing.T) {
	for _, kind := range []string{"sleep", "daily", "activity", "hrv"} {
		t.Run(kind, func(t *testing.T) {
			rg := newGarminHookRig(t)
			useNamedDailyFloor(rg.hook)
			rg.hook.garmin.Types = map[string]bool{"sleeps": true, "hrv": true, "dailies": true, "activities": true, "deregistrations": true, "permissions": true}
			garminMux(t, rg, true, true)
			rg.hook.minPolicy = "2026-12-01"
			rg.st.user = garminConsented()
			raw, err := os.ReadFile("../../internal/connect/garmin/testdata/shapes/" + kind + "-1.json")
			if err != nil {
				t.Fatal(err)
			}
			rg.hook.now = func() time.Time { return time.Unix(1700000000, 0).Add(12 * time.Hour) }
			row := store.InboxItem{ID: 1, UserID: uuid.New(), Revision: 1, Provider: "garmin", Kind: kind, State: "pending", Payload: raw}
			if err := rg.consume(row); err != nil {
				t.Fatal(err)
			}
			row.State = "held"
			if err := rg.consume(row); err != nil {
				t.Fatal(err)
			}
			if len(rg.st.held) != 1 || len(rg.st.applied)+len(rg.events)+rg.flush+len(rg.st.finished) != 0 || rg.st.bumps != 1 {
				t.Fatal("data escaped hold or delivery repeated")
			}
			rec := rg.st.held[0]
			if rec.MinPolicy != rg.hook.routes[kind].minPolicy || rec.Emit != nil || len(rec.Also) != 0 || rec.Covers == nil || rec.Covers(kind, nil) || !rec.Covers(kind, []string{"HEALTH_EXPORT", "ACTIVITY_EXPORT"}) {
				t.Error("wrong hold checks")
			}
			row.State = "pending"
			rg.st.user = model.User{}
			if err := rg.consume(row); err != nil || len(rg.st.held) != 1 || len(rg.st.finished) != 1 || rg.st.finished[0] != "dropped/no_consent" {
				t.Fatal("held after withdrawal")
			}
		})
	}
}

// A delivery in the structure the owner observed (D468) is accepted, parsed and held: never applied.
func TestGarminNewShapesHeld(t *testing.T) {
	night := time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC) // 22:05 local to 06:05 local on the wake day
	common := fmt.Sprintf(`"userId":"user-1","summaryId":"summary-1","calendarDate":"2026-11-24","startTimeInSeconds":%d,"startTimeOffsetInSeconds":3600,"durationInSeconds":28800`, night.Unix())
	hrv := `{` + common + `,"lastNightAvg":41.37,"lastNight5MinHigh":66.91,"hrvValues":{"0":40.13,"300":"bad"}}`
	sleep := `{` + common + fmt.Sprintf(`,"validation":"ENHANCED_TENTATIVE","sleepScores":{},"overallSleepScore":{},"remSleepInSeconds":0,"sleepLevelsMap":{"deep":[{"startTimeInSeconds":%d,"endTimeInSeconds":%d}],"unmeasurable":[]}}`,
		night.Unix()+600, night.Unix()+3600)
	for _, tc := range [][2]string{{"hrv", hrv}, {"sleeps", sleep}} {
		route, item := tc[0], tc[1]
		t.Run(route, func(t *testing.T) {
			rg := newGarminHookRig(t)
			rg.hook.garmin.MaxBytes = 4096
			srv := garminMux(t, rg, true, true)
			rg.hook.minPolicy = "2026-12-01"
			rg.st.user = garminConsented() // only a 2026-12-23 grant names Garmin (D455)
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, delivery(route, `{"`+route+`":[`+item+`]}`))
			if w.Code != 200 || !strings.Contains(rg.log.String(), `"outcome":"accepted"`) || len(rg.events) != 1 || len(rg.st.stored) != 1 {
				t.Fatal("not accepted")
			}
			ev, err := events.DecodeInboxReceived(rg.events[0].Key, rg.events[0].Body)
			if err != nil {
				t.Fatal(err)
			}
			it := rg.st.stored[0][0]
			rg.st.row = store.InboxItem{ID: ev.InboxID, UserID: ev.UserID, Revision: ev.Revision, Provider: "garmin", Kind: it.Kind, RecordID: it.RecordID, State: "pending", Payload: it.Payload}
			if err := rg.hook.consume(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
			if len(rg.st.held) != 1 || len(rg.st.applied) != 0 || len(rg.st.finished) != 0 || rg.flush != 0 || rg.st.bumps != 1 {
				t.Fatalf("not held: finished %v", rg.st.finished)
			}
			h := rg.st.held[0]
			log := rg.log.String()
			switch route {
			case "hrv":
				if len(h.Samples) != 2 || h.Samples[0].Value != 41.37 || !strings.Contains(log, `"msg":"connect dropped"`) || !strings.Contains(log, `"provider":"garmin","kind":"hrv","count":1}`) {
					t.Fatalf("hrv held as %+v", h.Samples)
				}
			case "sleeps":
				if len(h.Sleep) != 1 || h.Sleep[0].Stage != model.SleepDeep || h.NightState != model.RecordProvisional || strings.Contains(log, "connect unknown fields") {
					t.Fatalf("sleep held as %+v", h.Sleep)
				}
			}
			for _, s := range []string{"user-1", "summary-1", "41.37", "66.91", "40.13", "2026-11-24", "unmeasurable", "ENHANCED"} {
				if strings.Contains(log, s) {
					t.Errorf("leaked %s", s)
				}
			}
		})
	}
}

// The owner's synthetic shapes of the two 24 Dec parse failures go the whole receiving path: accepted, consumed,
// held, nothing applied, no parse failure, no value in the log (D468).
func TestGarminFailedFixturesHeld(t *testing.T) {
	for _, tc := range [][2]string{{"hrv", "failed-hrv-1.json"}, {"sleeps", "failed-sleep-1.json"}} {
		route, file := tc[0], tc[1]
		t.Run(route, func(t *testing.T) {
			item, err := os.ReadFile("../../internal/connect/garmin/testdata/shapes/" + file)
			if err != nil {
				t.Fatal(err)
			}
			rg := newGarminHookRig(t)
			rg.now = time.Unix(1600020000, 0).UTC() // the fixtures' synthetic night is inside the window
			rg.hook.garmin.MaxBytes = connect.MaxPushBytes
			srv := garminMux(t, rg, true, true)
			rg.hook.minPolicy = "2026-12-01"
			rg.st.user = garminConsented() // only a 2026-12-23 grant names Garmin (D455)
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, delivery(route, `{"`+route+`":[`+string(item)+`]}`))
			if w.Code != 200 || len(rg.events) != 1 || len(rg.st.stored) != 1 {
				t.Fatal("not accepted")
			}
			ev, err := events.DecodeInboxReceived(rg.events[0].Key, rg.events[0].Body)
			if err != nil {
				t.Fatal(err)
			}
			it := rg.st.stored[0][0]
			rg.st.row = store.InboxItem{ID: ev.InboxID, UserID: ev.UserID, Revision: ev.Revision, Provider: "garmin", Kind: it.Kind, RecordID: it.RecordID, State: "pending", Payload: it.Payload}
			if err := rg.hook.consume(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
			if len(rg.st.held) != 1 || len(rg.st.applied) != 0 || len(rg.st.finished) != 0 || rg.flush != 0 {
				t.Fatalf("not held: finished %v", rg.st.finished)
			}
			h := rg.st.held[0]
			if route == "hrv" && len(h.Samples) != 88 || route == "sleeps" && (len(h.Sleep) != 16 || h.NightState != model.RecordFinal) {
				t.Fatalf("held as %d samples, %d segments, %q", len(h.Samples), len(h.Sleep), h.NightState)
			}
			log := rg.log.String()
			for _, s := range []string{"connect parse failed", "connect dropped", "connect unknown fields", "userId-", "summaryId-", "2020-09-13", "ENHANCED", "10177", "qualifierKey"} {
				if strings.Contains(log, s) {
					t.Errorf("log has %s", s)
				}
			}
		})
	}
}

// A parse failure logs a bounded reason; the inbox error stays parse and no value is logged (D468).
func TestGarminParseFailureReason(t *testing.T) {
	const window = `"startTimeInSeconds":1700000000,"startTimeOffsetInSeconds":3600,"durationInSeconds":28800`
	for _, tc := range [][2]string{
		{`{"calendarDate":"2026-13-99",` + window + `,"lastNightAvg":41.37}`, "day"},
		{`{"calendarDate":"2023-11-15",` + window + `,"lastNightAvg":"41.37"}`, "average"},
		{`[41.37]`, "type"},
	} {
		payload, reason := tc[0], tc[1]
		rg := newGarminHookRig(t)
		garminMux(t, rg, true, true)
		rg.hook.minPolicy = "2026-12-01"
		rg.st.user = garminConsented() // only a 2026-12-23 grant names Garmin (D455)
		row := store.InboxItem{ID: 1, UserID: uuid.New(), Revision: 1, Provider: "garmin", Kind: connect.KindHRV, State: "pending", Payload: []byte(payload)}
		if err := rg.consume(row); err != nil {
			t.Fatal(err)
		}
		log := rg.log.String()
		if !reflect.DeepEqual(rg.st.finished, []string{"failed/parse"}) || len(rg.st.held) != 0 || !strings.Contains(log, `"msg":"connect parse failed"`) || !strings.Contains(log, `"provider":"garmin","kind":"hrv","reason":"`+reason+`"}`) ||
			strings.Contains(log, "41.37") || strings.Contains(log, "2026-13-99") {
			t.Errorf("%s: finished %v", reason, rg.st.finished)
		}
	}
}

func TestGarminHeldGaugeOnly(t *testing.T) {
	rg := newRig(t)
	rg.st.ages = store.InboxAges{Held: 7200}
	if err := rg.hook.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if testutil.ToFloat64(metrics.ConnectInboxOldest.WithLabelValues("held")) != 7200 || testutil.ToFloat64(metrics.ConnectInboxOldest.WithLabelValues("pending")) != 0 || strings.Contains(rg.log.String(), "connect inbox failed") {
		t.Fatal("held affected pending or failed")
	}
}

func TestGarminSegmentRemoval(t *testing.T) {
	if matchedSegment(testSegment, testSegment, "") != "current" || matchedSegment(oldSegment, testSegment, "") != "" || matchedSegment("", testSegment, "") != "" || matchedSegment(oldSegment[1:], testSegment, oldSegment) != "" {
		t.Error("retired or missing segment matched")
	}
}

// Config is a leaf package. Pin its default to the adapter's common ceiling here.
func TestGarminReceiverDefaultLimit(t *testing.T) {
	for _, k := range []string{"CONNECT_PROVIDERS", "CONNECT_FAKE", "CONNECT_MIN_POLICY_VERSION", "PRIVACY_POLICY_VERSION",
		"CONNECT_GARMIN_PUSH_TYPES", "CONNECT_GARMIN_PUSH_SEGMENT", "CONNECT_GARMIN_PUSH_SEGMENT_PREVIOUS", "CONNECT_GARMIN_PUSH_CIDRS", "CONNECT_GARMIN_PUSH_MAX_BYTES"} {
		t.Setenv(k, "")
	}
	cfg, err := config.LoadConnect("ingest")
	if err != nil || cfg.GarminPush.MaxBytes != connect.MaxPushBytes {
		t.Error("receiver default differs from the common push limit")
	}
}

// No other store method or adapter method is available. The payload has a valid header
// but no mappable night. Even a flush after the response would fail this test.
type inboxOnly struct {
	connectStore
	calls int
}

func (s *inboxOnly) StoreInbox(ctx context.Context, provider, _ string, _ model.ConnectGate, items []store.HookItem, _ func(pgx.Tx, model.InboxReceivedEvent) error) ([]store.HookOutcome, error) {
	s.calls++
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 20*time.Second {
		return nil, errors.New("missing delivery budget")
	}
	if provider != "garmin" || len(items) != 1 || items[0].Kind != "hrv" || items[0].Covers == nil {
		return nil, errors.New("invalid split")
	}
	return []store.HookOutcome{store.HookStored}, nil
}

type noAdapterCalls struct{ connect.PushSide }

func TestGarminStoreFirst(t *testing.T) {
	rg := newRig(t)
	garminMux(t, rg, true, true)
	only := &inboxOnly{}
	rg.hook.st = only
	rg.hook.flush = nil
	mux := http.NewServeMux()
	mux.HandleFunc("/connect/garmin/{segment}/hrv", rg.hook.garminReceiver(noAdapterCalls{}, connect.KindHRV))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, delivery("hrv", testDelivery))
	if w.Code != http.StatusOK || only.calls != 1 {
		t.Error("expected split and one store")
	}
}

func TestGarminNoticesThroughReceiver(t *testing.T) {
	for route, body := range map[string]string{
		"permissions":     `{"userPermissionsChange":[{"userId":"synthetic-user","summaryId":"item","changeTimeInSeconds":7,"permissions":[]}]}`,
		"deregistrations": `{"deregistrations":[{"userId":"synthetic-user"}]}`,
	} {
		rg := newRig(t)
		srv := garminMux(t, rg, true, true)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, delivery(route, body))
		if w.Code != 200 || len(rg.st.stored) != 1 || len(rg.st.stored[0]) != 1 || len(rg.events) != 1 || rg.flush != 0 {
			t.Fatal("notice admission")
		}
		it := rg.st.stored[0][0]
		if route == "deregistrations" && string(it.Payload) != "{}" {
			t.Error("raw notice retained")
		}
		ev, err := events.DecodeInboxReceived(rg.events[0].Key, rg.events[0].Body)
		if err != nil || ev.Provider != "garmin" || ev.Kind != it.Kind {
			t.Fatal("wrong notice event")
		}
		// A pending link notice must survive removal of its URL on the next revision.
		rg.hook.garmin.Types = nil
		rg.st.row = store.InboxItem{Provider: "garmin", UserID: ev.UserID, Kind: it.Kind, State: "pending", Payload: it.Payload, Revision: 1, ID: 1}
		if err := rg.hook.consume(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		rg.st.row.State = "processed"
		if err := rg.hook.consume(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		if route == "permissions" && (len(rg.st.permCalls) != 1 || !rg.st.permCalls[0]) || route == "deregistrations" && rg.st.deregCalls != 1 || len(rg.st.held) > 0 {
			t.Error("notice missed existing consumer")
		}
	}
}

type timeoutReader struct{}

func (timeoutReader) Read([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }

func TestGarminPolicyRoutes(t *testing.T) {
	rg := newGarminHookRig(t)
	rg.hook.minPolicy = "2026-12-01"
	srv := garminMux(t, rg, true, true)
	for _, route := range []string{"dailies", "activities", "not-a-route"} {
		r := delivery(route, `{"`+route+`":[{"userId":"synthetic","summaryId":"one"}]}`)
		w, want := httptest.NewRecorder(), httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		want.Header().Set(httpx.RequestIDHeader, w.Header().Get(httpx.RequestIDHeader))
		httpx.NotFound(want, r)
		if w.Code != 404 || w.Body.String() != want.Body.String() || !reflect.DeepEqual(w.Header(), want.Header()) || strings.Contains(rg.log.String(), "connect push") || len(rg.st.stored) > 0 {
			t.Errorf("registered %s", route)
		}
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, delivery("hrv", strings.TrimSuffix(testDelivery, "}")+`,"activities":[{"userId":"synthetic","summaryId":"activity"}],"dailies":[{"userId":"synthetic","summaryId":"daily"}]}`))
	if w.Code != 200 || len(rg.st.stored) != 1 || len(rg.st.stored[0]) != 1 || !strings.Contains(rg.log.String(), `"bad_item":2`) || rg.st.gotMin != "2026-12-08" {
		t.Fatal("mixed delivery bypassed the kind cutoff or lost counts")
	}
	rg.st.user = consented()
	for i, older := range []string{"2026-12-01", "2026-12-08"} { // the general list no longer covers Garmin (D455)
		rg.st.user.Consent.PolicyVersion = older
		if err := rg.consume(store.InboxItem{ID: 1, Revision: 1, State: "pending", Provider: "garmin", Kind: "hrv"}); err != nil || len(rg.st.finished) != i+1 || rg.st.finished[i] != "dropped/no_consent" {
			t.Fatalf("older consent %s passed kind cutoff", older)
		}
	}
}

func TestGarminMixedRetry(t *testing.T) {
	for _, o := range []store.HookOutcome{store.HookOverCap, store.HookCollision} {
		rg := newGarminHookRig(t)
		srv := garminMux(t, rg, true, true)
		body := strings.Replace(testDelivery, "[", `[{"userId":"synthetic","summaryId":"two","changeTimeInSeconds":3},`, 1)
		for i, outcomes := range [][]store.HookOutcome{{store.HookStored, o}, {store.HookDuplicate, store.HookStored}} {
			rg.st.outcomes = func([]store.HookItem) []store.HookOutcome { return outcomes }
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, delivery("hrv", body))
			if i == 0 && (w.Code != 503 || w.Header().Get("Retry-After") == "") || i == 1 && w.Code != 200 || len(rg.events) != i+1 || !strings.Contains(rg.log.String(), `"unversioned":1`) {
				t.Errorf("mixed %s, attempt %d", o, i)
			}
		}
	}
}

func TestGarminDataNeedsNamedVersion(t *testing.T) {
	for _, kind := range []string{"sleep", "hrv", "daily", "activity"} {
		route, ok := garminRoutes[kind]
		if !ok || route.summary == "" {
			t.Fatalf("missing route metadata for %s", kind)
		}
		floor := "2026-12-08"
		if kind == "daily" || kind == "activity" {
			floor = "2026-12-23"
		}
		if route.minPolicy != floor {
			t.Fatal("wrong policy floor")
		}
		if route.enabled(kind, model.ConnectGate{Policy: "2099-01-01"}) {
			t.Fatal("unrecognized current policy enabled data")
		}
		// Only a text naming Garmin itself opens a data route (D455), whatever the floor.
		for _, older := range []string{"2026-12-01", "2026-12-08", "2026-12-17"} {
			if route.enabled(kind, model.ConnectGate{Policy: older}) {
				t.Fatalf("a text that does not name Garmin (%s) enabled data", older)
			}
		}
		if !route.enabled(kind, model.ConnectGate{Policy: "2026-12-23"}) {
			t.Fatal("the text naming Garmin did not open a met floor")
		}
		route.minPolicy = "2099-01-01"
		if route.enabled(kind, model.ConnectGate{Policy: "2026-12-23"}) {
			t.Fatal("route enabled before its floor is in force")
		}
		route.minPolicy = "" // a data route without a floor stays closed (absent = off)
		if route.enabled(kind, model.ConnectGate{Policy: "2026-12-23"}) {
			t.Fatal("route without a floor enabled data")
		}
	}
}

func TestGarminDisabledItemsWithoutMatchingArray(t *testing.T) {
	rg := newGarminHookRig(t)
	srv := garminMux(t, rg, true, true)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, delivery("hrv", `{"activities":[{"userId":"synthetic","summaryId":"one"}],"dailies":[{"userId":"synthetic","summaryId":"two"}]}`))
	if w.Code != 404 || len(rg.st.stored) != 0 || !strings.Contains(rg.log.String(), `"bad_item":2`) {
		t.Fatal("misrouted items were not counted and refused")
	}
}

const testDaily = `{"dailies":[{"userId":"synthetic-user","summaryId":"synthetic-record"}]}`

// Exercise post-publication routing using an already named floor: 2026-12-23 is the only
// text naming Garmin (D455). The real floors are pinned separately in TestGarminDataNeedsNamedVersion.
func useNamedDailyFloor(h *connectHook) {
	h.routes = maps.Clone(garminRoutes)
	for _, kind := range []string{connect.KindDaily, connect.KindActivity} {
		h.routes[kind] = garminRoute{garminRoutes[kind].summary, "2026-12-23"}
	}
}

// garminConsented is an account whose current grant names Garmin.
func garminConsented() model.User {
	u := consented()
	u.Consent.PolicyVersion = "2026-12-23"
	return u
}

func dailyRig(t *testing.T, policy string) (*hookRig, http.Handler) {
	t.Helper()
	rg := newRig(t)
	rg.hook.gate.Policy = policy
	rg.hook.minPolicy = "2026-12-01"
	useNamedDailyFloor(rg.hook)
	rg.hook.garmin.Types = map[string]bool{"dailies": true, "deregistrations": true, "permissions": true}
	rg.st.user = consented()
	rg.st.user.Consent.PolicyVersion = policy
	rg.st.outcomes = func([]store.HookItem) []store.HookOutcome {
		if rg.st.user.Consent.PolicyVersion < rg.st.gotMin {
			return []store.HookOutcome{store.HookNoConsent}
		}
		return []store.HookOutcome{store.HookStored}
	}
	return rg, garminMux(t, rg, true, true)
}

func TestGarminListedPolicyRoutes(t *testing.T) {
	for _, policy := range []string{"2026-12-17", "2026-12-08", "2026-12-23"} {
		for _, route := range []string{"dailies", "activities", "hrv"} {
			t.Run(policy+"/"+route, func(t *testing.T) {
				rg, srv := dailyRig(t, policy)
				req := delivery(route, `{"`+route+`":[{"userId":"synthetic-user","summaryId":"synthetic-record"}]}`)
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, req)
				if strings.Contains(rg.log.String(), testSegment) || strings.Contains(rg.log.String(), "synthetic-") {
					t.Fatal("delivery details leaked")
				}
				if policy == "2026-12-23" && route == "dailies" {
					if w.Code != 200 || len(rg.st.stored) != 1 || len(rg.st.stored[0]) != 1 || rg.st.stored[0][0].Kind != connect.KindDaily ||
						rg.st.gotMin != "2026-12-23" || len(rg.events) != 1 {
						t.Fatal("listed daily did not store with its policy floor")
					}
					return
				}
				want := httptest.NewRecorder()
				want.Header().Set(httpx.RequestIDHeader, w.Header().Get(httpx.RequestIDHeader))
				httpx.NotFound(want, req)
				if w.Code != 404 || w.Body.String() != want.Body.String() || !reflect.DeepEqual(w.Header(), want.Header()) ||
					strings.Contains(rg.log.String(), "connect push") || len(rg.st.stored) != 0 {
					t.Fatal("disabled route registered")
				}
				if route == "dailies" {
					row := store.InboxItem{ID: 1, Revision: 1, State: "pending", Provider: "garmin", Kind: connect.KindDaily}
					if err := rg.consume(row); err != nil || rg.st.bumps != 0 || !reflect.DeepEqual(rg.st.finished, []string{"dropped/no_consent"}) {
						t.Fatal("daily reached processing before publication")
					}
				}
			})
		}
	}
}

func TestGarminDailyConsentFloor(t *testing.T) {
	rg, srv := dailyRig(t, "2026-12-23")
	rg.st.user = consented()
	rg.st.user.Consent.PolicyVersion = "2026-12-08" // Above the configured cutoff, but a general text below Garmin's floor.
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, delivery("dailies", testDaily))
	if w.Code != 404 || rg.st.gotMin != "2026-12-23" || len(rg.events) != 0 || !strings.Contains(rg.log.String(), `"reason":"no_consent"`) {
		t.Fatal("older consent passed daily admission or refusal was not counted")
	}
	row := store.InboxItem{ID: 1, Revision: 1, State: "pending", Provider: "garmin", Kind: connect.KindDaily}
	if err := rg.consume(row); err != nil || !reflect.DeepEqual(rg.st.finished, []string{"dropped/no_consent"}) {
		t.Fatal("older consent passed daily consumption")
	}
	rg.st.user.Consent.PolicyVersion = "2026-12-23"
	row.Kind = connect.KindActivity
	if err := rg.consume(row); err != nil || !reflect.DeepEqual(rg.st.finished, []string{"dropped/no_consent", "dropped/no_consent"}) || rg.st.bumps != 1 {
		t.Fatal("unlisted activity reached processing")
	}
}

func TestGarminDeregistrationWithoutLiveGrant(t *testing.T) {
	for _, out := range []store.HookOutcome{store.HookUnknownUser, store.HookNoConsent, store.HookNotShared} {
		t.Run(string(out), func(t *testing.T) {
			rg := newRig(t)
			srv := garminMux(t, rg, true, true)
			rg.st.outcomes = func([]store.HookItem) []store.HookOutcome { return []store.HookOutcome{out} }
			counter := metrics.ConnectPushItems.WithLabelValues("garmin", connect.KindDeregistration, string(out))
			before := testutil.ToFloat64(counter)
			for range 2 {
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, delivery("deregistrations", `{"deregistrations":[{"userId":"unknown"}]}`))
				if w.Code != 200 || w.Body.Len() != 0 || len(rg.events) != 0 {
					t.Fatal("expected empty acknowledgement without an event")
				}
			}
			if testutil.ToFloat64(counter)-before != 2 || !strings.Contains(rg.log.String(), `"outcome":"accepted"`) {
				t.Fatal("lost item outcome or acceptance")
			}
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, delivery("deregistrations", `{"deregistrations":[{}]}`))
			if w.Code != 404 || len(rg.st.stored) != 2 {
				t.Error("malformed notice admitted")
			}
		})
	}
}

func TestGarminPreviewRoutesAndConsumer(t *testing.T) {
	const policy = "2026-12-17"
	rg := newRig(t)
	rg.hook.gate = model.ConnectGate{Policy: policy, Preview: true}
	if w := rg.signed(goodPush); w.Code != 404 || len(rg.st.stored) != 0 {
		t.Fatal("preview opened generic hook")
	}
	rg.hook.garmin.Types = map[string]bool{"sleeps": true, "hrv": true, "dailies": true, "activities": true, "permissions": true, "deregistrations": true}
	rg.hook.garmin.MaxBytes = 4096
	srv := garminMux(t, rg, true, true)
	for _, v := range []string{policy, "2099-01-01"} {
		rg.hook.gate.Policy = v
		for k := range garminRoutes {
			if rg.hook.garminEnabled(k) != rg.hook.gate.PreviewKind(k) {
				t.Fatalf("wrong preview route %s", k)
			}
		}
	}
	rg.hook.gate.Policy = policy
	rg.hook.now = func() time.Time { return time.Unix(1700000000, 0).Add(12 * time.Hour) }
	owner := uuid.New()
	rg.st.preview = owner
	rg.st.user = model.User{ID: owner, Consent: &model.Consent{PolicyVersion: policy}}
	for _, kind := range []string{"sleep", "hrv"} {
		raw, err := os.ReadFile("../../internal/connect/garmin/testdata/shapes/" + kind + "-1.json")
		if err != nil {
			t.Fatal(err)
		}
		key := garminRoutes[kind].summary
		body := fmt.Sprintf(`{"%s":[%s]}`, key, raw)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, delivery(key, body))
		if w.Code != 200 || rg.st.gate != rg.hook.gate {
			t.Fatal("preview delivery missed inbox gate")
		}
		row := store.InboxItem{ID: 1, UserID: owner, Revision: 1, Provider: "garmin", Kind: kind, State: "pending", Payload: raw}
		if kind == "hrv" {
			t.Run("retry on flag failure", func(t *testing.T) {
				rg.st.previewErr = errors.New("flag read failed")
				defer func() { rg.st.previewErr = nil }()
				retries := metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, row.Kind, "retry")
				before := testutil.ToFloat64(retries)
				held := len(rg.st.held)
				err := rg.consume(row)
				if !errors.Is(err, rg.st.previewErr) || testutil.ToFloat64(retries) != before+1 {
					t.Errorf("want retry on flag failure, got %v", err)
				}
				if len(rg.st.finished) != 0 || len(rg.st.held) != held || len(rg.st.applied) != 0 {
					t.Fatalf("row processed on flag failure, finished=%v", rg.st.finished)
				}
			})
		}
		if err := rg.consume(row); err != nil {
			t.Fatal(err)
		}
	}
	if len(rg.st.held) != 2 || len(rg.st.applied) != 0 || len(rg.events) != 2 || rg.st.held[0].Gate != rg.hook.gate {
		t.Fatal("preview escaped hold")
	}
	row := store.InboxItem{ID: 3, UserID: owner, Revision: 1, Provider: "garmin", Kind: "hrv", State: "pending"}
	for _, mode := range []string{"removed", "published", "off"} {
		rg.st.preview = owner
		switch mode {
		case "removed":
			rg.st.preview = uuid.New()
		case "published":
			rg.hook.gate.Policy = "2026-12-08"
		case "off":
			rg.hook.gate = model.ConnectGate{Policy: policy}
		}
		n := len(rg.st.finished)
		if err := rg.consume(row); err != nil || len(rg.st.finished) != n+1 || rg.st.finished[n] != "dropped/no_consent" {
			t.Fatalf("%s passed consumer", mode)
		}
	}
	w := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "connect") || !strings.Contains(rg.log.String(), "connect push") {
		t.Fatal("no telemetry captured")
	}
	for _, id := range []string{owner.String(), "synthetic-user"} {
		if strings.Contains(rg.log.String(), id) || strings.Contains(w.Body.String(), id) {
			t.Fatal("identifier in receiver telemetry")
		}
	}
}
