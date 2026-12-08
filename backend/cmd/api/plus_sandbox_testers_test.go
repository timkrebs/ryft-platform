package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/store"
)

func TestAdminPlusSandboxTesters(t *testing.T) {
	h, _, _ := plusFixture(t)
	pool := testPool(t)
	h.st = store.New(pool)
	user := plusTestUser(t, h)
	key := uuid.NewString()
	mux := adminRoutes(h, adminOptions{Key: key, Timeout: time.Second})
	const listPath = "/v1/admin/plus/sandbox-testers"
	path := listPath + "/" + user.ID.String()
	const body = `{"reason":"review fixture"}`
	checks := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPut, listPath + "/" + uuid.NewString(), body, http.StatusNotFound},
		{http.MethodPut, path, `{"reason":"   "}`, http.StatusUnprocessableEntity},
		{http.MethodPut, path, `{"reason":"` + strings.Repeat("x", 201) + `"}`, http.StatusUnprocessableEntity},
		{http.MethodPut, path, body, http.StatusNoContent},
	}
	for _, tc := range checks {
		if got := do(mux, tc.method, tc.path, key, tc.body); got.status != tc.want {
			t.Fatalf("%s %s: %d, want %d", tc.method, tc.path, got.status, tc.want)
		}
	}
	first := do(mux, http.MethodGet, listPath, key, "")
	var testers []struct {
		UserID  uuid.UUID `json:"user_id"`
		Reason  string    `json:"reason"`
		AddedBy string    `json:"added_by"`
		AddedAt time.Time `json:"added_at"`
	}
	if first.status != http.StatusOK || json.Unmarshal([]byte(first.body), &testers) != nil || len(testers) != 1 {
		t.Fatalf("list testers: %+v", first)
	}
	if row := testers[0]; row.UserID != user.ID || row.Reason != "review fixture" ||
		row.AddedBy != "key:"+keyFingerprint(key) || row.AddedAt.IsZero() {
		t.Errorf("unexpected tester: %+v", row)
	}
	if got := do(mux, http.MethodPut, path, key, body); got.status != http.StatusNoContent {
		t.Fatalf("repeat PUT: %+v", got)
	}
	if got := do(mux, http.MethodGet, listPath, key, ""); got.body != first.body {
		t.Error("repeat PUT changed the tester")
	}
	for range 2 {
		if got := do(mux, http.MethodDelete, path, key, ""); got.status != http.StatusNoContent {
			t.Fatalf("DELETE: %+v", got)
		}
	}
	if got := do(mux, http.MethodGet, listPath, key, ""); got.status != http.StatusOK || strings.TrimSpace(got.body) != "[]" {
		t.Fatalf("list after DELETE: %+v", got)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM admin_audit WHERE target_user=$1
		AND key_fingerprint=$2 AND status=204 AND (action LIKE 'PUT %' OR action LIKE 'DELETE %')`,
		user.ID, keyFingerprint(key)).Scan(&audited); err != nil || audited != 4 {
		t.Fatalf("audited writes = %d, want 4: %v", audited, err)
	}
}
