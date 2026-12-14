package store

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestQuoteTable(t *testing.T) {
	for name := range dynamicTables {
		got, err := quoteTable(name)
		if err != nil || got != `"`+name+`"` {
			t.Errorf("quoteTable(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "nope", "samples; DROP TABLE users", `samples"`, "public.samples", "Samples", "users"} {
		if got, err := quoteTable(name); err == nil || got != "" {
			t.Errorf("quoteTable(%q) = %q, %v; want an error", name, got, err)
		}
	}
}

func TestQuoteIdentEscapes(t *testing.T) {
	if got := quoteIdent(`a"b`); got != `"a""b"` {
		t.Errorf("quoteIdent = %s", got)
	}
}

// An unknown table must fail before any SQL is built or run. The transaction is
// nil: a query would panic, so a returned error proves it was never touched.
func TestDynamicSQLRefusesUnknownTable(t *testing.T) {
	ctx := context.Background()
	m := merger{ctx: ctx, from: uuid.New(), to: uuid.New()}
	const bad = "users; DROP TABLE users"

	if _, err := m.move(bad, "true", "rule"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("move: err = %v", err)
	}
	if _, err := m.copyRows(bad, "true"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("copyRows: err = %v", err)
	}
	if _, err := m.columns(bad); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("columns: err = %v", err)
	}
	if _, _, err := owner(ctx, nil, bad, uuid.New()); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("owner: err = %v", err)
	}
}

func TestPlusLinksRefusesUnknownFilter(t *testing.T) {
	// A nil reader would panic if the query ran.
	if _, err := plusLinks(context.Background(), nil, plusLinkFilter(0)); err == nil {
		t.Error("filter 0: want an error")
	}
	if _, err := plusLinks(context.Background(), nil, plusLinkFilter(99)); err == nil {
		t.Error("filter 99: want an error")
	}
	for _, f := range []plusLinkFilter{plusLinksPending, plusLinksOpenForUser} {
		if q, ok := f.sql(); !ok || !strings.HasPrefix(q, "WHERE ") {
			t.Errorf("filter %d: %q, %v", f, q, ok)
		}
	}
}
