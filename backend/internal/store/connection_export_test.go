package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The connection export (D466). The Postgres tests are opt-in like the rest of the package; the cursor and the
// record key run everywhere.

// exportAll pages the account's export at limit until next_after is nil and returns every page.
func exportAll(t *testing.T, st *Store, user uuid.UUID, provider string, limit int) []ConnectionExport {
	t.Helper()
	var pages []ConnectionExport
	after := ""
	for i := 0; ; i++ {
		if i > 1000 {
			t.Fatal("the export does not end")
		}
		p, err := st.ExportConnection(context.Background(), user, provider, after, limit)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if n := len(p.Sleep) + len(p.Samples); n > limit {
			t.Fatalf("page %d holds %d records, limit %d", i, n, limit)
		}
		pages = append(pages, p)
		if p.NextAfter == nil {
			return pages
		}
		after = *p.NextAfter
	}
}

// exportKeys are the records of the pages, in stream order: kind, start, and what tells rows apart.
func exportKeys(pages []ConnectionExport) []string {
	var out []string
	for _, p := range pages {
		// One page holds its records in two lists; merge them back into the stream order to check it.
		i, j := 0, 0
		for i < len(p.Sleep) || j < len(p.Samples) {
			if j >= len(p.Samples) || (i < len(p.Sleep) && !p.Samples[j].Start.Before(p.Sleep[i].Start)) {
				s := p.Sleep[i]
				out = append(out, fmt.Sprintf("%s 0 %s %s", s.Start.Format(time.RFC3339), s.Stage, s.End.Format(time.RFC3339)))
				i++
				continue
			}
			s := p.Samples[j]
			out = append(out, fmt.Sprintf("%s 1 %s %v", s.Start.Format(time.RFC3339), s.Type, s.Value))
			j++
		}
	}
	return out
}

func insertExportRows(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, vendor, origin string, sleep, samples int, base time.Time) {
	t.Helper()
	ctx := context.Background()
	source := connect.SourceName(vendor)
	if origin != "direct" {
		source = "com.example.health"
	}
	stages := []string{"core", "deep", "rem", "awake", "asleep", "inbed"}
	for i := range sleep {
		// Every second segment starts with a sample at the same instant: the stream puts the segment first.
		at := base.Add(time.Duration(i/2) * 10 * time.Minute)
		if _, err := pool.Exec(ctx, `INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source, origin, vendor, record_id, record_state)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'sleep:night-1','final')`, user, at, at.Add(time.Duration(i+1)*time.Minute), stages[i%len(stages)], source, origin, vendor); err != nil {
			t.Fatal(err)
		}
	}
	for i := range samples {
		at := base.Add(time.Duration(i) * 5 * time.Minute)
		if _, err := pool.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source, origin, vendor, record_id)
			VALUES ($1,'hrv_rmssd',$2,$2,$3,'ms',$4,$5,$6,'hrv:hrv-1')`, user, at, float64(30+i), source, origin, vendor); err != nil {
			t.Fatal(err)
		}
	}
}

// Only the caller's direct rows of that provider: another account's direct rows, the caller's Apple Health rows of
// the same vendor and another provider's direct rows never appear.
func TestExportConnectionOwnRowsOnly(t *testing.T) {
	st, pool := testStore(t)
	u, v := newAccount(t, st), newAccount(t, st)
	connectAs(t, st, u, "p1")
	connectAs(t, st, v, "p2")
	night := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)
	pushNight(t, st, pool, u, "p1", "n", night)
	pushNight(t, st, pool, v, "p2", "n", night)
	insertExportRows(t, pool, u, testProvider, "healthkit", 3, 3, night) // the same vendor through Apple Health
	insertExportRows(t, pool, u, "other", "direct", 2, 2, night)         // another provider's direct rows
	pages := exportAll(t, st, u, testProvider, model.ConnectionExportDefaultLimit)
	if len(pages) != 1 {
		t.Fatalf("%d pages, want 1", len(pages))
	}
	p := pages[0]
	if p.Connection == nil || p.Connection.Provider != testProvider || p.Connection.Status != model.ConnectionConnected ||
		p.Connection.ProviderUserID == nil || *p.Connection.ProviderUserID != "p1" {
		t.Fatalf("connection %+v", p.Connection)
	}
	if len(p.Sleep) != 2 || len(p.Samples) != 1 {
		t.Fatalf("%d sleep segments and %d samples, want pushNight's 2 and 1", len(p.Sleep), len(p.Samples))
	}
	s := p.Sleep[0]
	if s.Stage != "core" || !s.Start.Equal(night) || s.RecordState == nil || *s.RecordState != model.RecordFinal ||
		s.RecordKind == nil || *s.RecordKind != connect.KindSleep || s.RecordID == nil || *s.RecordID != "p1n"+connect.KindSleep {
		t.Fatalf("sleep segment %+v", s)
	}
	m := p.Samples[0]
	if m.Type != model.SampleHRVRMSSD || m.Value != 48 || m.Unit != "ms" || m.RecordKind == nil || *m.RecordKind != connect.KindHRV ||
		m.RecordID == nil || *m.RecordID != "p1n"+connect.KindHRV {
		t.Fatalf("sample %+v", m)
	}
	// The other account's export holds its own rows and its own entry, never u's.
	q := exportAll(t, st, v, testProvider, model.ConnectionExportDefaultLimit)[0]
	if q.Connection == nil || *q.Connection.ProviderUserID != "p2" || len(q.Sleep) != 2 || *q.Sleep[0].RecordID != "p2n"+connect.KindSleep {
		t.Fatalf("v's export %+v", q)
	}
}

// Paging with a small limit returns every record once, in the stream order (start, sleep before samples, id), and
// the page count follows the limit.
func TestExportConnectionPagesEveryRowOnce(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	base := time.Now().Add(-20 * time.Hour).UTC().Truncate(time.Second)
	insertExportRows(t, pool, u, testProvider, "direct", 9, 11, base)
	insertExportRows(t, pool, newAccount(t, st), testProvider, "direct", 4, 4, base)
	whole := exportKeys(exportAll(t, st, u, testProvider, model.ConnectionExportMaxLimit))
	if len(whole) != 20 {
		t.Fatalf("%d records, want 20", len(whole))
	}
	for _, limit := range []int{1, 2, 3, 7, 19, 20, 21} {
		pages := exportAll(t, st, u, testProvider, limit)
		got := exportKeys(pages)
		if fmt.Sprint(got) != fmt.Sprint(whole) {
			t.Fatalf("limit %d: %v\nwant %v", limit, got, whole)
		}
		if want := (20 + limit - 1) / limit; len(pages) != want && len(pages) != want+1 {
			t.Fatalf("limit %d: %d pages, want %d (or one more, empty)", limit, len(pages), want)
		}
		for _, p := range pages {
			if p.Connection == nil {
				t.Fatalf("limit %d: a page without the connection", limit)
			}
		}
	}
	seen := map[string]bool{}
	for i, k := range whole {
		if seen[k] {
			t.Fatalf("record %d appears twice: %s", i, k)
		}
		seen[k] = true
		// The start and the kind (the first 22 characters) never go back; within them the row id orders.
		if i > 0 && k[:22] < whole[i-1][:22] {
			t.Fatalf("out of stream order at %d: %s after %s", i, k, whole[i-1])
		}
	}
}

// After a disconnect, a removal at the provider and the account's deletion, the export is empty lists, never an
// error; the entry is null when there is none and revoked while the provider's removal is listed.
func TestExportConnectionAfterTheConnectionEnds(t *testing.T) {
	night := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)
	empty := func(t *testing.T, p ConnectionExport) {
		t.Helper()
		if len(p.Sleep)+len(p.Samples) != 0 || p.NextAfter != nil || p.Sleep == nil || p.Samples == nil {
			t.Fatalf("not empty lists on the last page: %+v", p)
		}
	}
	t.Run("disconnect", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		if _, err := st.Disconnect(context.Background(), u, testProvider, nil); err != nil {
			t.Fatal(err)
		}
		pages := exportAll(t, st, u, testProvider, 1)
		if len(pages) != 1 || pages[0].Connection != nil {
			t.Fatalf("after a disconnect: %+v", pages)
		}
		empty(t, pages[0])
	})
	t.Run("removed at the provider", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		store1(t, st, item("deregistration", "d", "p1", 1, `{}`))
		if _, err := st.ApplyDeregistration(context.Background(), inboxID(t, pool, "deregistration", "d"), 1, u, testProvider, policy, model.ConnectGate{Policy: policy}, nil); err != nil {
			t.Fatal(err)
		}
		p := exportAll(t, st, u, testProvider, 5)[0]
		if p.Connection == nil || p.Connection.Status != model.ConnectionRevoked || p.Connection.ProviderUserID != nil || len(p.Connection.Permissions) != 0 {
			t.Fatalf("a revoked entry: %+v", p.Connection)
		}
		empty(t, p)
	})
	t.Run("account deleted", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		pushNight(t, st, pool, u, "p1", "n", night)
		if err := st.DeleteUser(context.Background(), u); err != nil {
			t.Fatal(err)
		}
		pages := exportAll(t, st, u, testProvider, 1)
		if len(pages) != 1 || pages[0].Connection != nil {
			t.Fatalf("after the account's erasure: %+v", pages)
		}
		empty(t, pages[0])
	})
	t.Run("connected without data", func(t *testing.T) {
		st, _ := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		p := exportAll(t, st, u, testProvider, model.ConnectionExportDefaultLimit)[0]
		if p.Connection == nil || p.Connection.Status != model.ConnectionConnected || p.Connection.LastDataAt != nil {
			t.Fatalf("entry %+v", p.Connection)
		}
		empty(t, p)
	})
	t.Run("never connected", func(t *testing.T) {
		st, _ := testStore(t)
		p := exportAll(t, st, newAccount(t, st), testProvider, model.ConnectionExportDefaultLimit)[0]
		if p.Connection != nil {
			t.Fatalf("entry %+v", p.Connection)
		}
		empty(t, p)
	})
}

// A cursor is the account's and the provider's: another account's or provider's is refused, as are a bad limit and
// a malformed cursor; a cursor past the last record gives an empty last page.
func TestExportConnectionRefusesForeignCursors(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u, v := newAccount(t, st), newAccount(t, st)
	connectAs(t, st, u, "p1")
	insertExportRows(t, pool, u, testProvider, "direct", 2, 2, time.Now().Add(-5*time.Hour).UTC().Truncate(time.Second))
	p, err := st.ExportConnection(ctx, u, testProvider, "", 1)
	if err != nil || p.NextAfter == nil {
		t.Fatalf("first page %+v %v", p, err)
	}
	for name, call := range map[string]func() error{
		"another account":  func() error { _, err := st.ExportConnection(ctx, v, testProvider, *p.NextAfter, 1); return err },
		"another provider": func() error { _, err := st.ExportConnection(ctx, u, "other", *p.NextAfter, 1); return err },
		"limit 0":          func() error { _, err := st.ExportConnection(ctx, u, testProvider, "", 0); return err },
		"limit 5001":       func() error { _, err := st.ExportConnection(ctx, u, testProvider, "", 5001); return err },
		"garbage":          func() error { _, err := st.ExportConnection(ctx, u, testProvider, "not-a-cursor", 1); return err },
	} {
		if !errors.Is(call(), ErrConnectionExportInvalid) {
			t.Errorf("%s: not refused", name)
		}
	}
}

func TestExportCursorRoundTrip(t *testing.T) {
	u, v := uuid.New(), uuid.New()
	at := time.Date(2026, 12, 3, 22, 41, 0, 123456000, time.UTC)
	c := exportCursor{start: at, kind: exportKindSample, id: 912345}
	raw := c.encode(u, "garmin")
	got, err := parseExportCursor(raw, u, "garmin")
	if err != nil || !got.start.Equal(at) || got.kind != c.kind || got.id != c.id {
		t.Fatalf("round trip %+v %v", got, err)
	}
	for name, bad := range map[string]func() error{
		"other account":  func() error { _, err := parseExportCursor(raw, v, "garmin"); return err },
		"other provider": func() error { _, err := parseExportCursor(raw, u, "suunto"); return err },
		"truncated":      func() error { _, err := parseExportCursor(raw[1:], u, "garmin"); return err },
		"padded":         func() error { _, err := parseExportCursor(raw+"=", u, "garmin"); return err },
		"bad kind": func() error {
			_, err := parseExportCursor(exportCursor{start: at, kind: 2, id: 1}.encode(u, "garmin"), u, "garmin")
			return err
		},
		"zero id": func() error {
			_, err := parseExportCursor(exportCursor{start: at, id: 0}.encode(u, "garmin"), u, "garmin")
			return err
		},
	} {
		if !errors.Is(bad(), ErrConnectionExportInvalid) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSplitRecordKey(t *testing.T) {
	for _, c := range []struct {
		in         *string
		kind, id   string
		kNil, iNil bool
	}{
		{in: nil, kNil: true, iNil: true},
		{in: new(""), kNil: true, iNil: true},
		{in: new("sleep:n-0c4e81f2"), kind: "sleep", id: "n-0c4e81f2"},
		{in: new("hrv:a:b"), kind: "hrv", id: "a:b"},
		{in: new("legacy"), kNil: true, id: "legacy"},
		{in: new("daily:"), kind: "daily", iNil: true},
	} {
		k, id := splitRecordKey(c.in)
		if (k == nil) != c.kNil || (id == nil) != c.iNil || (k != nil && *k != c.kind) || (id != nil && *id != c.id) {
			t.Errorf("%v: kind %v id %v", c.in, k, id)
		}
	}
}
