package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/connect/providertest"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/sealed"
	"github.com/timkrebs/ryft/internal/store"
)

// Exercise the actual callback, sealed queue and tick. A failed DELETE after a rotation
// must leave the new grant for the next attempt.
func TestGarminDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name      string
		answers   []int
		refreshes int32
		retry     bool
	}{
		{"deleted", []int{204}, 0, false},
		{"gone", []int{403}, 0, false},
		{"not found", []int{404, 204}, 0, true},
		{"gone status", []int{410, 204}, 0, true},
		{"retry", []int{503, 204}, 0, true},
		{"expired", []int{401, 204}, 1, false},
		{"rotated retry", []int{401, 503, 204}, 1, true},
		{"refresh refused", []int{401, 401}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := newConnRig(t, withGarminPolicy)
			ctx := t.Context()
			var deletes, refreshes, exchanges atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					if r.PostFormValue("grant_type") == "refresh_token" {
						if r.PostFormValue("refresh_token") != "initial" || refreshes.Add(1) > tc.refreshes {
							t.Error("wrong refresh attempt")
						}
						if tc.name == "refresh refused" {
							w.WriteHeader(http.StatusBadRequest)
							fmt.Fprint(w, `{"error":"invalid_grant"}`)
							return
						}
						fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"rotated","expires_in":86400}`)
					} else {
						exchanges.Add(1)
						fmt.Fprint(w, `{"access_token":"issued","refresh_token":"initial","expires_in":86400}`)
					}
				case "/identity":
					fmt.Fprint(w, `{"userId":"synthetic-user"}`)
				case "/permissions":
					fmt.Fprint(w, `{"permissions":["HEALTH_EXPORT","ACTIVITY_EXPORT"]}`)
				case "/registration":
					i := int(deletes.Add(1)) - 1
					want := "Bearer issued"
					if refreshes.Load() > 0 && tc.name != "refresh refused" {
						want = "Bearer renewed"
					}
					if r.Method != http.MethodDelete || r.Header.Get("Authorization") != want || i >= len(tc.answers) {
						t.Error("unexpected DELETE or stale authorization")
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					w.WriteHeader(tc.answers[i])
				default:
					t.Error("unexpected provider request")
				}
			}))
			defer srv.Close()
			reg, err := connectRegistry(config.Connect{Providers: []string{"garmin"}, Clients: map[string]config.ConnectClient{"garmin": {
				ID: "app", Secret: "test-client", AuthorizeURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token", UserIDURL: srv.URL + "/identity", PermissionsURL: srv.URL + "/permissions", RegistrationURL: srv.URL + "/registration"}}})
			if err != nil {
				t.Fatal(err)
			}
			rg.conn.reg = reg
			user := rg.account()
			rg.flag("garmin", user)
			start := decode[model.ConnectStart](t, rg.do(user, "POST", "/v1/me/connections/garmin/start", nil), 200)
			u, err := url.Parse(start.AuthorizeURL)
			if err != nil {
				t.Fatal("invalid authorize URL")
			}
			path := "/v1/connect/garmin/callback?state=" + u.Query().Get("state") + "&code=synthetic-code"
			w := rg.do(uuid.Nil, "GET", path, nil)
			loc, err := url.Parse(w.Header().Get("Location"))
			if err != nil || loc.Query().Get("status") != "ok" {
				t.Fatal("callback failed")
			}
			rg.do(uuid.Nil, "GET", path, nil)
			if exchanges.Load() != 1 {
				t.Fatal("callback replay exchanged twice")
			}
			decode[model.Connection](t, rg.do(user, "POST", "/v1/me/connections/garmin/confirm", model.ConnectConfirmPost{Ticket: loc.Query().Get("ticket")}), 200)
			if _, err := rg.pool.Exec(ctx, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor)
				VALUES ($1,'hrv_rmssd',now(),now(),50,'ms','ryft-direct-garmin','direct','garmin')`, user); err != nil {
				t.Fatal(err)
			}
			// A delivery still waiting in the inbox goes with the connection.
			if _, err := rg.pool.Exec(ctx, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload,payload_sha256)
				VALUES ('garmin','hrv','synthetic-record',$1,'{}',sha256('{}'::bytea))`, user); err != nil {
				t.Fatal(err)
			}
			rg.flag("garmin")
			gone := metrics.ConnectDeregistrations.WithLabelValues("garmin", "disconnect", depGone)
			before := testutil.ToFloat64(gone)
			del := decode[model.ConnectionDeleted](t, rg.do(user, "DELETE", "/v1/me/connections/garmin", nil), 200)
			if !del.DataDeleted || del.Deregistered == nil || *del.Deregistered == tc.retry || rowsOf(t, rg.pool, `SELECT count(*) FROM samples WHERE user_id=$1`, user) != 0 || rowsOf(t, rg.pool, `SELECT count(*) FROM connections WHERE user_id=$1`, user) != 0 ||
				rowsOf(t, rg.pool, `SELECT count(*) FROM provider_inbox WHERE user_id=$1`, user) != 0 {
				t.Fatal("disconnect did not delete data or report provider outcome")
			}
			if tc.retry {
				if rowsOf(t, rg.pool, `SELECT count(*) FROM connection_deregistrations WHERE attempts=1 AND next_attempt_at>now()`) != 1 {
					t.Fatal("retry missing")
				}
				if _, err := rg.pool.Exec(ctx, `UPDATE connection_deregistrations SET next_attempt_at=now()`); err != nil {
					t.Fatal(err)
				}
				if err := rg.conn.deregisterStep(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "refresh refused" {
				if testutil.ToFloat64(gone) != before || rowsOf(t, rg.pool, `SELECT count(*) FROM connection_deregistrations
					WHERE attempts=2 AND last_error='invalid_grant' AND next_attempt_at>now()`) != 1 {
					t.Fatal("refusal was counted as gone or lost its retry")
				}
				if _, err := rg.pool.Exec(ctx, `UPDATE connection_deregistrations SET created_at=now()-interval '31 days'`); err != nil {
					t.Fatal(err)
				}
				if err := rg.conn.deregisterStep(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if int(deletes.Load()) != len(tc.answers) || refreshes.Load() != tc.refreshes || rowsOf(t, rg.pool, `SELECT count(*) FROM connection_deregistrations`) != 0 {
				t.Fatal("wrong calls or unfinished queue")
			}
			if tc.name == "gone" && testutil.ToFloat64(gone)-before != 1 {
				t.Fatal("403 not counted as gone")
			}
			for _, s := range []string{"synthetic-user", "synthetic-code", "test-client", "Bearer issued", "Bearer renewed"} {
				if strings.Contains(rg.logs.String(), s) {
					t.Fatal("provider details logged")
				}
			}
		})
	}
}

// A claimed queue row whose first rotation write fails.
type failingRotationStore struct {
	connectStore
	saves, finishes int
	retry           string
	next            time.Time
	access, refresh []byte
}

func (*failingRotationStore) HoldsLiveGrant(context.Context, string, string) (bool, error) {
	return false, nil
}

func (s *failingRotationStore) RotateDeregistration(_ context.Context, d store.Dereg, access, refresh []byte) error {
	s.saves++
	if s.saves == 1 {
		return errors.New("private store failure")
	}
	if !bytes.Equal(d.RefreshEnc, s.refresh) {
		return store.ErrNotFound
	}
	s.access, s.refresh = access, refresh
	return nil
}

func (s *failingRotationStore) FinishDeregistration(context.Context, int64) error {
	s.finishes++
	return nil
}

func (s *failingRotationStore) RetryDeregistration(_ context.Context, _ int64, code string, next time.Time) error {
	s.retry, s.next = code, next
	return nil
}

type loseKeyOnRefresh struct {
	connect.Provider
	api *connectAPI
}

func (p loseKeyOnRefresh) Refresh(ctx context.Context, refresh string) (connect.Grant, error) {
	g, err := p.Provider.Refresh(ctx, refresh)
	p.api.key = nil // force sealing to fail after the queued credentials have opened
	return g, err
}

func TestGarminDeregistrationRotationFailures(t *testing.T) {
	for _, tc := range []struct {
		name            string
		loseKey, refuse bool
		second          int
		want            string
	}{
		{"save fails", false, false, 204, depOK},
		{"seal fails", true, false, 204, depOK},
		{"already ended after refresh", false, false, 403, depGone},
		{"retry 404 after refresh", false, false, 404, depRetry},
		{"retry 410 after refresh", false, false, 410, depRetry},
		{"save and delete fail", false, false, 503, depRetry},
		{"refresh refused", false, true, 0, "invalid_grant"},
		{"renewed access refused", false, false, 401, "invalid_grant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes, refreshes atomic.Int32
			srv := providertest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/registration":
					n := deletes.Add(1)
					if r.Method != http.MethodDelete || n > 2 {
						t.Error("unexpected registration request")
					}
					if n == 1 {
						if r.Header.Get("Authorization") != "Bearer issued" {
							t.Error("first DELETE used wrong grant")
						}
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					if tc.refuse || r.Header.Get("Authorization") != "Bearer renewed" {
						t.Error("second DELETE did not use the rotated grant")
						return
					}
					w.WriteHeader(tc.second)
				case "/token":
					if refreshes.Add(1) != 1 || r.PostFormValue("refresh_token") != "initial" {
						t.Error("unexpected refresh")
					}
					if tc.refuse {
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, `{"error":"invalid_grant"}`)
						return
					}
					fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"rotated","expires_in":86400}`)
				default:
					t.Error("unexpected request")
				}
			}))
			st := &failingRotationStore{}
			raw := make([]byte, 32)
			rand.Read(raw)
			key, err := sealed.ParseKey(base64.StdEncoding.EncodeToString(raw))
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			c := newConnectAPI(st, nil, config.Connect{}, key, config.Beta{}, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
			now := time.Now()
			c.now = func() time.Time { return now }
			var provider connect.Provider = garmin.New(garmin.Config{Client: srv.Client(), TokenURL: srv.URL + "/token", RegistrationURL: srv.URL + "/registration"})
			if tc.loseKey {
				provider = loseKeyOnRefresh{provider, c}
			}
			c.reg, err = connect.NewRegistry(provider)
			if err != nil {
				t.Fatal(err)
			}
			d := store.Dereg{ID: 1, UserID: uuid.New(), Provider: "garmin", ProviderUserID: "synthetic", Reason: "disconnect"}
			d.AccessEnc, _ = c.seal("issued", adAccess(d.Provider, d.UserID))
			d.RefreshEnc, _ = c.seal("initial", adRefresh(d.Provider, d.UserID))
			st.refresh = d.RefreshEnc
			counter := metrics.ConnectDeregistrations.WithLabelValues(d.Provider, d.Reason, tc.want)
			before := testutil.ToFloat64(counter)
			got := c.deregisterOne(t.Context(), d)
			wantEnded := tc.want == depOK || tc.want == depGone
			if got != tc.want || testutil.ToFloat64(counter)-before != 1 || ended(got) != wantEnded {
				t.Fatalf("outcome %s, want %s", got, tc.want)
			}
			wantDeletes := int32(2)
			if tc.refuse {
				wantDeletes = 1
			}
			if refreshes.Load() != 1 || deletes.Load() != wantDeletes {
				t.Fatal("wrong number of attempts")
			}
			if wantEnded {
				if st.finishes != 1 || st.retry != "" {
					t.Fatal("successful DELETE left a retry")
				}
			} else if st.finishes != 0 || st.retry == "" || !st.next.Equal(now.Add(backoffBase)) || tc.want == "invalid_grant" && st.retry != tc.want {
				t.Fatal("unfinished grant was not backed off")
			}
			if !tc.refuse && !tc.loseKey {
				if st.saves == 0 {
					t.Fatal("rotation write was not attempted")
				}
				if !wantEnded {
					a, _ := c.open(st.access, adAccess(d.Provider, d.UserID))
					r, _ := c.open(st.refresh, adRefresh(d.Provider, d.UserID))
					if a != "renewed" || r != "rotated" {
						t.Fatal("retry lost the replacement pair")
					}
				}
			}
			for _, value := range []string{"private store", "synthetic", "issued", "renewed", "rotated", "initial"} {
				if strings.Contains(logs.String(), value) {
					t.Fatal("logged provider or store details")
				}
			}
		})
	}
}
