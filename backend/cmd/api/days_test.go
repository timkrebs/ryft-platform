package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestDaysFitnessTiles(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	ctx := context.Background()
	// first is day − 7: the 7-day change compares with a day that has a stored score (Codex round 2 on #271, finding 2).
	const first, day, unscored = "2026-11-20", "2026-11-27", "2026-11-28"
	const zone = "Europe/Berlin"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	account := func() model.User {
		t.Helper()
		u, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		u, err = st.UpdateUser(ctx, u.ID, model.UserPatch{TZ: ptr(zone)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	own, other := account(), account()
	// The derived tiles need a grant to a policy that covers them (Codex round 1 on #271, finding 7).
	// The grant is a real row: UpsertDailyScore keeps active_min only while ScoreRow.ActiveGrant is the current consent.
	own.Consent = grantConsentTo(t, st, own.ID, "2026-11-28")
	for _, date := range []string{first, day} {
		row := model.DailyScore{Day: date, State: model.StateCalibrating, ActiveMin: ptr(24), ModelVersion: ptr(scoring.ModelVersion)}
		if _, err := st.UpsertDailyScore(ctx, own.ID, store.ScoreRow{DailyScore: row, ActiveGrant: own.Consent}); err != nil {
			t.Fatal(err)
		}
	}
	sample := func(typ, unit, wall string, value float64) model.Sample {
		t.Helper()
		at, err := time.ParseInLocation("2006-01-02 15:04", wall, loc)
		if err != nil {
			t.Fatal(err)
		}
		return model.Sample{Type: typ, Start: at, End: at, Value: value, Unit: unit, Source: "Watch"}
	}
	vo2 := func(wall string, value float64) model.Sample {
		return sample(model.SampleVO2Max, "ml/kg/min", wall, value)
	}
	hrr := func(wall string, value float64) model.Sample {
		return sample(model.SampleHeartRateRecovery, "bpm", wall, value)
	}
	newest := vo2(day+" 23:50", 48.04)
	if _, err := st.UpsertSamples(ctx, own.ID, []model.Sample{
		vo2(first+" 16:00", 45.46), hrr(day+" 09:00", 31.3), hrr(day+" 23:50", 33.95),
		vo2(unscored+" 00:00", 62), hrr(unscored+" 00:00", 82),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSamples(ctx, other.ID, []model.Sample{vo2(day+" 23:55", 60), hrr(day+" 23:55", 90)}); err != nil {
		t.Fatal(err)
	}

	h := &handler{st: st}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days", h.days)
	mux.HandleFunc("GET /v1/days/{day}", h.day)
	get := func(path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, path, nil), own))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var detail model.DayDetail
	get("/v1/days/"+day, &detail)
	if detail.Score.VO2Max == nil || *detail.Score.VO2Max != 45.5 || detail.Score.VO2MaxDelta7D != nil {
		t.Fatalf("before the late reading: want VO2 max 45.5 and no delta, got %+v", detail.Score)
	}
	if _, err := st.UpsertSamples(ctx, own.ID, []model.Sample{newest}); err != nil {
		t.Fatal(err)
	}
	checkScore := func(score model.DailyScore) {
		t.Helper()
		if score.Day != day || score.VO2Max == nil || *score.VO2Max != 48 || score.VO2MaxDelta7D == nil || *score.VO2MaxDelta7D != 2.5 || // 48.0 − 45.5, as shown (finding 10)
			score.HRRBpm == nil || *score.HRRBpm != 32.6 || score.ActiveMin == nil || *score.ActiveMin != 24 {
			t.Errorf("want the caller's fitness tiles on %s, got %+v", day, score)
		}
	}
	var rows []model.DailyScore
	get("/v1/days?from="+first+"&to="+unscored, &rows)
	if len(rows) != 2 || rows[0].Day != first || rows[0].VO2Max == nil || *rows[0].VO2Max != 45.5 || rows[0].HRRBpm != nil {
		t.Fatalf("want two stored rows with only the older reading on the first day, got %+v", rows)
	}
	checkScore(rows[1])
	get("/v1/days/"+day, &detail)
	checkScore(detail.Score)
	get("/v1/days/"+unscored, &detail)
	if detail.Score.Day != unscored || detail.Score.VO2Max != nil || detail.Score.VO2MaxDelta7D != nil || detail.Score.HRRBpm != nil || detail.Score.ActiveMin != nil {
		t.Errorf("want null fitness tiles on the unscored placeholder, got %+v", detail.Score)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM samples WHERE user_id=$1 AND start_at=$2`, own.ID, newest.Start); err != nil {
		t.Fatal(err)
	}
	get("/v1/days/"+day, &detail)
	if detail.Score.VO2Max == nil || *detail.Score.VO2Max != 45.5 || detail.Score.VO2MaxDelta7D != nil ||
		detail.Score.HRRBpm == nil || *detail.Score.HRRBpm != 31.3 {
		t.Errorf("want the remaining readings after deletion, got %+v", detail.Score)
	}
}

// TestDaysFitnessTilesHRRDayAndRounding pins the architect's review of #305, findings 2 and 3, through PostgreSQL and
// both day routes. America/Santiago springs forward at 00:00 on 2026-09-06: the day starts at the transition, so it
// serves the 60 bpm at 23:30 on 09-06, not the 20 bpm at 23:30 on 09-05 (the window ran 23:00 to 23:00). On 09-07,
// 19.8, 18.0, 18.3 and 18.1 average to 18.55 and round half away from zero to 18.6; avg(double precision) gave
// 18.549999999999997 and 18.5.
func TestDaysFitnessTilesHRRDayAndRounding(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	ctx := context.Background()
	const zone = "America/Santiago"
	const previous, skipped, next, half, edges = "2026-09-05", "2026-09-06", "2026-09-07", "2026-09-08", "2026-09-09"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if u, err = st.UpdateUser(ctx, u.ID, model.UserPatch{TZ: ptr(zone)}, nil); err != nil {
		t.Fatal(err)
	}
	u.Consent = grantConsentTo(t, st, u.ID, "2026-11-28")
	for _, date := range []string{previous, skipped, next, half, edges} {
		row := model.DailyScore{Day: date, State: model.StateCalibrating, ModelVersion: ptr(scoring.ModelVersion)}
		if _, err := st.UpsertDailyScore(ctx, u.ID, store.ScoreRow{DailyScore: row, ActiveGrant: u.Consent}); err != nil {
			t.Fatal(err)
		}
	}
	hrr := func(wall string, value float64) model.Sample {
		t.Helper()
		at, err := time.ParseInLocation("2006-01-02 15:04", wall, loc)
		if err != nil {
			t.Fatal(err)
		}
		return model.Sample{Type: model.SampleHeartRateRecovery, Start: at, End: at, Value: value, Unit: "bpm", Source: "Watch"}
	}
	readings := []model.Sample{
		hrr("2026-09-05 23:30", 20), hrr("2026-09-06 23:30", 60),
		hrr(next+" 08:00", 19.8), hrr(next+" 09:00", 18.0), hrr(next+" 10:00", 18.3), hrr(next+" 11:00", 18.1),
	}
	// One 11 and nineteen 10s average to 10.05 and round once to 10.1.
	for i := range 20 {
		value := 10.0
		if i == 0 {
			value = 11
		}
		readings = append(readings, hrr(fmt.Sprintf("%s 08:%02d", half, i), value))
	}
	// The plausible range is inclusive (scoring.HRRBounds, 0–120 bpm, D312): 0 and 120 count, 121 is ignored, so
	// the mean is 60 (it was TestHRRMeanCountsZero's case before HRRMean went, D352).
	readings = append(readings, hrr(edges+" 08:00", 0), hrr(edges+" 09:00", 120), hrr(edges+" 10:00", 121))
	if _, err := st.UpsertSamples(ctx, u.ID, readings); err != nil {
		t.Fatal(err)
	}

	h := &handler{st: st}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days", h.days)
	mux.HandleFunc("GET /v1/days/{day}", h.day)
	get := func(path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, path, nil), u))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	check := func(route, day string, got *float64, want float64) {
		t.Helper()
		if got == nil {
			t.Errorf("%s, %s: hrr_bpm null, want %v", route, day, want)
		} else if *got != want {
			t.Errorf("%s, %s: hrr_bpm %v, want %v", route, day, *got, want)
		}
	}
	var rows []model.DailyScore
	get("/v1/days?from="+previous+"&to="+edges, &rows)
	if len(rows) != 5 {
		t.Fatalf("want five stored rows, got %+v", rows)
	}
	for i, want := range []float64{20, 60, 18.6, 10.1, 60} {
		day := []string{previous, skipped, next, half, edges}[i]
		if rows[i].Day != day {
			t.Fatalf("day = %s, want %s", rows[i].Day, day)
		}
		check("/v1/days", day, rows[i].HRRBpm, want)
		var detail model.DayDetail
		get("/v1/days/"+day, &detail)
		check("/v1/days/{day}", day, detail.Score.HRRBpm, want)
	}
}

// grantConsentTo records a real grant to the policy version and returns the account's current consent as the
// handlers read it (its id is what ScoreRow.ActiveGrant is compared by).
func grantConsentTo(t *testing.T, st *store.Store, user uuid.UUID, version string) *model.Consent {
	t.Helper()
	ctx := context.Background()
	if err := st.GrantConsent(ctx, user, version, nil); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil || u.Consent == nil {
		t.Fatalf("current consent after a grant to %s: %v", version, err)
	}
	return u.Consent
}

// fitnessDay is one stored day (Berlin) with a VO₂ max reading a week before and on the day, a recovery reading and
// stored active time (24 minutes, stored under a real grant to 2026-11-28, which own carries as its Consent), and a
// handler serving both day routes; get reads a route as the given user. The day a week before (2026-11-20, the one
// the reading of 2026-11-19 is shown on) has a stored score only when weekAgoScored. consentTo changes the
// account's real consent and returns the current one: a policy version grants it, "" withdraws (nil); it leaves
// the stored scores as they are. A non-nil tracer sees every statement the handler sends (its own pool; the seeding
// and consentTo do not go through it).
func fitnessDay(t *testing.T, modelVersion string, weekAgoScored bool, tracer pgx.QueryTracer) (own model.User, day string, get func(u model.User, path string, out any), consentTo func(version string) *model.Consent) {
	t.Helper()
	return fitnessDayOn(t, testPool(t), logx.NewWriter(io.Discard, "api", slog.LevelDebug), modelVersion, weekAgoScored, tracer)
}

// fitnessDayOn is fitnessDay on the caller's pool, with the handler logging to log.
func fitnessDayOn(t *testing.T, pool *pgxpool.Pool, log *slog.Logger, modelVersion string, weekAgoScored bool, tracer pgx.QueryTracer) (own model.User, day string, get func(u model.User, path string, out any), consentTo func(version string) *model.Consent) {
	t.Helper()
	st := store.New(pool)
	ctx := context.Background()
	const zone = "Europe/Berlin"
	day = "2026-11-27"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	own, err = st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if own, err = st.UpdateUser(ctx, own.ID, model.UserPatch{TZ: ptr(zone)}, nil); err != nil {
		t.Fatal(err)
	}
	own.Consent = grantConsentTo(t, st, own.ID, "2026-11-28")
	row := model.DailyScore{Day: day, State: model.StateCalibrating, ActiveMin: ptr(24), ModelVersion: ptr(modelVersion)}
	if _, err := st.UpsertDailyScore(ctx, own.ID, store.ScoreRow{DailyScore: row, ActiveGrant: own.Consent}); err != nil {
		t.Fatal(err)
	}
	if weekAgoScored {
		weekAgo := model.DailyScore{Day: "2026-11-20", State: model.StateCalibrating, ModelVersion: ptr(modelVersion)}
		if _, err := st.UpsertDailyScore(ctx, own.ID, store.ScoreRow{DailyScore: weekAgo, ActiveGrant: own.Consent}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(wall string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", wall, loc)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if _, err := st.UpsertSamples(ctx, own.ID, []model.Sample{
		{Type: model.SampleVO2Max, Start: at("2026-11-19 12:00"), End: at("2026-11-19 12:00"), Value: 46, Unit: "ml/kg/min", Source: "Watch"},
		{Type: model.SampleVO2Max, Start: at(day + " 12:00"), End: at(day + " 12:00"), Value: 48, Unit: "ml/kg/min", Source: "Watch"},
		{Type: model.SampleHeartRateRecovery, Start: at(day + " 18:00"), End: at(day + " 18:00"), Value: 31, Unit: "bpm", Source: "Watch"},
	}); err != nil {
		t.Fatal(err)
	}
	h := &handler{st: st, log: log}
	if tracer != nil {
		cfg := pool.Config().Copy()
		cfg.ConnConfig.Tracer = tracer
		traced, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(traced.Close)
		h.st = store.New(traced)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days", h.days)
	mux.HandleFunc("GET /v1/days/{day}", h.day)
	get = func(u model.User, path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, path, nil), u))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	consentTo = func(version string) *model.Consent {
		t.Helper()
		if version == "" {
			if err := st.RevokeConsent(ctx, own.ID); err != nil {
				t.Fatal(err)
			}
			return nil
		}
		return grantConsentTo(t, st, own.ID, version)
	}
	return own, day, get, consentTo
}

// fitnessScores reads the day through both routes.
func fitnessScores(t *testing.T, get func(model.User, string, any), u model.User, day string) map[string]model.DailyScore {
	t.Helper()
	var rows []model.DailyScore
	get(u, "/v1/days?from="+day+"&to="+day, &rows)
	if len(rows) != 1 {
		t.Fatalf("GET /v1/days: %d rows, want 1", len(rows))
	}
	var detail model.DayDetail
	get(u, "/v1/days/"+day, &detail)
	return map[string]model.DailyScore{"GET /v1/days": rows[0], "GET /v1/days/{day}": detail.Score}
}

// VO₂ max, its 7-day change, recovery and active time are served only under an active grant to a policy version that
// covers them (model.NamesProfileBody, the list ingest's Fitness gate reads), whatever CONSENT_ENFORCE says (Codex
// round 1 on #271, finding 7; round 2, finding 1: the privacy policy lists the VO₂ tile and its change as computed).
func TestDaysFitnessTilesNeedACoveringGrant(t *testing.T) {
	own, day, get, consentTo := fitnessDay(t, scoring.ModelVersion, true, nil)
	for _, c := range []struct {
		name    string
		version string // the account's real consent for the case: a policy version, "" for a withdrawal
		served  bool
	}{
		{"covering grant", "2026-11-28", true},
		{"withdrawn", "", false},
		{"grant to a version that does not cover them", "2026-11-26", false},
	} {
		u := own
		u.Consent = consentTo(c.version)
		for route, s := range fitnessScores(t, get, u, day) {
			if !c.served {
				if s.VO2Max != nil || s.VO2MaxDelta7D != nil || s.HRRBpm != nil || s.ActiveMin != nil {
					t.Errorf("%s, %s: want vo2max, vo2max_delta_7d, hrr_bpm and active_min null, got %v, %v, %v, %v",
						c.name, route, s.VO2Max, s.VO2MaxDelta7D, s.HRRBpm, s.ActiveMin)
				}
				continue
			}
			if s.VO2Max == nil || *s.VO2Max != 48 {
				t.Errorf("%s, %s: vo2max %v, want 48", c.name, route, s.VO2Max)
			}
			if s.VO2MaxDelta7D == nil || *s.VO2MaxDelta7D != 2 || s.HRRBpm == nil || *s.HRRBpm != 31 || s.ActiveMin == nil || *s.ActiveMin != 24 {
				t.Errorf("%s, %s: want 2, 31 and 24, got %v, %v, %v", c.name, route, s.VO2MaxDelta7D, s.HRRBpm, s.ActiveMin)
			}
		}
	}
}

// The tile reads are optional (Codex round 4 on #271, D311): with the samples table locked, so the VO₂ max and recovery
// reads cannot answer, both routes still answer 200 within the shared deadline, with vo2max, its 7-day change and
// hrr_bpm null and active_min (from the stored row) served, and one fixed warn line per route that carries no value.
func TestDaysFitnessTilesBlockedReadIsNull(t *testing.T) {
	pool := testPool(t)
	logs := &lockedBuffer{}
	own, day, get, _ := fitnessDayOn(t, pool, logx.NewWriter(logs, "api", slog.LevelDebug), scoring.ModelVersion, true, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.Background()) }()
	if _, err := lock.Exec(ctx, `LOCK TABLE samples IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	scores := fitnessScores(t, get, own, day)
	// Two routes, each waiting at most one tile deadline and one net-energy deadline (its weigh-in read).
	if took := time.Since(start); took > 4*optionalReadTimeout+optionalReadTimeout/2 {
		t.Fatalf("both routes took %v, want each bounded by the optional deadlines (%v)", took, optionalReadTimeout)
	}
	for route, s := range scores {
		if s.VO2Max != nil || s.VO2MaxDelta7D != nil || s.HRRBpm != nil {
			t.Errorf("%s: want vo2max, vo2max_delta_7d and hrr_bpm null on a blocked read, got %v, %v, %v", route, s.VO2Max, s.VO2MaxDelta7D, s.HRRBpm)
		}
		if s.ActiveMin == nil || *s.ActiveMin != 24 {
			t.Errorf("%s: active_min %v, want 24 (the stored row, no tile read)", route, s.ActiveMin)
		}
	}
	out := logs.String()
	if n := strings.Count(out, `"msg":"fitness tiles unavailable"`); n != 2 {
		t.Fatalf("want the warn line once per route, got %d in %s", n, out)
	}
	if !strings.Contains(out, `"reason":"deadline"`) {
		t.Fatalf("want reason deadline in %s", out)
	}
}

// sampleTypeSpy records, through a pgx query tracer, which sample types the statements name, as an argument or in
// their text.
type sampleTypeSpy struct {
	mu    sync.Mutex
	types map[string]bool
}

func (s *sampleTypeSpy) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, typ := range []string{model.SampleHeartRateRecovery, model.SampleVO2Max} {
		named := strings.Contains(d.SQL, typ)
		for _, a := range d.Args {
			if v, ok := a.(string); ok && v == typ {
				named = true
			}
		}
		if named {
			s.types[typ] = true
		}
	}
	return ctx
}

func (*sampleTypeSpy) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// seen reports whether a statement since the last reset named typ.
func (s *sampleTypeSpy) seen(typ string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.types[typ]
}

func (s *sampleTypeSpy) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.types = map[string]bool{}
}

// Without a covering consent neither the recovery nor the VO₂ max samples are read at all, on either route, not only
// left out of the answer (verify pass on #271, C6; Codex round 2, finding 1). The covering case shows the spy sees
// the reads.
func TestDaysRecoverySamplesAreNotReadWithoutACoveringGrant(t *testing.T) {
	spy := &sampleTypeSpy{types: map[string]bool{}}
	own, day, get, consentTo := fitnessDay(t, scoring.ModelVersion, true, spy)
	for _, c := range []struct {
		name    string
		version string // the account's real consent for the case: a policy version, "" for a withdrawal
		read    bool
	}{
		{"covering grant", "2026-11-28", true},
		{"withdrawn", "", false},
		{"grant to a version that does not cover them", "2026-11-26", false},
	} {
		u := own
		u.Consent = consentTo(c.version)
		for _, route := range []string{"/v1/days?from=" + day + "&to=" + day, "/v1/days/" + day} {
			spy.reset()
			var out any
			get(u, route, &out)
			for _, typ := range []string{model.SampleVO2Max, model.SampleHeartRateRecovery} {
				if got := spy.seen(typ); got != c.read {
					t.Errorf("%s, GET %s: %s samples read = %v, want %v", c.name, route, typ, got, c.read)
				}
			}
		}
	}
}

// A row scored by a model before 2026.11.2 (a rollback's older image rescored it and kept the newer active_min
// column) serves active_min null until a 2026.11.2 pass rescores it (Codex round 1 on #271, finding 9).
func TestDaysActiveMinNeedsItsModel(t *testing.T) {
	own, day, get, _ := fitnessDay(t, "2026.11.1", true, nil)
	for route, s := range fitnessScores(t, get, own, day) {
		if s.ActiveMin != nil {
			t.Errorf("%s: active_min %d on a 2026.11.1 row, want null", route, *s.ActiveMin)
		}
		if s.HRRBpm == nil || *s.HRRBpm != 31 {
			t.Errorf("%s: hrr_bpm %v, want 31 (read from the samples, not the row)", route, s.HRRBpm)
		}
	}
}

// The 7-day change is against the value the route showed for day − 7, and a day without a stored score showed
// nothing: with a reading in its window but no daily_scores row the change is null on both routes while vo2max
// itself is served; with the row it is the difference of the two shown values (Codex round 2 on #271, finding 2).
func TestDaysVO2DeltaNeedsAScoredWeekAgo(t *testing.T) {
	for _, c := range []struct {
		name          string
		weekAgoScored bool
		delta         *float64
	}{
		{"day minus seven is scored", true, ptr(2.0)},
		{"day minus seven has a reading but no stored score", false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			own, day, get, _ := fitnessDay(t, scoring.ModelVersion, c.weekAgoScored, nil)
			for route, s := range fitnessScores(t, get, own, day) {
				if s.VO2Max == nil || *s.VO2Max != 48 {
					t.Errorf("%s: vo2max %v, want 48", route, s.VO2Max)
				}
				switch {
				case c.delta == nil && s.VO2MaxDelta7D != nil:
					t.Errorf("%s: vo2max_delta_7d %v, want null", route, *s.VO2MaxDelta7D)
				case c.delta != nil && (s.VO2MaxDelta7D == nil || *s.VO2MaxDelta7D != *c.delta):
					t.Errorf("%s: vo2max_delta_7d %v, want %v", route, s.VO2MaxDelta7D, *c.delta)
				}
			}
		})
	}
}

// fitnessReadSpy records, through a pgx query tracer, every statement that names the VO₂ max or recovery type (as an
// argument or in its text) with the number of rows it returned.
type fitnessReadSpy struct {
	mu    sync.Mutex
	reads []fitnessRead
}

type fitnessRead struct {
	sql  string
	rows int64
}

type fitnessReadKey struct{}

func (s *fitnessReadSpy) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	for _, typ := range []string{model.SampleHeartRateRecovery, model.SampleVO2Max} {
		named := strings.Contains(d.SQL, typ)
		for _, a := range d.Args {
			if v, ok := a.(string); ok && v == typ {
				named = true
			}
		}
		if named {
			return context.WithValue(ctx, fitnessReadKey{}, d.SQL)
		}
	}
	return ctx
}

func (s *fitnessReadSpy) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	sql, ok := ctx.Value(fitnessReadKey{}).(string)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, fitnessRead{sql: sql, rows: d.CommandTag.RowsAffected()})
}

func (s *fitnessReadSpy) take() []fitnessRead {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.reads
	s.reads = nil
	return out
}

// Both day routes read the VO₂ max and recovery samples as bounded numbers, aggregated in PostgreSQL: at most one row
// per local day the tiles need, and no free text (Codex round 3 on #271). A dense history (thousands of readings) and
// rows stored with a 1 MiB unit (before ingest capped it) give the same tiles as a sparse one, and no statement that
// reads either type returns more rows than days or selects unit or source.
func TestDaysFitnessTilesReadBoundedRows(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	ctx := context.Background()
	const zone, day, weekAgo = "Europe/Berlin", "2026-11-27", "2026-11-20"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	own, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if own, err = st.UpdateUser(ctx, own.ID, model.UserPatch{TZ: ptr(zone)}, nil); err != nil {
		t.Fatal(err)
	}
	own.Consent = grantConsentTo(t, st, own.ID, "2026-11-28")
	for _, date := range []string{weekAgo, day} {
		row := model.DailyScore{Day: date, State: model.StateCalibrating, ModelVersion: ptr(scoring.ModelVersion)}
		if _, err := st.UpsertDailyScore(ctx, own.ID, store.ScoreRow{DailyScore: row, ActiveGrant: own.Consent}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(wall string) time.Time {
		t.Helper()
		x, err := time.ParseInLocation("2006-01-02 15:04:05", wall, loc)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	huge := strings.Repeat("u", 1<<20)
	const insert = `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source) VALUES ($1, $2, $3, $3, $4, $5, 'Watch')`
	// VO₂ max every 15 minutes for 39 days up to the day before (values 40-43, about 3 700 rows), then: the reading
	// day − 7 shows, stored with a 1 MiB unit; the day's own; and a later implausible one the tiles ignore.
	exec(`INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		SELECT $1, $2, t, t, 40 + extract(minute FROM t)::int / 15, 'ml/kg/min', 'Watch'
		FROM generate_series($3::timestamptz, $4::timestamptz, interval '15 minutes') t`,
		own.ID, model.SampleVO2Max, at("2026-10-18 00:00:00"), at("2026-11-26 00:00:00"))
	exec(insert, own.ID, model.SampleVO2Max, at(weekAgo+" 23:50:00"), 45.46, huge)
	exec(insert, own.ID, model.SampleVO2Max, at(day+" 22:00:00"), 48.04, "ml/kg/min")
	exec(insert, own.ID, model.SampleVO2Max, at(day+" 23:00:00"), 150, "ml/kg/min")
	// Recovery every minute of the day, alternating 30 and 40 bpm (mean 35), one more 35 with a 1 MiB unit and an
	// implausible 500 the mean ignores.
	exec(`INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		SELECT $1, $2, t, t, 30 + 10 * (extract(minute FROM t)::int % 2), 'bpm', 'Watch'
		FROM generate_series($3::timestamptz, $4::timestamptz, interval '1 minute') t`,
		own.ID, model.SampleHeartRateRecovery, at(day+" 00:00:00"), at(day+" 23:59:00"))
	exec(insert, own.ID, model.SampleHeartRateRecovery, at(day+" 12:00:30"), 35, huge)
	exec(insert, own.ID, model.SampleHeartRateRecovery, at(day+" 13:00:30"), 500, "bpm")

	spy := &fitnessReadSpy{}
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = spy
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	h := &handler{st: store.New(traced)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days", h.days)
	mux.HandleFunc("GET /v1/days/{day}", h.day)
	get := func(path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, path, nil), own))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %.200s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	freeText := regexp.MustCompile(`(?i)\b(unit|source|source_bundle_id)\b|\*`)
	checkReads := func(route string, maxRows int64) {
		t.Helper()
		reads := spy.take()
		if len(reads) == 0 {
			t.Fatalf("%s: no statement read the VO₂ max or recovery samples", route)
		}
		for _, rd := range reads {
			if rd.rows > maxRows {
				t.Errorf("%s: a statement returned %d rows, want at most %d (one per needed day): %s", route, rd.rows, maxRows, rd.sql)
			}
			if freeText.MatchString(rd.sql) {
				t.Errorf("%s: a statement selects free text or *: %s", route, rd.sql)
			}
		}
	}
	check := func(route string, s model.DailyScore) {
		t.Helper()
		if s.VO2Max == nil || *s.VO2Max != 48 || s.VO2MaxDelta7D == nil || *s.VO2MaxDelta7D != 2.5 || s.HRRBpm == nil || *s.HRRBpm != 35 {
			t.Errorf("%s: want vo2max 48, vo2max_delta_7d 2.5 (48.0 − 45.5) and hrr_bpm 35, got %v, %v, %v",
				route, s.VO2Max, s.VO2MaxDelta7D, s.HRRBpm)
		}
	}

	var detail model.DayDetail
	get("/v1/days/"+day, &detail)
	check("GET /v1/days/{day}", detail.Score)
	checkReads("GET /v1/days/{day}", 37) // day − 36 … day
	var rows []model.DailyScore
	get("/v1/days?from="+weekAgo+"&to="+day, &rows)
	if len(rows) != 2 || rows[1].Day != day {
		t.Fatalf("GET /v1/days: want the two stored rows, got %d", len(rows))
	}
	check("GET /v1/days", rows[1])
	if rows[0].VO2Max == nil || *rows[0].VO2Max != 45.5 || rows[0].HRRBpm != nil {
		t.Errorf("GET /v1/days on %s: want vo2max 45.5 (the reading with the 1 MiB unit) and no recovery, got %v, %v",
			weekAgo, rows[0].VO2Max, rows[0].HRRBpm)
	}
	checkReads("GET /v1/days", 44) // week ago − 36 … day
}
