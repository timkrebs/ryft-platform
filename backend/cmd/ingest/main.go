package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/app"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/eventbus"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ratelimit"
	"github.com/timkrebs/ryft/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "fold-workouts" {
		os.Exit(foldWorkouts(os.Args[2:]))
	}
	app.Main(spec())
}

// spec is ingest on app's lifecycle (A2), as the other three services run: the settings
// before anything connects, the port behind the start gate before the pool, the metrics
// push on every tick and at SIGTERM, and Cloud Run's 10 s shutdown budget. Ingest keeps
// its own mux (health with today's bodies, the tick, /v1/sync), so it hands app the whole
// of it (Parts.Handler).
func spec() app.Spec {
	var (
		authCfg config.Auth
		beta    config.Beta
		attest  config.AppAttest
		conn    config.Connect
		builds  config.AppMinBuild
	)
	return app.Spec{
		Name:       "ingest",
		Edge:       true,
		Outbox:     app.EventOutbox, // a sync's days and the event announcing them commit together (D101)
		TickBudget: tickBudget,
		// Before any connection: without the policy version ingest cannot check consent
		// (D78), so it exits at once instead of behind the DB retries.
		Load: func(log *slog.Logger) (err error) {
			if authCfg, err = config.LoadAuth(); err != nil {
				return app.ConfigError{Msg: "auth config", Err: err}
			}
			if beta, err = config.LoadBeta(); err == nil {
				err = beta.RequirePolicy()
			}
			if err != nil {
				return app.ConfigError{Msg: "beta config", Err: err}
			}
			log.Info("beta", "gate", beta.Gate, "consent", beta.Consent, "privacy_policy_version", beta.PrivacyPolicyVersion)
			// warn or on without the ring, or a malformed ring, stops the start (D247). Ingest checks
			// tokens only, so it needs no App ID. The line names no key and no account.
			if attest, err = config.LoadAppAttest(); err != nil {
				return app.ConfigError{Msg: "app attest config", Err: err}
			}
			log.Info("app attest", "mode", attest.Mode, "ring", attest.Ring != nil, "exempt", len(attest.ExemptUsers))
			// The fake on Cloud Run, a provider without its settings or a malformed id stops the start (D257).
			// The line names the providers, never a secret.
			if conn, err = config.LoadConnect("ingest"); err != nil {
				return app.ConfigError{Msg: "connect config", Err: err}
			}
			logConnect(log, conn)
			builds = controls.LoadBuilds(log, os.Getenv) // a malformed minimum is an error line, never a refused start (D469)
			return nil
		},
		Build: func(ctx context.Context, d app.Deps) (app.Parts, error) {
			return build(ctx, d, authCfg, beta, attest, conn, builds)
		},
	}
}

// build makes ingest's mux on the opened pool and transport. ctx is Build's: the JWKS
// refresher runs on it.
func build(ctx context.Context, d app.Deps, authCfg config.Auth, beta config.Beta, attest config.AppAttest, conn config.Connect,
	builds config.AppMinBuild) (app.Parts, error) {
	verifier, err := auth.FromConfig(ctx, authCfg)
	if err != nil {
		return app.Parts{}, app.ConfigError{Msg: "auth", Err: err}
	}
	d.Log.Info("auth", "mode", authCfg.Mode)
	// The sync flushes the outbox before it answers (D219); the tick's sweep sends what a
	// flush could not (and what fold-workouts wrote).
	h := &handler{st: store.New(d.Pool), outbox: d.Outbox, log: d.Log, beta: beta, attest: attest, builds: builds}
	pool := d.Pool
	// The hook, its inbox and the consumer of its events (D257): the push halves of the served providers only.
	reg, err := pushRegistry(conn)
	if err != nil {
		return app.Parts{}, app.ConfigError{Msg: "connect config", Err: err}
	}
	h.connect = newConnectHook(h.st, reg, beta, conn, d.Outbox, d.Log)
	h.connect.clients = d.Clients
	// The connections pause holds the inbox's processing (D469).
	h.connect.pauses = h.st.MaintenancePauses
	tick, err := d.Tick(ingestTicks( // the metrics push is the tick's final step (app)
		func(ctx context.Context) error { return db.Ping(ctx, pool, "ingest") }, d.Outbox.Sweep,
		eventbus.Tick{Name: "connect inbox", Run: h.connect.tick})...)
	if err != nil {
		return app.Parts{}, err
	}
	mux := newMux(h, d.Log, verifier, tick)
	if err := h.connect.register(mux, d.Bus); err != nil {
		return app.Parts{}, err
	}
	return app.Parts{Handler: httpx.RecordRoutes(mux)}, nil
}

// tickBudget is ingest's POST /internal/tick, both steps together (D219).
const tickBudget = 45 * time.Second

// logConnect is the start's connect line, and one warning when CONNECT_GARMIN_APPLY is neither on nor off: that fails
// safe (Garmin deliveries stay held) and the value itself is never logged (D468 step 3).
func logConnect(log *slog.Logger, conn config.Connect) {
	log.Info("connect", "providers", conn.Providers, "garmin_apply", conn.GarminApply)
	if conn.GarminApplyUnknown {
		log.Warn("connect garmin apply unknown, treated as off", "variable", "CONNECT_GARMIN_APPLY")
	}
}

// ingestTicks are ingest's tick steps: the db ping (ryft_db_up), its own steps (the inbox's upkeep,
// D257) and the outbox sweep last, so the events a step wrote leave in the same tick: the work of the
// db watch and the relay goroutine before Cloud Run (D219).
func ingestTicks(ping, sweep func(context.Context) error, own ...eventbus.Tick) []eventbus.Tick {
	steps := []eventbus.Tick{{Name: "db ping", Run: ping}}
	steps = append(steps, own...)
	return append(steps, eventbus.Tick{Name: "outbox sweep", Run: sweep})
}

// ensureUser finds or creates the caller's user row from the verified token. A deleted account's
// token is a bad token. The smoke account's token (D286) never creates a row: with none (or a
// tombstone) it is refused, so a wrong SMOKE_USER_ID cannot pass by inserting an orphan.
// It must also be the account bound in smoke_account, checked first on every request and before any
// write: a wrong SMOKE_USER_ID, even one naming a real user, is a 401 smoke_unbound that touches no
// row; a database error is a 503.
func ensureUser(st userStore) func(context.Context, auth.Principal) (model.User, error) {
	return func(ctx context.Context, p auth.Principal) (model.User, error) {
		if p.Smoke {
			bound, err := st.IsSmokeAccount(ctx, p.UserID)
			switch {
			case err != nil:
				return model.User{}, err
			case !bound:
				return model.User{}, auth.Unauthorized("smoke_unbound", nil)
			}
		}
		u, err := st.EnsureUser(ctx, store.Identity{ID: p.UserID, Email: p.Email, Provider: p.Provider, Name: p.Name, MustExist: p.Smoke})
		if p.Smoke && (errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrDeleted)) {
			return u, auth.Unauthorized("smoke_unknown_user", nil)
		}
		if errors.Is(err, store.ErrDeleted) {
			return u, auth.Unauthorized("deleted", err)
		}
		return u, err
	}
}

// userStore is what ensureUser reads: the user row and the smoke binding (*store.Store; a fake in tests).
type userStore interface {
	EnsureUser(ctx context.Context, id store.Identity) (model.User, error)
	IsSmokeAccount(ctx context.Context, id uuid.UUID) (bool, error)
}

// smokeAllow is auth.Options.SmokeAllow for ingest (D286): the one path scripts/smoke_prod.sh uses
// with the smoke token, with any method (it also sends a GET and expects ingest's own 404).
func smokeAllow(r *http.Request) bool { return r.URL.Path == "/v1/sync" }

// newMux is ingest's routes: health, the tick, POST /v1/sync behind the auth middleware,
// the per-user limit and the app token check (h.attest; no route exempt, the exempt
// accounts are), and a JSON 404 for the rest. The tick sits beside /v1, outside all of
// them (D218): its token is the push service account's, which the transport's verifier
// checks.
func newMux(h *handler, log *slog.Logger, verifier auth.Verifier, tick http.Handler) *http.ServeMux {
	st := h.st
	mux := http.NewServeMux()
	httpx.Health(mux, func(ctx context.Context) error {
		if err := st.Ready(ctx); err != nil {
			return err
		}
		// Not Pub/Sub: a sync's event waits in the outbox when a flush cannot send it
		// (D101), so ingest keeps taking syncs, like the api (OutboxBacklog).
		return verifier.Ready(ctx)
	})
	mux.Handle(http.MethodPost+" "+eventbus.PathTick, tick)
	api := h.userRoutes()
	lc := h.launchControls(controls.Lookup(api.Patterns()...))
	limits := ratelimit.NewUserLimits()
	load := h.loadUser
	if load == nil {
		load = ensureUser(st)
	}
	mux.Handle("/v1/", auth.Middleware(auth.Options{
		Log:      log,
		Verifier: verifier,
		Limit: func(r *http.Request, p auth.Principal) (string, bool, time.Duration) {
			return limits.Allow(r, p.UserID.String())
		},
		OnAuth:     auth.LoadUser(load),
		SmokeAllow: smokeAllow,
		// The contract's order (docs/API.md → Launch controls → Which answer wins): the block, the app token, the
		// minimum build and the sync pause, then the invite and consent gates in the handler (admitted).
	}, lc.Block(gate.AppAttest(gate.AppAttestOptions{Config: h.attest, Service: "ingest", Log: log},
		lc.Launch(httpx.Timeout(syncTimeout, httpx.WithRoutes(api.ServeMux)))))))
	mux.HandleFunc("/", httpx.NotFound)
	return mux
}

// userRoutes is ingest's user chain, on a mux that remembers its patterns (TestEveryIngestRouteIsClassified).
func (h *handler) userRoutes() *controls.Mux {
	api := controls.NewMux()
	api.HandleFunc("POST /v1/sync", h.sync)
	api.HandleFunc("POST /v1/wearables/healthkit/sync", h.sync)
	api.HandleFunc("/v1/", httpx.NotFound)
	return api
}

// ingestControls classifies ingest's user routes (D469): both uploads pause with sync; ingest serves no route of
// the narrow path. A blocked account's upload is decided from its page (sync: deletions only are applied, SEC3).
var ingestControls = controls.Table{
	"POST /v1/sync":                     controls.InBodyBlock(model.ScopeSync),
	"POST /v1/wearables/healthkit/sync": controls.InBodyBlock(model.ScopeSync),
	"/v1/":                              controls.Plain,
}

// launchControls are ingest's controls: h.pauses, else h.st's pause state (none without a store), and h.builds.
// The sync reads them through h.launch.
func (h *handler) launchControls(lookup func(*http.Request) string) *controls.Controls {
	pauses := h.pauses
	if pauses == nil && h.st != nil {
		pauses = h.st.MaintenancePauses
	}
	h.launch = &controls.Controls{Service: "ingest", Lookup: lookup, Table: ingestControls, Pauses: pauses, Builds: h.builds, Log: h.log}
	return h.launch
}

// deletionsOnly says whether a sync page carries deletions and nothing a blocked account may not store: no sample,
// night or workout (D469, SEC3). The device fields and the cursor ride along: the cursor is what lets the app's
// deletion stream move on, and neither is health data.
func deletionsOnly(req model.SyncRequest) bool {
	return len(req.Deleted) > 0 && len(req.Samples) == 0 && len(req.Sleep) == 0 && len(req.Workouts) == 0
}

// syncTimeout bounds one upload's database work; it stays inside the server's
// 60 s write timeout so a slow upload gets a JSON 503, not a cut connection.
const syncTimeout = 50 * time.Second

// requestID is the ID Instrument gave this request; scoring logs it too.
func requestID(r *http.Request) string {
	if f := httpx.Info(r.Context()); f != nil {
		return f.RequestID
	}
	return ""
}

type handler struct {
	st     *store.Store
	outbox *outbox.Outbox // what POST /v1/sync writes in its transaction and flushes before it answers
	log    *slog.Logger
	beta   config.Beta
	attest config.AppAttest // APP_ATTEST and its ring: the token check of /v1/ (no route is exempt)
	// connect is the hook, its consumer and the inbox's tick step (D257); nil without one (tests).
	connect *connectHook
	// loadUser finds or creates the caller's row; nil is st.EnsureUser (tests load a fixed user).
	loadUser func(context.Context, auth.Principal) (model.User, error)
	// pauses reads the maintenance pauses; nil is st's. builds are APP_MIN_BUILD_SOFT and APP_MIN_BUILD_HARD (D469).
	pauses controls.Pauses
	builds config.AppMinBuild
	launch *controls.Controls // set by launchControls (newMux)
	// namesFitness reports whether the policy covers the new sample types; nil is model.NamesProfileBody.
	namesFitness func(string) bool
	// now is the clock of the upload window (screen); nil is time.Now (tests pin it to fixed dates).
	now func() time.Time

	expMu  sync.Mutex // the cached sync-to-score estimate
	expSec int
	expAt  time.Time
}

// clock is the time the upload window is measured from.
func (h *handler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// admitted says whether user may upload: beta access (BETA_GATE) and a consent
// to the current privacy policy (CONSENT_ENFORCE; GDPR Art. 9(2)(a), D78). A
// gate in warn mode lets the sync through with the code in X-RYFT-Gate (D87).
// The consent rule is the api's import's as well (internal/gate, D129).
func (h *handler) admitted(w http.ResponseWriter, r *http.Request, user model.User) bool {
	return gate.Invite(w, r, h.beta.Gate, user, "ingest") && gate.Consent(w, r, h.beta, user, "ingest")
}

func (h *handler) sync(w http.ResponseWriter, r *http.Request) {
	// Before reading the body: a refused upload costs no 32 MiB parse. A blocked account's page is read first: its
	// answer (account_blocked, or the gates for a page of deletions only) comes from the page (D469, SEC3).
	if user, _ := auth.UserFrom(r.Context()); !user.Blocked() && !h.admitted(w, r, user) {
		return
	}
	var req model.SyncRequest
	// NULs removed, not refused: the app does not retry a 422, and its strings come
	// from HealthKit and the device, so one NUL would stall that stream for good.
	if err := httpx.ReadJSONStripNUL(w, r, &req, httpx.MaxBodySync); err != nil {
		var recordLimit *httpx.SyncRecordLimitError
		if errors.As(err, &recordLimit) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, recordLimit.Error())
		} else {
			httpx.WriteDecodeError(w, err)
		}
		return
	}
	if err := validate(&req); err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	ctx := r.Context()
	user, _ := auth.UserFrom(ctx)
	if user.Blocked() {
		// A block never stops a deletion (D469, SEC3); anything else is refused before anything is stored. A page
		// of deletions only then meets the invite and consent gates like any upload.
		if !deletionsOnly(req) {
			h.launch.RefuseBlocked(w, r)
			return
		}
		if !h.admitted(w, r, user) {
			return
		}
	}
	userID := user.ID
	// The Fitness gate first (Codex #286): a sample the account may not sync is dropped unread, so neither
	// screen's counts nor the log below say anything about it.
	gated, pilot, fitness := 0, false, false
	if hasSampleStream(req, gatedType) {
		// D304, D307: the flag and a consent (auth loads the active one) to a policy that names the types.
		on, err := h.st.SyncFitnessTypesAllowed(ctx, userID)
		if err != nil {
			h.unavailable(w, r, fmt.Errorf("fitness sample types: %w", err))
			return
		}
		names := h.namesFitness
		if names == nil {
			names = model.NamesProfileBody
		}
		fitness = on && user.Consent != nil && names(user.Consent.PolicyVersion)
		if h.st.PilotPolicy.Grant(user.Consent, h.beta.PrivacyPolicyVersion) != nil &&
			hasSampleStream(req, func(typ string) bool { return typ == model.SampleBodyMass }) {
			pilot, err = h.st.HealthKitBodyMassAllowed(ctx, userID)
			if err != nil {
				h.unavailable(w, r, fmt.Errorf("optional HealthKit stream: %w", err))
				return
			}
		}
		gated = dropGated(&req, pilot, fitness)
	}
	ignored, logged := screen(&req, h.clock())
	ignored.Samples.UnknownType += gated
	if len(logged) > 0 {
		attrs := make([]slog.Attr, 0, len(logged))
		for _, key := range slices.Sorted(maps.Keys(logged)) {
			attrs = append(attrs, slog.Int(key, logged[key]))
		}
		// D326: counts per kind and cleared field only; never a value, a value-derived reason, an id, a time or a source.
		h.log.LogAttrs(ctx, slog.LevelWarn, "sync records invalid", attrs...)
	}
	// A stream admitted by either optional gate needs its grant rechecked in both
	// transactions, whatever CONSENT_ENFORCE says.
	forceGrant := (fitness || pilot) && hasSampleStream(req, gatedType)
	sent := model.SyncCounts{Samples: len(req.Samples), Sleep: len(req.Sleep), Workouts: len(req.Workouts)}
	loc, err := time.LoadLocation(user.TZ)
	if err != nil {
		httpx.Fail(w, r, fmt.Errorf("user tz: %w", err))
		return
	}
	var grant *model.Consent
	if h.beta.Consent == config.ModeOn || forceGrant {
		grant = user.Consent
	}
	consentChanged := func(err error) bool {
		if !errors.Is(err, store.ErrHealthKitConsentChanged) {
			return false
		}
		if h.beta.Consent != config.ModeOn {
			// The Fitness gate's own re-check: answered as under on, counted under the configured mode.
			metrics.GateRefusals.WithLabelValues(model.CodeConsentRequired, string(h.beta.Consent), "ingest").Inc()
			httpx.WriteCodedError(w, r, http.StatusForbidden, model.CodeConsentRequired,
				"consent to the privacy policy "+h.beta.PrivacyPolicyVersion+" is required before uploading health data")
			return true
		}
		gate.Consent(w, r, h.beta, model.User{}, "ingest")
		return true
	}
	// The event that announces queued days to scoring, written into the outbox in their transaction (D101).
	eventFailed := false
	emit := func(tx pgx.Tx, days []string) error {
		m, err := events.Ingested(model.IngestedEvent{UserID: userID, Days: days, Reason: "sync", RequestID: requestID(r)}, "")
		if err != nil {
			return err
		}
		err = outbox.Insert(ctx, tx, "ingest", m)
		eventFailed = err != nil
		return err
	}
	counts, sourceErr, err := h.st.WriteHealthKitRecords(ctx, userID, grant, req)
	if consentChanged(err) {
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ns, nsl := counts.Samples, counts.Sleep
	// User.sources only: the data is stored, so a failure here does not fail the sync.
	if sourceErr != nil {
		h.log.ErrorContext(ctx, "sources", "err", sourceErr)
	}

	// Workout writes, deletions and folding share one locked transaction. Build request
	// days there from the uploads that survived replay filtering, plus samples and sleep.
	var applied store.Applied
	if sent.Samples+sent.Sleep+sent.Workouts > 0 || len(req.Deleted) > 0 || req.Cursor != nil {
		applied, err = h.st.ApplyHealthKit(ctx, userID, grant, req.DeviceID, req.Cursor, store.Apply{
			Workouts: req.Workouts, Deleted: req.Deleted, Loc: loc, Emit: emit,
			DaysOf: func(workouts []model.Workout) []string {
				eligible := req
				eligible.Workouts = workouts
				return touchedDays(&eligible, loc)
			},
		})
	}
	if consentChanged(err) {
		return
	}
	if err != nil {
		if eventFailed {
			metrics.EventsPublished.WithLabelValues("sync", "error").Inc()
		}
		if errors.Is(err, store.ErrHealthKitWorkoutUpsert) {
			h.fail(w, r, err)
			return
		}
		stored := req
		stored.Workouts = nil
		countIngested(&stored) // samples and sleep committed before the apply
		h.unavailable(w, r, fmt.Errorf("apply: %w", err))
		return
	}
	if applied.WorkoutSourceError != nil {
		h.log.ErrorContext(ctx, "workout sources", "reason", foldErrorReason(applied.WorkoutSourceError))
	}
	if applied.FoldSkipped {
		h.log.WarnContext(ctx, "workout fold skipped, too many workouts in scope", "workouts", len(req.Workouts), "limit", store.FoldMaxRows)
	}
	if len(applied.Days) > 0 {
		h.outbox.Flush(ctx) // before the answer: nothing runs after it (D219)
	}
	nw, days := applied.Workouts, applied.Days
	if days == nil {
		days = []string{}
	}
	ignored.Samples.Duplicate, ignored.Sleep.Duplicate, ignored.Workouts.Duplicate = sent.Samples-ns, sent.Sleep-nsl, sent.Workouts-nw
	ignored.Samples.UnknownID, ignored.Sleep.UnknownID, ignored.Workouts.UnknownID =
		applied.Unknown.Samples, applied.Unknown.Sleep, applied.Unknown.Workouts
	summary := map[string]any{"samples": ns, "sleep": nsl, "workouts": nw, "days": len(days), "app_version": req.AppVersion,
		"ignored": ignored, "deleted": applied.Deleted}
	if err := h.st.RecordHealthKitSync(ctx, userID, grant, req.DeviceID, summary); err != nil && !errors.Is(err, store.ErrHealthKitConsentChanged) {
		h.log.ErrorContext(ctx, "record sync", "err", err)
	}
	countIngested(&req)
	countOutcomes(ignored, applied.Deleted)
	h.log.InfoContext(ctx, "sync", "device", req.DeviceID, "samples", ns, "sleep", nsl, "workouts", nw, "days", len(days))
	if alreadyStored(ns, nsl, nw, applied, ignored) {
		w.Header().Set(model.HeaderAlreadyStored, "true")
	}
	httpx.WriteJSON(w, http.StatusOK, model.SyncResponse{Samples: ns, Sleep: nsl, Workouts: nw, Days: days, Deleted: applied.Deleted,
		Accepted: model.SyncCounts{Samples: ns, Sleep: nsl, Workouts: nw}, Ignored: ignored,
		Scoring: model.SyncScoring{QueuedDays: days, ExpectedWithinSec: h.expectedSec(ctx)}})
}

// alreadyStored says whether a sync page stored nothing new and is a repeat (D469; X-RYFT-Already-Stored): nothing
// accepted, deleted or folded, and at least one record a duplicate of a stored one.
func alreadyStored(samples, sleep, workouts int, applied store.Applied, ig model.SyncIgnored) bool {
	d := applied.Deleted
	return samples+sleep+workouts == 0 && d.Samples+d.Sleep+d.Workouts == 0 && applied.Folded == 0 &&
		ig.Samples.Duplicate+ig.Sleep.Duplicate+ig.Workouts.Duplicate > 0
}

// The window a record must fall in (SyncResponse → ignored.outside_window): a
// day of clock skew ahead, and as far back as a score reaches.
const (
	futureSlack = 24 * time.Hour
	pastWindow  = 400 * 24 * time.Hour
)

// screen drops the records the server does not store and counts them, per record and
// in this order: unknown sample types and sleep stages, records whose source is the
// reserved ryft-direct-<provider> (D257), and workouts claiming a Train session's
// ryft-session (RFT-74), as unknown_type; invalid
// content (D326: no start, end before start, body_mass out of range, a workout
// without id or duration) as invalid; records outside the window as outside_window;
// implausible, oversized-unit or user-entered Fitness samples (D312) as unknown_type.
// Reserved sources and Fitness units stay unknown_type, not invalid (D326). One record never
// refuses the page (the app keeps its anchor until a 200). Optional fields that are
// out of bounds are cleared on a stored record, not counted in the response: an
// over-long source_bundle_id, app_version and os_version, and a workout's
// tz_offset_sec outside ±18 h (stored null, as when the app sends none; nothing
// computes with a HealthKit workout's offset, a null one reads as 0). Dropping a
// workout for its offset would lose a replacement whose old UUID the same page deletes.
// The Fitness gate runs before screen, so a sample the account may not sync is never
// screened. The second result is the log's counts: drops per kind and clears per
// field, never a per-record reason (one could say something about a value, D326).
func screen(req *model.SyncRequest, now time.Time) (model.SyncIgnored, map[string]int) {
	var ig model.SyncIgnored
	reasons := make(map[string]int)
	invalid := func(counts *model.IgnoredCounts, kind string) {
		counts.Invalid++
		reasons["invalid_"+kind]++
	}
	clearLong := func(field **string, maxBytes int, reason string) {
		if *field != nil && len(**field) > maxBytes {
			*field = nil
			reasons[reason]++
		}
	}
	clearLong(&req.AppVersion, maxVersionLen, "version_too_long")
	clearLong(&req.OSVersion, maxVersionLen, "version_too_long")
	outside := func(start, end time.Time) bool {
		return start.After(now.Add(futureSlack)) || end.Before(now.Add(-pastWindow))
	}
	samples := req.Samples[:0]
	for _, s := range req.Samples {
		switch {
		case !model.KnownSampleTypes[s.Type] || connect.IsReservedSource(s.Source):
			ig.Samples.UnknownType++
		case s.Start.IsZero(), s.End.Before(s.Start),
			s.Type == model.SampleBodyMass && (s.Unit != "kg" || s.Value < 25 || s.Value > 350):
			invalid(&ig.Samples, "samples")
		case outside(s.Start, s.End):
			ig.Samples.OutsideWindow++
		case s.WasUserEntered && s.Type != model.SampleBodyMass, implausible(s):
			ig.Samples.UnknownType++
		default:
			clearLong(&s.SourceBundleID, maxBundleIDLen, "source_bundle_id_too_long")
			samples = append(samples, s)
		}
	}
	req.Samples = samples
	sleep := req.Sleep[:0]
	for _, s := range req.Sleep {
		switch {
		case !model.KnownSleepStages[s.Stage] || connect.IsReservedSource(s.Source):
			ig.Sleep.UnknownType++
		case !s.End.After(s.Start):
			invalid(&ig.Sleep, "sleep")
		case outside(s.Start, s.End):
			ig.Sleep.OutsideWindow++
		default:
			clearLong(&s.SourceBundleID, maxBundleIDLen, "source_bundle_id_too_long")
			sleep = append(sleep, s)
		}
	}
	req.Sleep = sleep
	workouts := req.Workouts[:0]
	for _, wk := range req.Workouts {
		switch {
		// A workout's source is the client's word, like a sample's: it may name neither a direct connection nor
		// the Train session's own workouts (model.SessionSource, scoring's alone; a sync can never delete one,
		// 0029), else a sync could mimic either (RFT-74).
		case connect.IsReservedSource(wk.Source) || wk.Source == model.SessionSource:
			ig.Workouts.UnknownType++
		case wk.ID == uuid.Nil, !wk.End.After(wk.Start):
			invalid(&ig.Workouts, "workouts")
		case outside(wk.Start, wk.End):
			ig.Workouts.OutsideWindow++
		default:
			clearLong(&wk.SourceBundleID, maxBundleIDLen, "source_bundle_id_too_long")
			if wk.TZOffsetSec != nil && (*wk.TZOffsetSec < -maxWorkoutOffsetSec || *wk.TZOffsetSec > maxWorkoutOffsetSec) {
				wk.TZOffsetSec = nil
				reasons["tz_offset_out_of_range"]++
			}
			if wk.Activity == "" {
				wk.Activity = "other"
			}
			workouts = append(workouts, wk)
		}
	}
	req.Workouts = workouts
	return ig, reasons
}

// expectedEvery is how long ingest reuses the sync-to-score estimate.
const expectedEvery = time.Minute

// expectedSec is scoring's recent sync-to-score p95, refreshed once a minute.
func (h *handler) expectedSec(ctx context.Context) int {
	h.expMu.Lock()
	defer h.expMu.Unlock()
	if time.Since(h.expAt) < expectedEvery && h.expSec > 0 {
		return h.expSec
	}
	sec, err := h.st.ExpectedScoreSec(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "expected score time", "err", err)
	}
	h.expSec, h.expAt = sec, time.Now()
	return sec
}

// Limits of the free-text fields (migration 0020).
const (
	maxVersionLen  = 64
	maxBundleIDLen = 255
	// maxWorkoutOffsetSec is a workout's tz_offset_sec bound (±18 h, the column's check, migration 0047).
	maxWorkoutOffsetSec = 18 * 3600
)

// validate checks the request envelope. Individual records are checked by screen.
func validate(req *model.SyncRequest) error {
	if req.DeviceID == uuid.Nil {
		return fmt.Errorf("device_id is required")
	}
	if c := req.Cursor; c != nil && (len(c.Stream) == 0 || len(c.Stream) > 48 || c.Sequence < 0 || len(c.Value) > 4096) {
		return fmt.Errorf("invalid HealthKit cursor")
	}
	if len(req.Samples) > model.MaxSamples {
		return &httpx.SyncRecordLimitError{Field: "samples", Limit: model.MaxSamples}
	}
	if len(req.Sleep) > model.MaxSleep {
		return &httpx.SyncRecordLimitError{Field: "sleep", Limit: model.MaxSleep}
	}
	if len(req.Deleted) > model.MaxDeleted {
		return &httpx.SyncRecordLimitError{Field: "deleted", Limit: model.MaxDeleted}
	}
	if len(req.Workouts) > model.MaxWorkouts {
		return &httpx.SyncRecordLimitError{Field: "workouts", Limit: model.MaxWorkouts}
	}
	return nil
}

// touchedDays lists every local day whose score could change. A sleep segment
// affects the day it ends on; a night-time HRV sample affects the next day,
// so we conservatively add both the sample's own day and the day after.
// The day after is +24 absolute hours, not the next local date, so a clock-change
// day can miss it; pinned as it is, not fixed (D178).
func touchedDays(req *model.SyncRequest, loc *time.Location) []string {
	set := map[string]struct{}{}
	add := func(t time.Time) { set[t.In(loc).Format("2006-01-02")] = struct{}{} }
	for _, s := range req.Samples {
		add(s.Start)
		if model.SampleSpillsToNextDay(s.Type) {
			add(s.Start.Add(24 * time.Hour))
		}
	}
	for _, s := range req.Sleep {
		add(s.End)
	}
	for _, w := range req.Workouts {
		// Active time counts a workout on every local date it overlaps (D311), also a whole 23-hour day that
		// start, start + 24 h and the end all miss: model.LocalDatesOverlapping steps by calendar date.
		for _, d := range model.LocalDatesOverlapping(w.Start, w.End, loc) {
			set[d] = struct{}{}
		}
		add(w.Start.Add(24 * time.Hour)) // tomorrow's sleep need depends on today's strain
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// countIngested records a successful sync's records by kind and type (both
// closed vocabularies after screening, so label cardinality is bounded).
func countIngested(req *model.SyncRequest) {
	samples, stages := map[string]int{}, map[string]int{}
	for _, s := range req.Samples {
		samples[s.Type]++
	}
	for _, s := range req.Sleep {
		stages[s.Stage]++
	}
	for typ, n := range samples {
		metrics.Ingested.WithLabelValues("sample", typ).Add(float64(n))
	}
	for stage, n := range stages {
		metrics.Ingested.WithLabelValues("sleep", stage).Add(float64(n))
	}
	if len(req.Workouts) > 0 {
		metrics.Ingested.WithLabelValues("workout", "workout").Add(float64(len(req.Workouts)))
	}
	metrics.LastSync.WithLabelValues().SetToCurrentTime()
}

// countOutcomes feeds ryft_sync_deleted_total and ryft_sync_ignored_total.
func countOutcomes(ig model.SyncIgnored, del model.SyncDeleted) {
	for kind, n := range map[string]int{"sample": del.Samples, "sleep": del.Sleep, "workout": del.Workouts} {
		if n > 0 {
			metrics.SyncDeleted.WithLabelValues(kind).Add(float64(n))
		}
	}
	for kind, c := range map[string]model.IgnoredCounts{"sample": ig.Samples, "sleep": ig.Sleep, "workout": ig.Workouts} {
		for reason, n := range map[string]int{"duplicate": c.Duplicate, "outside_window": c.OutsideWindow,
			"unknown_type": c.UnknownType, "unknown_id": c.UnknownID, "invalid": c.Invalid} {
			if n > 0 {
				metrics.SyncIgnored.WithLabelValues(kind, reason).Add(float64(n))
			}
		}
	}
}

// unavailable answers 503 with Retry-After: the request can be sent again as it is
// (records dedupe, a deletion already done is unknown_id).
func (h *handler) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(r.Context().Err(), context.Canceled) {
		httpx.Fail(w, r, err) // timeout and abandoned requests have their own answers
		return
	}
	h.log.ErrorContext(r.Context(), "sync not applied", "err", err)
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable, send the request again")
}

// fail is httpx.Fail, except that a conflict between two syncs of one user (a
// unique violation on a HealthKit id, a deadlock, a serialization failure) is a
// retryable 503.
func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "40P01" || pg.Code == "40001") {
		h.unavailable(w, r, err)
		return
	}
	httpx.Fail(w, r, err)
}
