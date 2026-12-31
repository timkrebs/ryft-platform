package scoring

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/testsupport/testdb"
)

// InventoryHRV is chooseHRV's pick (model 2026.12.5, D479) wherever the night alone decides it, under every history:
// a Garmin-only night is RMSSD from Garmin's summary, an SDNN-only night SDNN, a night of Garmin's 5-minute points
// only has no reading. A mixed night is left open, and chooseHRV indeed picks by the 30 days before.
func TestInventoryHRVIsChooseHRVs(t *testing.T) {
	garmin := connect.SourceName("garmin")
	value := map[string]float64{garmin: 37.5, "Apple Watch": 48.5, "Oura": 52.5, "": 43.5}
	start := time.Date(2026, 12, 26, 22, 30, 0, 0, time.UTC)
	end := start.Add(7 * time.Hour)
	summary := model.Sample{Type: model.SampleHRVRMSSD, Start: start, End: end, Source: garmin, Value: value[garmin]}
	point := func(source, typ string, n int) []model.Sample {
		var xs []model.Sample
		for i := range n {
			at := start.Add(time.Duration(i+1) * 5 * time.Minute)
			xs = append(xs, model.Sample{Type: typ, Start: at, End: at, Source: source, Value: value[source]})
		}
		return xs
	}
	// Garmin's points get a value of their own: a point read as a reading would show in the mean.
	points := point(garmin, model.SampleHRVRMSSD, 6)
	for i := range points {
		points[i].Value = 99.5
	}
	sdnn := point("Apple Watch", model.SampleHRVSDNN, 3)
	unnamed := point("", model.SampleHRVSDNN, 3)
	days := func(rm, sd int) []store.History {
		var h []store.History
		for range rm {
			h = append(h, store.History{HRV: ptrTo(40.0), HRVMetric: model.HRVRMSSD})
		}
		for range sd {
			h = append(h, store.History{HRV: ptrTo(50.0), HRVMetric: model.HRVSDNN})
		}
		return h
	}
	histories := map[string][]store.History{"none": nil, "rmssd more": days(4, 1), "sdnn more": days(1, 4), "tie": days(2, 2),
		"unlabelled": {{HRV: ptrTo(50.0)}}}
	for _, tc := range []struct {
		name        string
		sdnn, rmssd []model.Sample
		source      string
		metric      string
		decided     bool
	}{
		{"garmin only", nil, append([]model.Sample{summary}, points...), garmin, model.HRVRMSSD, true},
		{"sdnn only", sdnn, nil, "Apple Watch", model.HRVSDNN, true},
		{"unnamed SDNN only", unnamed, nil, "", model.HRVSDNN, true},
		{"unnamed mixed", unnamed, append([]model.Sample{summary}, points...), "", "", false},
		{"unnamed with Garmin points only", unnamed, points, "", model.HRVSDNN, true},
		{"points only", nil, points, "", "", true},
		{"other rmssd only", nil, point("Oura", model.SampleHRVRMSSD, 2), "Oura", model.HRVRMSSD, true},
		{"mixed", sdnn, append([]model.Sample{summary}, points...), "", "", false},
		{"mixed, points only", sdnn, points, "Apple Watch", model.HRVSDNN, true},
	} {
		source, metric, decided := InventoryHRV(tc.sdnn, tc.rmssd, nil)
		if source != tc.source || metric != tc.metric || decided != tc.decided {
			t.Fatalf("%s: inventory %q %q %v, want %q %q %v", tc.name, source, metric, decided, tc.source, tc.metric, tc.decided)
		}
		picked := map[string]bool{}
		for hname, hist := range histories {
			n := &overnight{}
			n.chooseHRV(tc.sdnn, tc.rmssd, hist)
			if n.hrv != nil {
				picked[n.hrvMetric] = true
			}
			if !decided {
				continue
			}
			switch {
			case metric == "" && n.hrv != nil:
				t.Errorf("%s, history %s: chooseHRV read %s, the inventory none", tc.name, hname, n.hrvMetric)
			case metric != "" && (n.hrv == nil || *n.hrv != value[source] || n.hrvMetric != metric):
				t.Errorf("%s, history %s: chooseHRV %v %s, the inventory %s %s", tc.name, hname, n.hrv != nil, n.hrvMetric, source, metric)
			}
		}
		if !decided && (!picked[model.HRVRMSSD] || !picked[model.HRVSDNN]) {
			t.Errorf("%s: open in the inventory, but chooseHRV picked %v under every history", tc.name, picked)
		}
	}
}

// OvernightSource is overnightMean's choice: each source reads one value of its own, so the mean names the source.
func TestOvernightSourceIsOvernightMeans(t *testing.T) {
	value := map[string]float64{"watch": 41, "ring": 52, "phone": 63, "": 74}
	of := func(pairs ...any) []model.Sample {
		var xs []model.Sample
		for i := 0; i < len(pairs); i += 2 {
			source, n := pairs[i].(string), pairs[i+1].(int)
			for range n {
				xs = append(xs, model.Sample{Source: source, Value: value[source]})
			}
		}
		return xs
	}
	zero := func(source string, n int) []model.Sample {
		xs := make([]model.Sample, n)
		for i := range xs {
			xs[i] = model.Sample{Source: source, Value: float64(-i)}
		}
		return xs
	}
	sets := map[string][]model.Sample{
		"one source":      of("watch", 3),
		"most readings":   of("watch", 3, "ring", 5),
		"tie":             of("watch", 2, "ring", 2, "phone", 2),
		"zeros outnumber": append(zero("watch", 9), of("ring", 2)...),
		"zeros only":      zero("watch", 3),
		"empty name":      of("", 2, "ring", 1),
		"none":            nil,
	}
	nights := []*string{nil, ptrTo("watch"), ptrTo("ring"), ptrTo("phone"), ptrTo(""), ptrTo("absent")}
	for name, xs := range sets {
		for _, night := range nights {
			got, found := OvernightSource(xs, night)
			mean := overnightMean(xs, night)
			switch {
			case mean == nil && found:
				t.Errorf("%s, night %v: source %q without a mean", name, deref2(night), got)
			case mean != nil && (!found || value[got] != *mean):
				t.Errorf("%s, night %v: source %q, mean %.1f", name, deref2(night), got, *mean)
			}
		}
	}
}

func deref2(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

// boundsTracer records the bounds of the engine's two overnight reads, SleepEndingBetween and SamplesBetween, as
// the database receives them. The Engine holds a *store.Store, so the stub is the connection's tracer.
type boundsTracer struct {
	mu      sync.Mutex
	sleep   [][2]time.Time
	samples map[string][][2]time.Time
}

func (b *boundsTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := func(i int) time.Time { t, _ := q.Args[i].(time.Time); return t }
	switch {
	case strings.Contains(q.SQL, "FROM sleep_segments") && strings.Contains(q.SQL, "end_at >= $2 AND end_at < $3") && len(q.Args) == 3:
		b.sleep = append(b.sleep, [2]time.Time{at(1), at(2)})
	case strings.Contains(q.SQL, "FROM samples") && strings.Contains(q.SQL, "type=$2 AND start_at >= $3 AND start_at < $4") && len(q.Args) == 4:
		typ, _ := q.Args[1].(string)
		b.samples[typ] = append(b.samples[typ], [2]time.Time{at(2), at(3)})
	}
	return ctx
}

func (*boundsTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (b *boundsTracer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sleep, b.samples = nil, map[string][][2]time.Time{}
}

func hasBounds(calls [][2]time.Time, from, to time.Time) bool {
	return slices.ContainsFunc(calls, func(c [2]time.Time) bool { return c[0].Equal(from) && c[1].Equal(to) })
}

// DayStart, OvernightSpan and OvernightOf are the engine's own reads: computeDay is run for nights in Europe/Berlin
// (over both clock changes of 2026, one starting at 23:30) and a day without a night, and the bounds loadNight sent
// to the database are compared with the inventory's (RYFT_TEST_POSTGRES_URL, like every engine test).
func TestInventoryReadsAreLoadNightsOnPostgres(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no zone data")
	}
	ctx := context.Background()
	root, err := db.Connect(ctx, admin, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	if err := db.EnsureServiceRoles(ctx, root); err != nil {
		t.Fatal(err)
	}
	_, dsn := testdb.Fresh(t, admin, "ryft_invengine")
	cfg, err := db.PoolConfig(dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	tr := &boundsTracer{}
	tr.reset()
	cfg.ConnConfig.Tracer = tr
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Seed(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	engine := NewEngine(st, quiet)
	engine.SetConsentMode(config.ModeOff)
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo("Europe/Berlin")}, nil); err != nil {
		t.Fatal(err)
	}
	nights := map[string][2]time.Time{
		"2026-03-29": {time.Date(2026, 3, 28, 23, 0, 0, 0, berlin), time.Date(2026, 3, 29, 7, 0, 0, 0, berlin)},
		"2026-10-25": {time.Date(2026, 10, 24, 23, 0, 0, 0, berlin), time.Date(2026, 10, 25, 7, 0, 0, 0, berlin)},
		"2026-12-27": {time.Date(2026, 12, 26, 23, 30, 0, 0, berlin), time.Date(2026, 12, 27, 6, 30, 0, 0, berlin)},
	}
	for _, n := range nights {
		if _, err := pool.Exec(ctx, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source) VALUES ($1,$2,$3,'asleep','watch')`,
			user, n[0], n[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, day := range []string{"2026-03-29", "2026-10-25", "2026-12-27", "2026-12-24"} {
		tr.reset()
		if _, err := engine.computeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
		d, err := DayStart(day, berlin)
		if err != nil {
			t.Fatal(err)
		}
		from, to := OvernightSpan(d)
		if !hasBounds(tr.sleep, from, to) {
			t.Fatalf("%s: loadNight read sleep %v, the inventory %v..%v", day, tr.sleep, from, to)
		}
		segs, err := st.SleepEndingBetween(ctx, user, from, to)
		if err != nil {
			t.Fatal(err)
		}
		wf, wt, src := OvernightOf(segs, d)
		if _, ok := nights[day]; ok != (src != nil) {
			t.Fatalf("%s: night source %v", day, src)
		}
		for _, typ := range []string{model.SampleHRVSDNN, model.SampleHRVRMSSD, model.SampleRespiratoryRate, model.SampleSpO2} {
			if !hasBounds(tr.samples[typ], wf, wt) {
				t.Errorf("%s %s: loadNight read %v, the inventory %v..%v", day, typ, tr.samples[typ], wf, wt)
			}
		}
	}
}
