package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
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
		{"gone", []int{404}, 0, false},
		{"retry", []int{503, 204}, 0, true},
		{"expired", []int{401, 204}, 1, false},
		{"rotated retry", []int{401, 503, 204}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := newConnRig(t)
			ctx := t.Context()
			var deletes, refreshes, exchanges atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					if r.PostFormValue("grant_type") == "refresh_token" {
						if r.PostFormValue("refresh_token") != "initial" || refreshes.Add(1) != 1 {
							t.Error("wrong refresh attempt")
						}
						fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"rotated","expires_in":86400}`)
					} else {
						exchanges.Add(1)
						fmt.Fprint(w, `{"access_token":"issued","refresh_token":"initial","expires_in":86400}`)
					}
				case "/identity":
					fmt.Fprint(w, `{"userId":"synthetic-user"}`)
				case "/permissions":
					fmt.Fprint(w, `{"permissions":["HEALTH_EXPORT"]}`)
				case "/registration":
					i := int(deletes.Add(1)) - 1
					want := "Bearer issued"
					if refreshes.Load() > 0 {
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
			rg.flag("garmin")
			gone := metrics.ConnectDeregistrations.WithLabelValues("garmin", "disconnect", depGone)
			before := testutil.ToFloat64(gone)
			del := decode[model.ConnectionDeleted](t, rg.do(user, "DELETE", "/v1/me/connections/garmin", nil), 200)
			if !del.DataDeleted || del.Deregistered == nil || *del.Deregistered == tc.retry || rowsOf(t, rg.pool, `SELECT count(*) FROM samples WHERE user_id=$1`, user) != 0 || rowsOf(t, rg.pool, `SELECT count(*) FROM connections WHERE user_id=$1`, user) != 0 {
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
			if int(deletes.Load()) != len(tc.answers) || refreshes.Load() != tc.refreshes || rowsOf(t, rg.pool, `SELECT count(*) FROM connection_deregistrations`) != 0 {
				t.Fatal("wrong calls or unfinished queue")
			}
			if tc.name == "gone" && testutil.ToFloat64(gone)-before != 1 {
				t.Fatal("404 not counted as gone")
			}
			for _, s := range []string{"synthetic-user", "synthetic-code", "test-client", "Bearer issued", "Bearer renewed"} {
				if strings.Contains(rg.logs.String(), s) {
					t.Fatal("provider details logged")
				}
			}
		})
	}
}
