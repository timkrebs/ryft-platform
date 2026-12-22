package providertest

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"testing"

	"github.com/timkrebs/ryft/internal/connect"
)

// Run checks a full grant. code plays the browser at the provider's authorize URL.
func Run(t *testing.T, p connect.Provider, redirect string, code func(*url.URL) string, notice json.RawMessage) {
	t.Helper()
	ctx := t.Context()
	state, v := connect.NewState(), connect.NewVerifier()
	raw, err := p.AuthorizeURL(state, connect.Challenge(v), redirect)
	if err != nil || connect.CheckPKCE(raw, connect.Challenge(v)) != nil {
		t.Fatal("missing S256 challenge")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Query().Get("state") != state {
		t.Fatal("wrong state")
	}
	g, err := p.Exchange(ctx, code(u), v, redirect)
	if err != nil || g.ProviderUserID == "" || g.Access == "" || g.Refresh == "" || g.AccessExpires.IsZero() || g.RefreshDue.IsZero() || len(g.Permissions) == 0 {
		t.Fatal("incomplete exchange")
	}
	for _, required := range p.Required() {
		if !slices.Contains(g.Permissions, required) {
			t.Fatal("full grant lacks a required permission")
		}
	}
	if _, err := p.Exchange(ctx, "refused", v, redirect); !errors.Is(err, connect.ErrInvalidGrant) {
		t.Fatal("code refusal not recognized")
	}
	next, err := p.Refresh(ctx, g.Refresh)
	if err != nil || next.Access == "" || next.Refresh == "" || next.Refresh == g.Refresh {
		t.Fatal("refresh did not rotate")
	}
	next.ProviderUserID = g.ProviderUserID
	if err := p.Deregister(ctx, next); err != nil {
		t.Fatal("deregistration failed")
	}
	if err := p.Deregister(ctx, next); err != nil && !errors.Is(err, connect.ErrGone) {
		t.Fatal("repeat deregistration failed")
	}
	r, err := p.ParseRecord(connect.KindDeregistration, json.RawMessage(`{}`))
	if err != nil || len(r.Sleep)+len(r.Samples)+len(r.Permissions) != 0 {
		t.Fatal("invalid erasure notice")
	}
	r, err = p.ParseRecord(connect.KindPermissions, notice)
	if err != nil || !slices.Equal(r.Permissions, p.Required()) {
		t.Fatal("wrong permission list")
	}
	for _, kind := range []string{connect.KindDeregistration, connect.KindPermissions} {
		if !p.Covers(kind, nil) {
			t.Fatal("notice needs a data permission")
		}
	}
}
