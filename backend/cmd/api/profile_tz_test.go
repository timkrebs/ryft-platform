package main

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Codex r2 on #324: Go's time.LoadLocation takes "Local" (and ""), PostgreSQL's AT TIME ZONE does not, so a saved
// "Local" made every later write that converts the stored zone in SQL fail. PATCH /v1/me refuses anything that is
// not an IANA name with the existing 422, before the database is asked (the store is a closed pool: a request that
// reached it would be a 500).
func TestPatchMeRefusesNonIANAZones(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://api@127.0.0.1:1/ryft")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	srv, _ := nulServer(t, store.New(pool), model.User{ID: uuid.New(), TZ: "UTC"})
	for _, tz := range []string{`"Local"`, `""`, `" Europe/Berlin"`, `"Europe/Berlin "`, `"Mars/Olympus"`} {
		rec := callNUL(srv, "PATCH", "/v1/me", `{"tz": `+tz+`}`)
		if rec.Code != 422 {
			t.Errorf("tz %s: %d %s, want 422", tz, rec.Code, rec.Body)
			continue
		}
		if msg := errorBody(t, rec); msg != "tz must be an IANA time zone name" {
			t.Errorf("tz %s: %q", tz, msg)
		}
	}
}
