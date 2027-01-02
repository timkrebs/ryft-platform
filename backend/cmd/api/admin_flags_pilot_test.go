package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// putFlagNoStore runs the PUT handler without a store: a 4xx before any store access is the only way it can
// answer, so the row is untouched by construction (a store call would dereference the nil handler).
func putFlagNoStore(t *testing.T, key, body string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/v1/admin/flags/"+key, strings.NewReader(body))
	r.SetPathValue("key", key)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	admin{}.putFlag(w, r)
	return w
}

// D483: a pilot key takes no percentage and at most one account.
func TestAdminPutPilotFlagRefusesRolloutAndSecondID(t *testing.T) {
	a, b := uuid.New().String(), uuid.New().String()
	for _, key := range flags.PilotKeys {
		w := putFlagNoStore(t, key, `{"enabled":true,"rollout_pct":1}`)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "rollout_pct must be 0") {
			t.Errorf("%s rollout_pct 1: %d %s, want 422", key, w.Code, w.Body)
		}
		w = putFlagNoStore(t, key, fmt.Sprintf(`{"enabled":true,"rollout_pct":0,"allow_user_ids":[%q,%q]}`, a, b))
		want := "allow_user_ids holds at most one account for the " + key + " pilot"
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s two ids: %d %s, want 422 %q", key, w.Code, w.Body, want)
		}
		w = putFlagNoStore(t, key, fmt.Sprintf(`{"enabled":true,"rollout_pct":0,"allow_user_ids":[%q,%q]}`, a, a))
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s the same id twice: %d, want 422", key, w.Code)
		}
	}
}

// D483: a precondition header that does not parse is a 400 before any store access, on PUT and DELETE.
func TestAdminFlagPreconditionBadHeader(t *testing.T) {
	const key = "test.precondition"
	const body = `{"enabled":true,"rollout_pct":0}`
	for _, hdr := range [][]string{
		{"If-Match", "yesterday"},
		{"If-Match", `"2026-12-31"`},
		{"If-Match", "*"}, // only a timestamp is accepted
		{"If-Match", "2026-12-31T09:15:02.123456Z", "If-Match", "2026-12-31T09:15:02.123457Z"},
		{"If-None-Match", "2026-12-31T09:15:02Z"},
		{"If-Match", "2026-12-31T09:15:02Z", "If-None-Match", "*"},
	} {
		if w := putFlagNoStore(t, key, body, hdr...); w.Code != http.StatusBadRequest {
			t.Errorf("PUT %v: %d %s, want 400", hdr, w.Code, w.Body)
		}
	}
	for _, hdr := range [][]string{{"If-Match", "yesterday"}, {"If-None-Match", "*"}} {
		r := httptest.NewRequest(http.MethodDelete, "/v1/admin/flags/"+key, nil)
		r.SetPathValue("key", key)
		r.Header.Set(hdr[0], hdr[1])
		w := httptest.NewRecorder()
		admin{}.deleteFlag(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("DELETE %v: %d %s, want 400", hdr, w.Code, w.Body)
		}
	}
}

// storedFlag is the row for key, ok false when there is none.
func storedFlag(t *testing.T, st *store.Store, key string) (model.FeatureFlag, bool) {
	t.Helper()
	all, err := st.Flags(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(f model.FeatureFlag) bool { return f.Key == key })
	if i < 0 {
		return model.FeatureFlag{}, false
	}
	return all[i], true
}

func sameFlag(a, b model.FeatureFlag) bool {
	return a.Key == b.Key && a.Enabled == b.Enabled && a.RolloutPct == b.RolloutPct &&
		slices.Equal(a.AllowUserIDs, b.AllowUserIDs) && a.UpdatedAt.Equal(b.UpdatedAt)
}

// D483 through the real admin chain: a pilot row the 422s refuse stays as it was.
func TestAdminPutPilotFlagLeavesRow(t *testing.T) {
	d := newAdminDB(t)
	ctx := context.Background()
	const key = model.FlagHydration
	before, _, err := d.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{d.target.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"enabled":true,"rollout_pct":1}`,
		fmt.Sprintf(`{"enabled":true,"rollout_pct":0,"allow_user_ids":[%q,%q]}`, d.target.ID.String(), uuid.New().String()),
	} {
		if a := do(d.srv, http.MethodPut, "/v1/admin/flags/"+key, testAdminKey, body); a.status != http.StatusUnprocessableEntity {
			t.Fatalf("PUT %s: %d, want 422", key, a.status)
		}
		if after, ok := storedFlag(t, d.st, key); !ok || !sameFlag(before, after) {
			t.Fatalf("the row changed after a refused PUT")
		}
	}
}

// D483: If-Match and If-None-Match on PUT and DELETE /v1/admin/flags/{key}; a failed condition is a coded 412 and
// leaves the row (or its absence) as it was.
func TestAdminFlagIfMatch(t *testing.T) {
	d := newAdminDB(t)
	ctx := context.Background()
	const key = "test.if_match"
	const path = "/v1/admin/flags/" + key
	const body = `{"enabled":true,"rollout_pct":5}`
	before, _, err := d.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	version := func(f model.FeatureFlag) string { return f.UpdatedAt.UTC().Format(time.RFC3339Nano) }
	// listed is the row's updated_at exactly as GET /v1/admin/flags serves it: what a script sends back.
	listed := func() string {
		t.Helper()
		a := do(d.srv, http.MethodGet, "/v1/admin/flags", testAdminKey, "")
		var rows []map[string]json.RawMessage
		if a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &rows) != nil {
			t.Fatalf("GET /v1/admin/flags: %d", a.status)
		}
		for _, row := range rows {
			if string(row["key"]) == `"`+key+`"` {
				var at string
				if json.Unmarshal(row["updated_at"], &at) != nil || at == "" {
					t.Fatal("updated_at is not a string")
				}
				return at
			}
		}
		t.Fatal("the flag is not listed")
		return ""
	}
	stale := before
	stale.UpdatedAt = before.UpdatedAt.Add(-time.Microsecond)
	refused := func(what string, a answer) {
		t.Helper()
		var e model.APIError
		if a.status != http.StatusPreconditionFailed || a.code() != model.CodeFlagChanged ||
			json.Unmarshal([]byte(a.body), &e) != nil || e.Error != "flag changed since it was read" {
			t.Fatalf("%s: %d %s, want 412 flag_changed", what, a.status, a.body)
		}
	}

	refused("PUT If-Match mismatch", do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", version(stale)))
	if after, _ := storedFlag(t, d.st, key); !sameFlag(before, after) {
		t.Fatal("the row changed after a 412")
	}
	a := do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", `"`+listed()+`"`)
	var put model.FeatureFlag
	if a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &put) != nil || !put.Enabled || put.RolloutPct != 5 ||
		!put.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("PUT If-Match current: %d %s", a.status, a.body)
	}
	refused("PUT If-Match of the row before the write", do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", version(before)))
	refused("PUT If-None-Match on an existing row", do(d.srv, http.MethodPut, path, testAdminKey, `{"enabled":false,"rollout_pct":0}`, "If-None-Match", "*"))
	refused("DELETE If-Match mismatch", do(d.srv, http.MethodDelete, path, testAdminKey, "", "If-Match", version(before)))
	if after, ok := storedFlag(t, d.st, key); !ok || !sameFlag(put, after) {
		t.Fatal("the row changed after a refused write")
	}
	if a := do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", "2026-12-31T09:15:02.123456Z"); a.status != http.StatusPreconditionFailed {
		t.Fatalf("PUT If-Match of another time: %d", a.status)
	}
	if a := do(d.srv, http.MethodDelete, path, testAdminKey, "", "If-Match", listed()); a.status != http.StatusNoContent {
		t.Fatalf("DELETE If-Match current: %d %s", a.status, a.body)
	}
	refused("PUT If-Match on a missing row", do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", version(put)))
	refused("DELETE If-Match on a missing row", do(d.srv, http.MethodDelete, path, testAdminKey, "", "If-Match", version(put)))
	if _, ok := storedFlag(t, d.st, key); ok {
		t.Fatal("a refused If-Match PUT created the row")
	}
	if a := do(d.srv, http.MethodPut, path, testAdminKey, body, "If-None-Match", "*"); a.status != http.StatusCreated {
		t.Fatalf("PUT If-None-Match on a missing row: %d %s", a.status, a.body)
	}
	if a := do(d.srv, http.MethodPut, path, testAdminKey, body, "If-Match", "not a time"); a.status != http.StatusBadRequest {
		t.Fatalf("PUT with a bad If-Match: %d", a.status)
	}
	// Without a header the write is unconditional, as before D483.
	if a := do(d.srv, http.MethodPut, path, testAdminKey, `{"enabled":false,"rollout_pct":0}`); a.status != http.StatusOK {
		t.Fatalf("unconditional PUT: %d", a.status)
	}
}

// D483: GET /v1/config with the four pilot rows listing account A: all four on for A, off for B, and every other
// flag (Plus, meal recognition, nutrition.enabled, connect.garmin among them) and the Plus block as without them.
func TestRemoteConfigPilotKeysSingleAccount(t *testing.T) {
	st := store.New(testPool(t))
	ctx := context.Background()
	h := &handler{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a, b := uuid.New(), uuid.New()
	ua, err := st.EnsureUser(ctx, store.Identity{ID: a})
	if err != nil {
		t.Fatal(err)
	}
	ub, err := st.EnsureUser(ctx, store.Identity{ID: b})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []model.FeatureFlag{
		{Key: plusFlag, Enabled: true, RolloutPct: 100},
		{Key: model.FlagNutritionRecognition, Enabled: true, AllowUserIDs: []uuid.UUID{a}},
		{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{a, b}},
		{Key: model.FlagConnectGarmin, Enabled: true, AllowUserIDs: []uuid.UUID{b}},
	} {
		if _, _, err := st.PutFlag(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	get := func(u model.User) model.RemoteConfig {
		t.Helper()
		rec := httptest.NewRecorder()
		h.remoteConfig(rec, asUser(httptest.NewRequest(http.MethodGet, "/v1/config", nil), u))
		var c model.RemoteConfig
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &c) != nil {
			t.Fatalf("GET /v1/config: %d", rec.Code)
		}
		return c
	}
	others := func(c model.RemoteConfig) map[string]bool {
		out := maps.Clone(c.Flags)
		for _, k := range flags.PilotKeys {
			delete(out, k)
		}
		return out
	}
	baseA, baseB := get(ua), get(ub)
	for _, key := range flags.PilotKeys {
		if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{a}}); err != nil {
			t.Fatal(err)
		}
	}
	ca, cb := get(ua), get(ub)
	for _, key := range flags.PilotKeys {
		if on, ok := ca.Flags[key]; !ok || !on {
			t.Errorf("account A: %s = %v (present %v), want true", key, on, ok)
		}
		if on, ok := cb.Flags[key]; !ok || on {
			t.Errorf("account B: %s = %v (present %v), want false", key, on, ok)
		}
	}
	for _, c := range []struct {
		name       string
		base, with model.RemoteConfig
	}{{"A", baseA, ca}, {"B", baseB, cb}} {
		if !maps.Equal(others(c.base), others(c.with)) || !reflect.DeepEqual(c.base.Plus, c.with.Plus) {
			t.Errorf("account %s: the other flags or Plus changed with the pilot rows", c.name)
		}
	}
	if !ca.Flags[plusFlag] || !ca.Flags[model.FlagNutritionRecognition] || !ca.Flags[model.FlagNutrition] || ca.Flags[model.FlagConnectGarmin] ||
		!cb.Flags[plusFlag] || cb.Flags[model.FlagNutritionRecognition] || !cb.Flags[model.FlagNutrition] || !cb.Flags[model.FlagConnectGarmin] {
		t.Error("the non-pilot flags do not evaluate as their rows say")
	}
	// A second id, even the account's own again, turns a pilot key off for everyone.
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration, Enabled: true, AllowUserIDs: []uuid.UUID{a, a}}); err != nil {
		t.Fatal(err)
	}
	if get(ua).Flags[model.FlagHydration] {
		t.Error("account A: hydration.enabled on with a duplicate entry")
	}
}
