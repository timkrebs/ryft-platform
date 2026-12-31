package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// flagRow reads key's row; ok false when there is none.
func flagRow(t *testing.T, st *Store, key string) (model.FeatureFlag, bool) {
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

func flagUnchanged(t *testing.T, st *Store, want model.FeatureFlag) {
	t.Helper()
	got, ok := flagRow(t, st, want.Key)
	if !ok || got.Enabled != want.Enabled || got.RolloutPct != want.RolloutPct ||
		!slices.Equal(got.AllowUserIDs, want.AllowUserIDs) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("%s changed: present %v", want.Key, ok)
	}
}

func at(t time.Time) FlagPrecondition { return FlagPrecondition{UpdatedAt: &t} }

// D483: If-Match writes only while the row has the version read; a stale one leaves it.
func TestPutFlagIfMatch(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	const key = "test.if_match"
	before, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: false, AllowUserIDs: []uuid.UUID{uuid.New()}})
	if err != nil {
		t.Fatal(err)
	}
	after, created, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: true, RolloutPct: 7}, at(before.UpdatedAt))
	if err != nil || created || !after.Enabled || after.RolloutPct != 7 || len(after.AllowUserIDs) != 0 || !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("If-Match current: created %v, err %v", created, err)
	}
	if _, _, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: false}, at(before.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("stale If-Match: %v, want ErrFlagChanged", err)
	}
	flagUnchanged(t, st, after)
	if _, _, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: "test.if_match_missing"}, at(before.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("If-Match on a missing row: %v, want ErrFlagChanged", err)
	}
	if _, ok := flagRow(t, st, "test.if_match_missing"); ok {
		t.Fatal("If-Match on a missing row created it")
	}
}

// D483: every write moves updated_at strictly forward, even two writes in one transaction (one now()).
func TestPutFlagVersionStrictlyIncreases(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	const key = "test.version"
	prev, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		next, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: i%2 == 0})
		if err != nil {
			t.Fatal(err)
		}
		if !next.UpdatedAt.After(prev.UpdatedAt) {
			t.Fatalf("write %d: updated_at did not move forward", i)
		}
		prev = next
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, pre := range []FlagPrecondition{{}, {}} {
			next, _, err := putFlag(ctx, tx, model.FeatureFlag{Key: key, AllowUserIDs: []uuid.UUID{}}, pre)
			if err != nil {
				return err
			}
			if !next.UpdatedAt.After(prev.UpdatedAt) {
				t.Errorf("a write in one transaction: updated_at did not move forward")
			}
			if _, _, err := putFlag(ctx, tx, model.FeatureFlag{Key: key, AllowUserIDs: []uuid.UUID{}}, at(next.UpdatedAt)); err != nil {
				return err
			}
			if prev, err = flagRowTx(ctx, tx, key); err != nil {
				return err
			}
			if !prev.UpdatedAt.After(next.UpdatedAt) {
				t.Errorf("an If-Match write in one transaction: updated_at did not move forward")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func flagRowTx(ctx context.Context, tx pgx.Tx, key string) (model.FeatureFlag, error) {
	return scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1`, key))
}

// D483: If-None-Match: * creates only.
func TestPutFlagCreateOnly(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	const key = "test.create_only"
	first, created, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: true}, FlagPrecondition{CreateOnly: true})
	if err != nil || !created || !first.Enabled {
		t.Fatalf("create-only on a missing row: created %v, err %v", created, err)
	}
	if _, _, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key}, FlagPrecondition{CreateOnly: true}); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("create-only on an existing row: %v, want ErrFlagChanged", err)
	}
	flagUnchanged(t, st, first)
}

// D483: DELETE with a stale If-Match keeps the row; with the current one it removes it; a missing row is a
// precondition failure, not ErrNotFound.
func TestDeleteFlagIfMatch(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	const key = "test.delete_if"
	before, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	cur, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteFlagIf(ctx, key, at(before.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("stale If-Match: %v, want ErrFlagChanged", err)
	}
	flagUnchanged(t, st, cur)
	if err := st.DeleteFlagIf(ctx, key, at(cur.UpdatedAt)); err != nil {
		t.Fatal(err)
	}
	if _, ok := flagRow(t, st, key); ok {
		t.Fatal("If-Match current did not delete")
	}
	if err := st.DeleteFlagIf(ctx, key, at(cur.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("If-Match on a missing row: %v, want ErrFlagChanged", err)
	}
	if err := st.DeleteFlag(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unconditional delete of a missing row: %v, want ErrNotFound", err)
	}
}

// D483 with D432: consent.grants keeps its exclusive-lock path under a precondition.
func TestConsentGrantsFlagIfMatch(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	const key = model.FlagConsentGrants
	first, created, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: true}, FlagPrecondition{CreateOnly: true})
	if err != nil || !created {
		t.Fatalf("create-only: created %v, err %v", created, err)
	}
	paused, _, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: false}, at(first.UpdatedAt))
	if err != nil || paused.Enabled {
		t.Fatalf("If-Match current: %v", err)
	}
	if _, _, err := st.PutFlagIf(ctx, model.FeatureFlag{Key: key, Enabled: true}, at(first.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("stale If-Match: %v, want ErrFlagChanged", err)
	}
	if err := st.DeleteFlagIf(ctx, key, at(first.UpdatedAt)); !errors.Is(err, ErrFlagChanged) {
		t.Fatalf("stale DELETE If-Match: %v, want ErrFlagChanged", err)
	}
	flagUnchanged(t, st, paused)
	if err := st.DeleteFlagIf(ctx, key, at(paused.UpdatedAt)); err != nil {
		t.Fatal(err)
	}
	if _, ok := flagRow(t, st, key); ok {
		t.Fatal("DELETE If-Match current did not delete consent.grants")
	}
}
