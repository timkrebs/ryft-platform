package main

import (
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

func TestCompanionPreference(t *testing.T) {
	r := newRecoveryRig(t)
	a, b := r.user(), r.user()
	const path = "/v1/me/companion"
	flag := func(enabled bool) {
		t.Helper()
		if _, _, err := r.st.PutFlag(t.Context(), model.FeatureFlag{Key: "app.companion", Enabled: enabled, AllowUserIDs: []uuid.UUID{a}}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(user uuid.UUID, revision int64, kind, mode string) {
		t.Helper()
		var got struct {
			Revision   int64
			Kind, Mode string
		}
		r.call(user, "GET", path, nil, 200, &got)
		if got.Revision != revision || got.Kind != kind || got.Mode != mode {
			t.Fatalf("unexpected preference at revision %d", revision)
		}
	}
	put := map[string]any{"kind": "moa", "mode": "illustrated", "motion": true, "revision": 0, "request_id": uuid.NewString()}
	read(a, 0, "", "unchosen")
	r.call(a, "PUT", path, put, 404, nil)
	flag(true)
	r.call(b, "PUT", path, put, 404, nil)
	r.call(a, "PUT", path, put, 200, nil)
	r.call(a, "PUT", path, put, 200, nil)
	read(a, 1, "moa", "illustrated")
	read(b, 0, "", "unchosen")
	put["mode"] = "text"
	put["motion"] = false
	r.call(a, "PUT", path, put, 409, nil)
	put["revision"] = 1
	put["request_id"] = uuid.NewString()
	r.call(a, "PUT", path, put, 200, nil)
	read(a, 2, "moa", "text")
	put["request_id"] = uuid.NewString()
	put["kind"] = "loop"
	r.call(a, "PUT", path, put, 409, nil)
	put["revision"] = 2
	put["xp"] = 500
	r.call(a, "PUT", path, put, 400, nil)
	delete(put, "xp")
	put["kind"] = "unknown"
	r.call(a, "PUT", path, put, 422, nil)
	flag(false)
	read(a, 2, "moa", "text")
	put["kind"] = "pip"
	r.call(a, "PUT", path, put, 404, nil)
	flag(true)
	put["mode"] = "off"
	put["kind"] = ""
	r.call(a, "PUT", path, put, 200, nil)
	read(a, 3, "", "off")
	if err := r.st.DeleteUser(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := r.pool.QueryRow(t.Context(), "SELECT count(*) FROM companion_preferences WHERE user_id=$1", a).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("preference survived deletion")
	}
}

func TestCompanionPreferenceConcurrency(t *testing.T) {
	r := newRecoveryRig(t)
	user, other := r.user(), r.user(true)
	const path = "/v1/me/companion"
	if _, _, err := r.st.PutFlag(t.Context(), model.FeatureFlag{Key: "app.companion", Enabled: true, AllowUserIDs: []uuid.UUID{user, other}}); err != nil {
		t.Fatal(err)
	}
	choice := func(kind string) map[string]any {
		return map[string]any{"kind": kind, "mode": "illustrated", "motion": false, "request_id": uuid.NewString(), "revision": 0}
	}
	r.call(other, "PUT", path, choice("zip"), 403, nil)
	bad := choice("zip")
	bad["request_id"] = uuid.Nil
	r.call(user, "PUT", path, bad, 422, nil)
	delete(bad, "motion")
	bad["request_id"] = uuid.NewString()
	r.call(user, "PUT", path, bad, 422, nil)
	codes := make(chan int, 2)
	for _, kind := range []string{"zip", "pip"} {
		go func() { codes <- r.do(user, "PUT", path, choice(kind)).Code }()
	}
	first, second := <-codes, <-codes
	if first > second {
		first, second = second, first
	}
	if first != 200 || second != 409 {
		t.Fatalf("concurrent saves: %d %d", first, second)
	}
	if err := r.st.RevokeConsent(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	next := choice("pli")
	next["revision"] = 1
	r.call(user, "PUT", path, next, 403, nil)
	var got model.CompanionPreference
	r.call(user, "GET", path, nil, 200, &got)
	if got.Revision != 1 || got.Motion {
		t.Fatal("preference changed after revocation")
	}
}

func TestCompanionPreferenceNoPercentageRollout(t *testing.T) {
	f := model.FeatureFlag{Key: "app.companion", Enabled: true, RolloutPct: 100}
	if flags.On(f, uuid.New()) {
		t.Fatal("unlisted account could access the pilot")
	}
}
