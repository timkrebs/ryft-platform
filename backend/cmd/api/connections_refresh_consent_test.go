package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/store"
)

// Claim a batch under the published policy. The provider callback changes consent on a separate connection.
func claimRefreshBatch(t *testing.T, size int) (*connRig, *store.Store, []store.RefreshDue) {
	t.Helper()
	ctx := t.Context()
	rg := newConnRig(t, func(b *config.Beta, _ *config.AppAttest) { b.PrivacyPolicyVersion = "2026-12-08" })
	for range size {
		u := rg.account(true)
		if err := rg.st.GrantConsent(ctx, u, "2026-12-08", nil); err != nil {
			t.Fatal(err)
		}
		rg.connectAccount(u, "fake")
	}
	if _, err := rg.pool.Exec(ctx, "UPDATE connection_tokens SET refresh_due_at=now()"); err != nil {
		t.Fatal(err)
	}
	due, err := rg.st.ClaimRefreshes(ctx, refreshBatch)
	if err != nil || len(due) != size {
		t.Fatalf("claimed %d links, want %d: %v", len(due), size, err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, rg.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return rg, store.New(pool), due
}

// Compare the whole token row after the claim, including the claim's due time, without printing its contents.
func tokenSnapshot(t *testing.T, rg *connRig, u uuid.UUID) string {
	t.Helper()
	var row string
	if err := rg.pool.QueryRow(t.Context(), `SELECT to_jsonb(t)::text FROM connection_tokens t WHERE user_id=$1 AND provider='fake'`, u).Scan(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestRefreshRechecksLaterClaimBeforeProviderCall(t *testing.T) {
	rg, grants, due := claimRefreshBatch(t, 2)
	a, b := due[0], due[1]
	ctx := t.Context()
	beforeB := tokenSnapshot(t, rg, b.UserID)
	reg, err := connect.NewRegistry(&disconnectsDuringRefresh{Provider: rg.fake, run: func() {
		if err := grants.GrantConsent(ctx, b.UserID, "2026-12-17", nil); err != nil {
			t.Fatal(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	rg.conn.reg = reg
	for _, d := range due {
		rg.conn.refreshOne(ctx, d)
	}
	if !rg.fake.Called("refresh", a.ProviderUserID) || rg.fake.Called("refresh", b.ProviderUserID) {
		t.Fatal("only the first account's refresh token should have reached the provider")
	}
	if tokenSnapshot(t, rg, b.UserID) != beforeB {
		t.Fatal("the second account's claimed token row changed")
	}
	var access []byte
	if err := rg.pool.QueryRow(ctx, "SELECT access_enc FROM connection_tokens WHERE user_id=$1", a.UserID).Scan(&access); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(access, a.AccessEnc) {
		t.Fatal("the first account's refresh was not saved")
	}
}

func TestRefreshConsentChangesDuringProviderCall(t *testing.T) {
	for _, change := range []string{"narrower grant", "withdrawal", "withdrawal and same-policy regrant"} {
		t.Run(change, func(t *testing.T) {
			rg, grants, due := claimRefreshBatch(t, 1)
			d := due[0]
			ctx := t.Context()
			reg, err := connect.NewRegistry(&disconnectsDuringRefresh{Provider: rg.fake, run: func() {
				var err error
				switch change {
				case "narrower grant":
					err = grants.GrantConsent(ctx, d.UserID, "2026-12-17", nil)
				case "withdrawal", "withdrawal and same-policy regrant":
					err = grants.RevokeConsent(ctx, d.UserID)
					if err == nil && change == "withdrawal and same-policy regrant" {
						err = grants.GrantConsent(ctx, d.UserID, "2026-12-08", nil)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			rg.conn.reg = reg
			rg.conn.refreshOne(ctx, d)
			if !rg.fake.Called("refresh", d.ProviderUserID) {
				t.Fatal("the provider did not receive the admitted call")
			}
			var access, refresh []byte
			if err := rg.pool.QueryRow(ctx, `SELECT access_enc, refresh_enc FROM connection_tokens WHERE user_id=$1`, d.UserID).Scan(&access, &refresh); err != nil {
				t.Fatal(err)
			}
			for _, pair := range []struct{ before, after, ad []byte }{
				{d.AccessEnc, access, adAccess(d.Provider, d.UserID)},
				{d.RefreshEnc, refresh, adRefresh(d.Provider, d.UserID)},
			} {
				old, err1 := rg.conn.open(pair.before, pair.ad)
				next, err2 := rg.conn.open(pair.after, pair.ad)
				if err1 != nil || err2 != nil || next == "" || old == next {
					t.Fatal("lost the credential rotation after consent changed")
				}
			}
			if rows, err := rg.st.UserDeregistrations(ctx, d.UserID); err != nil || len(rows) != 0 {
				t.Fatalf("queued %d deregistrations after consent changed: %v", len(rows), err)
			}
		})
	}
}

func TestRefreshConsentChangedWithoutRotation(t *testing.T) {
	rg, grants, due := claimRefreshBatch(t, 1)
	d := due[0]
	ctx := t.Context()
	before := tokenSnapshot(t, rg, d.UserID)
	if err := grants.GrantConsent(ctx, d.UserID, "2026-12-23", nil); err != nil {
		t.Fatal(err)
	}
	result, err := rg.st.SaveRefresh(ctx, d, []byte("unused"), nil, time.Time{}, time.Time{})
	if err != nil || result != store.RefreshConsentChanged || tokenSnapshot(t, rg, d.UserID) != before {
		t.Fatal("saved an unrotated refresh under a different grant")
	}
}

type refusedRefreshConsent struct {
	connectStore
	err error
}

func (s refusedRefreshConsent) RefreshConsentCurrent(context.Context, uuid.UUID, string, int64) (bool, error) {
	return false, s.err
}

func TestRefreshConsentRefusalBeforeOpeningTokens(t *testing.T) {
	provider := fake.New("x")
	reg, err := connect.NewRegistry(provider)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, serving string
		err           error
	}{
		{"only Garmin named", "2026-12-23", nil},
		{"serving policy changed", "2026-12-17", nil},
		{"account grant changed", "2026-12-08", nil},
		{"consent lookup failed", "2026-12-08", errors.New("private database detail")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			c := connectAPI{beta: config.Beta{PrivacyPolicyVersion: tc.serving}, reg: reg,
				log: slog.New(slog.NewJSONHandler(&logs, nil))}
			if tc.serving == "2026-12-08" {
				c.st = refusedRefreshConsent{err: tc.err}
			}
			user := uuid.New()
			c.refreshOne(t.Context(), store.RefreshDue{UserID: user, Provider: "fake"})
			if len(provider.Calls()) != 0 || strings.Contains(logs.String(), user.String()) ||
				(tc.err != nil && strings.Contains(logs.String(), tc.err.Error())) {
				t.Fatal("consent refusal reached the provider or logged private details")
			}
		})
	}
}
