package store

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// Codex r2 on #324: the profile path stores IANA names only. "Local" and "" load in Go but PostgreSQL's AT TIME ZONE
// refuses them, so the store turns them away as the handler does, and the stored zone stays as it was.
func TestUpdateUserRefusesNonIANAZones(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, id, model.UserPatch{TZ: ptr("Europe/Berlin")}, nil); err != nil {
		t.Fatal(err)
	}
	for _, tz := range []string{"Local", ""} {
		if _, err := st.UpdateUser(ctx, id, model.UserPatch{TZ: ptr(tz)}, nil); err == nil {
			t.Errorf("tz %q was stored", tz)
		}
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT tz FROM users WHERE id=$1`, id).Scan(&stored); err != nil || stored != "Europe/Berlin" {
		t.Fatalf("stored tz = %q (%v), want Europe/Berlin", stored, err)
	}
}
