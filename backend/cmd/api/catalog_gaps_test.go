package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/store"
)

var testGapSecret = bytes.Repeat([]byte{0x5a}, 32)

// gapCalls records what the api handed the database.
type gapCalls struct {
	got    []store.CatalogGap
	ctxErr []error         // the count's context at the call
	left   []time.Duration // what was left of its deadline
	out    string
	err    error
}

func (c *gapCalls) count(ctx context.Context, g store.CatalogGap) (string, error) {
	c.got = append(c.got, g)
	c.ctxErr = append(c.ctxErr, ctx.Err())
	left := time.Duration(-1)
	if dl, ok := ctx.Deadline(); ok {
		left = time.Until(dl)
	}
	c.left = append(c.left, left)
	return c.out, c.err
}

func gapMetric(result string) float64 {
	return testutil.ToFloat64(metrics.NutritionCatalogGaps.WithLabelValues(result))
}

// Off unless the key and the naming version are both set and the text in force names the counting: absent config
// builds nothing, and nothing is ever handed to the database.
func TestNewCatalogGapsIsOffWithoutEveryPrecondition(t *testing.T) {
	full := config.NutritionGaps{Key: testGapSecret, MinPolicyVersion: "2027-01-15"}
	for _, tc := range []struct {
		name   string
		cfg    config.NutritionGaps
		policy string
		on     bool
	}{
		{"nothing set", config.NutritionGaps{}, "2027-01-15", false},
		{"no key", config.NutritionGaps{MinPolicyVersion: "2027-01-15"}, "2027-01-15", false},
		{"no naming version", config.NutritionGaps{Key: testGapSecret}, "2027-01-15", false},
		{"the text in force is older", full, "2026-12-17", false},
		{"the naming text is in force", full, "2027-01-15", true},
		{"a later text is in force", full, "2027-03-01", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := &gapCalls{out: store.CatalogGapCounted}
			g, err := newCatalogGaps(tc.cfg, tc.policy, calls.count)
			if err != nil {
				t.Fatal(err)
			}
			if (g != nil) != tc.on {
				t.Fatalf("on = %v, want %v", g != nil, tc.on)
			}
			g.observe(t.Context(), uuid.New(), "04006040197012") // a nil counter is a no-op
			if want := map[bool]int{false: 0, true: 1}[tc.on]; len(calls.got) != want {
				t.Errorf("%d counts, want %d", len(calls.got), want)
			}
		})
	}
	if _, err := newCatalogGaps(config.NutritionGaps{Key: []byte("short"), MinPolicyVersion: "2027-01-15"}, "2027-01-15", nil); err == nil {
		t.Error("a short key was taken")
	}
}

// What reaches the database: the GTIN, the key's id and the account's slot under the key, the naming version, and the
// account for the database's consent check only. The same account is the same slot (counted once), another account
// is another slot; nothing depends on a session or a device. Restricted codes never reach it.
func TestCatalogGapObserveHandsTheSlotNotTheAccount(t *testing.T) {
	calls := &gapCalls{out: store.CatalogGapCounted}
	g, err := newCatalogGaps(config.NutritionGaps{Key: testGapSecret, MinPolicyVersion: "2027-01-15"}, "2027-01-15", calls.count)
	if err != nil {
		t.Fatal(err)
	}
	a, b := uuid.New(), uuid.New()
	counted, restricted := gapMetric("counted"), gapMetric("restricted")
	g.observe(t.Context(), a, "04006040197012")
	g.observe(t.Context(), a, "04006040197012")
	g.observe(t.Context(), b, "04006040197012")
	g.observe(t.Context(), a, "02917345001010") // variable measure: a weight or price, not a product
	if len(calls.got) != 3 {
		t.Fatalf("%d counts, want 3", len(calls.got))
	}
	if d := gapMetric("counted") - counted; d != 3 {
		t.Errorf("counted rose by %v", d)
	}
	if d := gapMetric("restricted") - restricted; d != 1 {
		t.Errorf("restricted rose by %v", d)
	}
	first, again, other := calls.got[0], calls.got[1], calls.got[2]
	if first.User != a || first.GTIN != "04006040197012" || first.MinPolicyVersion != "2027-01-15" || len(first.KeyID) != 8 {
		t.Errorf("first count %+v", first)
	}
	if first.Register != again.Register || first.Rank != again.Rank {
		t.Error("the same account moved slot")
	}
	if wantR, wantK := g.key.Slot(b); other.Register != wantR || other.Rank != wantK || other.User != b {
		t.Errorf("the second account's slot %+v", other)
	}
	if !bytes.Equal(first.KeyID, other.KeyID) {
		t.Error("one key, two ids")
	}
}

// The count has its own short deadline and outlives the request's cancellation; a failure or an unknown answer is
// the metric's error and nothing else (no panic, no log, the caller's response untouched).
func TestCatalogGapObserveFailsQuietly(t *testing.T) {
	calls := &gapCalls{err: errors.New(`ERROR: value "04006040197012" for user 6f1d…`)}
	g, err := newCatalogGaps(config.NutritionGaps{Key: testGapSecret, MinPolicyVersion: "2027-01-15"}, "2027-01-15", calls.count)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := gapMetric("error")
	g.observe(ctx, uuid.New(), "04006040197012")
	calls.err, calls.out = nil, "surprise"
	g.observe(t.Context(), uuid.New(), "04006040197012")
	for _, outcome := range []string{store.CatalogGapOff, store.CatalogGapNoConsent} {
		calls.out = outcome
		b := gapMetric(outcome)
		g.observe(t.Context(), uuid.New(), "04006040197012")
		if d := gapMetric(outcome) - b; d != 1 {
			t.Errorf("%s rose by %v", outcome, d)
		}
	}
	if d := gapMetric("error") - before; d != 2 {
		t.Errorf("error rose by %v, want 2", d)
	}
	if calls.ctxErr[0] != nil {
		t.Error("the request's cancellation reached the count")
	}
	if calls.left[0] <= 0 || calls.left[0] > gapCountBudget {
		t.Errorf("the count had %v of its deadline", calls.left[0])
	}
}

// The retention step says how many rows went and nothing else; its error names no value.
func TestPurgeCatalogGapsStep(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	if err := purgeCatalogGaps(t.Context(), func(context.Context) (int, error) { return 0, nil }, log); err != nil || logs.Len() != 0 {
		t.Fatalf("an empty purge: %v %q", err, logs.String())
	}
	if err := purgeCatalogGaps(t.Context(), func(context.Context) (int, error) { return 4, nil }, log); err != nil ||
		!strings.Contains(logs.String(), `"rows":4`) {
		t.Fatalf("a purge of 4: %v %q", err, logs.String())
	}
	err := purgeCatalogGaps(t.Context(), func(context.Context) (int, error) { return 0, errors.New("pq: 04006040197012") }, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err == nil || strings.Contains(err.Error(), "04006040197012") {
		t.Errorf("the purge error %v", err)
	}
}

// The tick runs the retention step under its name when it is wired.
func TestTickRunsCatalogGapRetention(t *testing.T) {
	ran := false
	for _, s := range (tickSteps{gapRetention: func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("no database budget")
		}
		ran = true
		return nil
	}}).ticks() {
		if s.Name == "catalog gap retention" {
			if err := s.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !ran {
		t.Error("no catalog gap retention step")
	}
}
