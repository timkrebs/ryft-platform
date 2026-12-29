package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/app"
	"github.com/timkrebs/ryft/internal/appattest"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/eventbus"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/goals"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ratelimit"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/sealed"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "n2r-recompute" {
		os.Exit(n2rRecompute(os.Args[2:]))
	}
	app.Main(spec())
}

// spec is the api on app's lifecycle (A2), as the other three services run: the settings
// before anything connects, the port behind the start gate before the pool, the metrics
// push on every tick and at SIGTERM, and Cloud Run's 10 s shutdown budget. The api keeps
// its own mux (health with today's bodies, the tick, /v1, /v1/admin), so it hands app the
// whole of it (Parts.Handler).
func spec() app.Spec {
	var (
		authCfg    config.Auth
		beta       config.Beta
		adminCfg   config.Admin
		analytics  config.Analytics
		attest     config.AppAttest
		conn       config.Connect
		plusConfig config.Plus
		photo      mealPhotoSettings
		builds     config.AppMinBuild
		gapCfg     config.NutritionGaps
		key        adminKey // ADMIN_API_KEY as the edge limit compares it; set by Load
	)
	return app.Spec{
		Name:       "api",
		Edge:       true,
		Outbox:     app.EventOutbox, // every event the api publishes goes through the outbox (D101)
		TickBudget: tickBudget,
		// The break-glass key passes the edge's per-address limit as it passes the admin limit (D222):
		// a flood that empties the shared buckets cannot lock it out. The same comparison as the admin
		// chain's (adminKey); app calls this only after Load has set key.
		LimitExempt: func(r *http.Request) bool { return key.presented(r) },
		// Before any connection (D78): without the policy version the api cannot record or
		// check consent, and a malformed ADMIN_WEB_ORIGINS must fail at once, not behind
		// the database wait (TestMainRefusesBadAdminOriginsBeforeConnecting).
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
			if adminCfg, err = config.LoadAdmin(); err != nil {
				return app.ConfigError{Msg: "admin config", Err: err}
			}
			key = newAdminKey(adminCfg.Key)
			// A host that is no https origin stops the start (D231). The line says whether a
			// key is set, never the key or the host.
			if analytics, err = config.LoadAnalytics(); err != nil {
				return app.ConfigError{Msg: "analytics config", Err: err}
			}
			log.Info("analytics", "configured", analytics.ProjectKey != "")
			// warn or on without the ring, a malformed ring, or a ring without the App ID stops the
			// start (D247). The line names no key and no account.
			if attest, err = config.LoadAppAttest(); err == nil {
				err = attest.RequireAppID()
			}
			if err != nil {
				return app.ConfigError{Msg: "app attest config", Err: err}
			}
			log.Info("app attest", "mode", attest.Mode, "ring", attest.Ring != nil, "exempt", len(attest.ExemptUsers))
			// The fake on Cloud Run, a provider without its cap, its client or the data key, or a callback base that
			// is no https origin stops the start (D257). The line names the providers, never a secret.
			if conn, err = config.LoadConnect("api"); err != nil {
				return app.ConfigError{Msg: "connect config", Err: err}
			}
			log.Info("connect", "providers", conn.Providers, "callback_base", conn.CallbackBase != "")
			if plusConfig, err = config.LoadPlus(); err != nil {
				return app.ConfigError{Msg: "Plus config", Err: err}
			}
			if photo, err = loadMealPhoto(os.Getenv); err != nil {
				return app.ConfigError{Msg: "meal photo config", Err: err}
			}
			builds = controls.LoadBuilds(log, os.Getenv)
			// The catalog gap list (D474): a malformed key or version stops the start. The line says whether each is
			// set and whether the text in force names the counting, never the key.
			if gapCfg, err = config.LoadNutritionGaps(); err != nil {
				return app.ConfigError{Msg: "nutrition gap config", Err: err}
			}
			log.Info("catalog gaps", "key", len(gapCfg.Key) > 0, "min_policy_version", gapCfg.MinPolicyVersion,
				"named", gapCfg.Configured() && beta.PrivacyPolicyVersion >= gapCfg.MinPolicyVersion)
			return nil
		},
		Build: func(ctx context.Context, d app.Deps) (app.Parts, error) {
			return build(ctx, d, authCfg, beta, adminCfg, analytics, attest, conn, plusConfig, photo, builds, gapCfg)
		},
	}
}

// build makes the api's mux on the opened pool and transport. ctx is Build's: the JWKS
// refresher runs on it.
func build(ctx context.Context, d app.Deps, authCfg config.Auth, beta config.Beta, adminCfg config.Admin,
	analytics config.Analytics, attest config.AppAttest, conn config.Connect, plusConfig config.Plus,
	photo mealPhotoSettings, builds config.AppMinBuild, gapCfg config.NutritionGaps) (app.Parts, error) {
	log := d.Log
	// The import's comparisons are internal/train's pure rules (D131).
	st := store.New(d.Pool).WithImportRules(importRules())
	st.PrivacyPolicyVersion = beta.PrivacyPolicyVersion
	verifier, err := auth.FromConfig(ctx, authCfg)
	if err != nil {
		return app.Parts{}, app.ConfigError{Msg: "auth", Err: err}
	}
	log.Info("auth", "mode", authCfg.Mode)
	acct, err := newAccounts(st, log, authCfg)
	if err != nil {
		return app.Parts{}, app.ConfigError{Msg: "account deletion", Err: err}
	}

	// A session's completion commits with its event, and the handler that wrote a row
	// flushes it before it answers (D219); the tick's sweep sends what a flush could not.
	ob := d.Outbox
	partners, err := loadPartnerConfig()
	if err != nil {
		return app.Parts{}, err
	}
	h := &handler{partners: partners, st: st, bus: events.Publisher{Sender: ob}, outbox: ob, log: log, cache: newInsightCache(), accounts: acct,
		engine: scoring.NewEngine(st, log), beta: beta,
		emails: acct, webURL: adminCfg.PublicWebURL, analytics: analyticsConfig(analytics), attestMode: attest.Mode}
	h.photoConfig, h.photoLimit, h.unsupportedPhotoLimit = photo.gateway, photo.dailyLimit, photo.unsupportedLimit
	if photo.uploadSlots != defaultPhotoUploadSlots {
		h.photoUploadSlots = make(chan struct{}, photo.uploadSlots)
	}
	if h.photoGateway, err = aigateway.New(h.photoConfig); err != nil {
		return app.Parts{}, app.ConfigError{Msg: "meal photo gateway", Err: err}
	}
	if err = h.setupPlus(plusConfig); err != nil {
		return app.Parts{}, app.ConfigError{Msg: "Plus config", Err: err}
	}
	if h.gaps, err = newCatalogGaps(gapCfg, beta.PrivacyPolicyVersion, st.CountCatalogGap); err != nil {
		return app.Parts{}, app.ConfigError{Msg: "nutrition gap config", Err: err}
	}
	var plusPush app.PushRoutes
	if d.Bus != nil {
		plusPush, err = d.Bus.Push(events.ConsumerAPI, events.PlusHandler(h.consumePlus), nil)
		if err != nil {
			return app.Parts{}, err
		}
	}
	// The three /v1/app-attest routes are served only with the ring (D247); without it they answer 501.
	if attest.Ring != nil {
		v, err := appattest.NewVerifier(attest.AppID())
		if err != nil {
			return app.Parts{}, app.ConfigError{Msg: "app attest", Err: err}
		}
		h.attest = newAppAttest(st, v, attest.Ring, log, nil)
	}
	// Email-bound invites need the Supabase project to confirm emails (D159). Nothing reads its setting at
	// start: the tick does, and the first request that needs it (binding.go). Until it is known to be on,
	// bound codes are neither made nor redeemed.
	var settings autoconfirmSource
	if acct.admin != nil {
		settings = acct.admin
	}
	guard := newConfirmGuard(settings, log)
	h.binding = guard
	if settings == nil {
		log.Warn("email-bound invites are unavailable: the api has no Supabase admin client (SUPABASE_SERVICE_ROLE_KEY unset, or apikey mode)")
	}
	// Direct connections (D257): the providers served, the key that seals their tokens (only the api holds it), and
	// the routes behind them. Without a provider the routes still answer (404 unknown_provider, an empty list) and a
	// disconnect still works.
	reg, err := connectRegistry(conn)
	if err != nil {
		return app.Parts{}, app.ConfigError{Msg: "connect config", Err: err}
	}
	var dataKey *sealed.Key
	if conn.DataKey != "" {
		if dataKey, err = sealed.ParseKey(conn.DataKey); err != nil {
			return app.Parts{}, app.ConfigError{Msg: "connect config", Err: err}
		}
	}
	h.conn = newConnectAPI(st, reg, conn, dataKey, beta, ob, log)
	h.conn.pauses = st.MaintenancePauses // the connections pause holds the token refresh (D469)
	acct.conn = h.conn
	purgeSeries()
	pool := d.Pool
	list := loadWaitlist(st, os.Getenv, log)
	tick, err := d.Tick(tickSteps{ // the metrics push is the tick's final step (app)
		waitlist:  list,
		ping:      func(ctx context.Context) error { return db.Ping(ctx, pool, "api") },
		sweep:     ob.Sweep,
		reconcile: acct.reconcile,
		settings:  guard.Refresh,
		purge:     func(ctx context.Context) error { return purgeInviteEmails(ctx, st, log) },
		attest:    func(ctx context.Context) error { return purgeAppAttest(ctx, st, log) },
		n2r:       h.refreshN2R,
		coaching:  h.refreshCoaching,
		wearables: h.processWearables,
		ageSweep:  st.SweepRyftAgeWeeks,
		recognitionSpend: func(ctx context.Context) error {
			return checkMealPhotoSpend(ctx, st.RecognitionMonthlySpend, log, h.photoConfig.MonthlyCeilingMicroUSD, time.Now())
		},
		recognitionCleanup: func(ctx context.Context) error {
			out, err := st.CleanUpRecognition(ctx, time.Now())
			if out.SettledAttempts+out.ReleasedAttempts+out.DeletedAttempts+out.RepairedUsage > 0 {
				log.Info("meal photo spend sweep", "settled_attempts", out.SettledAttempts,
					"released_attempts", out.ReleasedAttempts, "deleted_attempts", out.DeletedAttempts, "repaired_usage", out.RepairedUsage)
			}
			return err
		},

		hydrationCleanup: func(ctx context.Context) error { return st.PruneHydration(ctx, time.Now()) },
		gapRetention:     func(ctx context.Context) error { return purgeCatalogGaps(ctx, st.PurgeCatalogGaps, log) },
		connect:          h.conn.ticks(),
		plus:             h.plusTicks(),
	}.ticks()...)
	if err != nil {
		return app.Parts{}, err
	}
	return app.Parts{Handler: newMux(h, muxOptions{
		log:      log,
		verifier: verifier,
		ready: func(ctx context.Context) error {
			if err := st.Ready(ctx); err != nil {
				return err
			}
			return verifier.Ready(ctx)
		},
		waitlist: list,
		tick:     tick,
		plusPush: plusPush,
		gate:     beta.Gate,
		attest:   attest,
		admin:    adminCfg,
		authMode: authCfg.Mode,
		clients:  d.Clients,
		pauses:   st.MaintenancePauses,
		builds:   builds,
	})}, nil
}

// muxOptions is what the api's routes are built from besides the handler.
type muxOptions struct {
	waitlist *waitlist
	log      *slog.Logger
	verifier auth.Verifier
	ready    func(context.Context) error // /readyz
	plusPush app.PushRoutes
	tick     http.Handler     // POST /internal/tick (the transport's: its token is checked there)
	gate     config.Mode      // BETA_GATE
	attest   config.AppAttest // APP_ATTEST and its ring: the token check of /v1/ and the import
	admin    config.Admin
	authMode string
	clients  *httpx.ClientKeys // the process's (app.Deps.Clients): the admin limit keys by it
	// loadUser finds or creates the caller's row for /v1/ and the import; nil is ensureUser(h.st)
	// (tests load a fixed user without a database).
	loadUser func(context.Context, auth.Principal) (model.User, error)
	// pauses reads the maintenance pauses; nil is h.st's (none without a store). builds are the minimum builds
	// (APP_MIN_BUILD_SOFT, APP_MIN_BUILD_HARD).
	pauses controls.Pauses
	builds config.AppMinBuild
	// routes, when set, gets every pattern of the user chains (tests walk them).
	routes func([]string)
}

// newMux is the api's routes: health, the tick, /v1 behind the auth middleware and the
// per-user limit, the admin routes and a JSON 404 for the rest. The tick sits beside
// /v1, outside both (D218): its token is the push service account's, which the
// transport's verifier checks, and Cloud Scheduler is no user to limit.
func newMux(h *handler, o muxOptions) http.Handler {
	log, verifier, adminCfg := o.log, o.verifier, o.admin
	mux := http.NewServeMux()
	httpx.Health(mux, o.ready)
	if o.waitlist != nil {
		page := httpx.Timeout(readTimeout, o.waitlist)
		// Withdrawal remains available after credential retirement.
		mux.Handle("GET /waitlist/remove", page)
		mux.Handle("POST /waitlist/remove", page)
		if o.waitlist.mail != nil {
			mux.Handle("POST /waitlist/subscribe", page)
			mux.Handle("GET /waitlist/confirm", page)
			mux.Handle("POST /waitlist/confirm", page)
		}
	}
	mux.Handle(http.MethodPost+" "+eventbus.PathTick, o.tick)
	if o.plusPush != nil {
		o.plusPush.Register(mux)
	}
	mux.Handle("POST /v1/webhooks/app-store", httpx.Timeout(readTimeout, http.HandlerFunc(h.plusWebhook)))
	mux.HandleFunc("POST /v1/webhooks/garmin", h.partnerWebhook("garmin"))
	mux.HandleFunc("POST /v1/webhooks/suunto", h.partnerWebhook("suunto"))

	// The user chain's routes, on a mux that remembers them: the launch controls classify each (controls.go), and
	// TestEveryUserRouteIsClassified walks them.
	api := controls.NewMux()
	api.HandleFunc("GET /v1/config", h.remoteConfig)
	api.HandleFunc("GET /v1/me/connections", h.conn.list)
	api.HandleFunc("POST /v1/me/connections/{provider}/start", h.conn.start)
	api.HandleFunc("POST /v1/me/connections/{provider}/confirm", h.conn.confirm)
	api.HandleFunc("DELETE /v1/me/connections/{provider}", h.conn.disconnect)
	api.HandleFunc("GET /v1/model", h.modelInfo)
	api.HandleFunc("GET /v1/age", h.getAge) // RYFT Age and its beta gate (D333–D336)
	api.HandleFunc("GET /v1/me", h.me)
	api.HandleFunc("GET /v1/me/plus/token", h.plusToken)
	api.HandleFunc("POST /v1/me/plus/transactions", h.plusTransactions)
	api.HandleFunc("GET /v1/me/sync", h.syncStatus)
	api.HandleFunc("GET /v1/me/status", h.getStatus)
	api.HandleFunc("PUT /v1/me/status", h.putStatus)
	api.HandleFunc("DELETE /v1/me/status", h.deleteStatus)
	api.HandleFunc("GET "+nutritionDiaryExportPath, h.exportNutritionDiary)
	api.HandleFunc("PATCH /v1/me", h.patchMe)
	api.HandleFunc("POST /v1/me/apple-authorization", h.appleAuthorization)
	api.HandleFunc("PATCH /v1/me/notifications", h.patchNotifications)
	api.HandleFunc("POST /v1/me/consent", h.postConsent)
	api.HandleFunc("POST /v1/me/ai-consent", h.postAIConsent)
	api.HandleFunc("DELETE /v1/me/consent", h.deleteConsent)
	api.HandleFunc("POST /v1/me/invite", h.redeemInvite)
	api.HandleFunc("POST /v1/feedback", h.postFeedback)
	api.HandleFunc("POST /v1/devices/{id}/push", h.registerPush)
	api.HandleFunc("DELETE /v1/devices/{id}/push", h.deletePush)
	api.HandleFunc("GET /v1/days", h.days)
	api.HandleFunc("GET /v1/days/{day}", h.day)
	api.HandleFunc("GET "+coachBriefPath, h.coachBrief)
	api.HandleFunc("GET /v1/coach/decisions", h.coachDecisions)
	api.HandleFunc("GET /v1/sleep", h.sleepRange)
	api.HandleFunc("GET /v1/sleep/plan", h.sleepPlan)
	api.HandleFunc("GET /v1/workouts", h.workouts)
	api.HandleFunc("GET /v1/workouts/{id}", h.workout)
	api.HandleFunc("GET /v1/trends", h.trends)
	api.HandleFunc("GET /v1/insights", h.insights)
	api.HandleFunc("POST /v1/recompute", h.recompute)
	api.HandleFunc("GET /v1/exercises", h.exercises)
	api.HandleFunc("POST /v1/exercises", h.writeConsent(h.createExercise)) // the six Train writes need consent (D338, writeConsent: warn acts as on); DELETEs and GETs stay open
	api.HandleFunc("PATCH /v1/exercises/{id}", h.writeConsent(h.patchExercise))
	api.HandleFunc("DELETE /v1/exercises/{id}", h.archiveExercise)
	api.HandleFunc("GET /v1/exercises/{id}/history", h.exerciseHistory)
	api.HandleFunc("GET /v1/plans", h.plans)
	api.HandleFunc("GET /v1/plans/today", h.planToday)
	api.HandleFunc("DELETE /v1/plans/enrollment", h.unenroll)
	api.HandleFunc("GET /v1/plans/{id}", h.plan)
	api.HandleFunc("PUT /v1/plans/{id}", h.writeConsent(h.putPlan))
	api.HandleFunc("DELETE /v1/plans/{id}", h.deletePlan)
	api.HandleFunc("POST /v1/plans/{id}/enroll", h.writeConsent(h.enroll))
	api.HandleFunc("GET /v1/sessions", h.sessions)
	api.HandleFunc("GET /v1/sessions/{id}", h.session)
	api.HandleFunc("PUT /v1/sessions/{id}", h.writeConsent(h.putSession))
	api.HandleFunc("DELETE /v1/sessions/{id}", h.deleteSession)
	api.HandleFunc("POST /v1/sessions/{id}/complete", h.writeConsent(h.completeSession))
	api.HandleFunc("GET /v1/behaviors", h.behaviors)
	// Which behaviors are tracked and a custom behavior's name are health data: both writes need the consent gate,
	// before the body (D464); the GETs and the DELETE stay open (the owner's access and erasure).
	api.HandleFunc("PATCH /v1/behaviors", h.writeConsent(h.patchBehaviors))
	api.HandleFunc("POST /v1/behaviors", h.writeConsent(h.createBehavior))
	api.HandleFunc("DELETE /v1/behaviors/{id}", h.deleteBehavior)
	api.HandleFunc("GET /v1/behaviors/impact", h.behaviorImpact)
	api.HandleFunc("GET /v1/journal/{day}", h.journalDay)
	api.HandleFunc("PUT /v1/journal/{day}", h.writeConsent(h.putJournal)) // journal answers are health data: the consent gate, before the body (D464); the GET stays open
	api.HandleFunc("POST /v1/app-attest/challenge", h.attest.challenge)
	api.HandleFunc("POST /v1/app-attest/keys", h.attest.keys)
	api.HandleFunc("POST /v1/app-attest/token", h.attest.token)
	// Nutrition inherits the authenticated v1 chain and has its own rollout flag (D265, D266).
	h.nutritionRoutes(api)
	h.hydrationRoutes(api)
	api.HandleFunc("GET "+recognitionDraftPath, h.getRecognition)
	api.HandleFunc("DELETE "+recognitionDraftPath, h.deleteRecognition)
	api.HandleFunc("DELETE "+recognitionMemoryPath, h.deleteRecognitionMemory)
	api.HandleFunc("POST "+recognitionDraftPath+"/confirm", h.confirmRecognition)
	h.coachingRoutes(api)
	h.recoveryRoutes(api)
	api.HandleFunc("/v1/", httpx.NotFound)
	userPatterns := append(api.Patterns(), ownChainRoutes...)
	if o.routes != nil {
		o.routes(userPatterns)
	}
	lc := h.launchControls(o, controls.Lookup(userPatterns...))
	limits := ratelimit.NewUserLimits()
	authOpts := auth.Options{
		Log:      log,
		Verifier: verifier,
		Limit: func(r *http.Request, p auth.Principal) (string, bool, time.Duration) {
			return limits.Allow(r, p.UserID.String())
		},
		SmokeAllow: smokeAllow, // DELETE /v1/me and the import share these options
	}
	// Account deletion skips the user lookup (a deleted account gets 401 from
	// it) so that a retry after a failed Supabase call still reaches the
	// handler, and its own deadline replaces readTimeout.
	del := http.NewServeMux()
	del.HandleFunc("DELETE /v1/me", h.deleteMe)
	mux.Handle("DELETE /v1/me", auth.Middleware(authOpts, httpx.WithRoutes(del)))
	// The provider's redirect carries no bearer, no app token and no gate: the browser sends it, not the app. It
	// sits outside the /v1/ chain, like the tick, and always answers 302 (D257).
	mux.Handle("GET /v1/connect/{provider}/callback", httpx.Timeout(readTimeout, http.HandlerFunc(h.conn.callback)))
	load := o.loadUser
	if load == nil {
		load = ensureUser(h.st)
	}
	authOpts.OnAuth = auth.LoadUser(load)
	// The order (API.md → Conventions → App Attest, → Launch controls → Which answer wins): the bearer
	// (401) and the per-user limit, the block, the app token, the minimum build and the maintenance
	// pause, the beta gate, then the routes. DELETE /v1/me above (the narrow path) and /v1/admin/*
	// below are not wrapped: they never need an app token.
	attest := appAttestGate(o.attest, log)
	gates := func(next http.Handler) http.Handler { return lc.Block(attest(lc.Launch(next))) }
	mux.Handle("/v1/", auth.Middleware(authOpts, gates(betaGate(o.gate, httpx.Timeout(readTimeout, httpx.WithRoutes(api.ServeMux))))))
	// The training import gets 50 s instead of readTimeout, like a sync (D129).
	mux.Handle("POST /v1/train/import", importRoute(authOpts, o.gate, gates, h.trainImport))
	mux.Handle("POST "+recognitionImagePath, recognitionImageRoute(authOpts, o.gate, gates, h.recognitionImage))
	// The operator's routes: ADMIN_API_KEY, or an allow-listed operator's Supabase token (only with
	// Supabase auth: a local apikey stack admits the key alone); absent without a key.
	if adminCfg.Key != "" {
		opts := adminOptions{Key: adminCfg.Key, Origins: adminCfg.WebOrigins, Timeout: readTimeout, Clients: o.clients}
		if o.authMode == config.AuthSupabase {
			opts.Verifier = verifier
		}
		mux.Handle("/v1/admin/", adminRoutes(h, opts))
		log.Info("admin routes enabled", "token_sign_in", opts.Verifier != nil, "web_origins", len(adminCfg.WebOrigins))
	} else {
		mux.HandleFunc("/v1/admin/", httpx.NotFound)
	}
	mux.HandleFunc("/", httpx.NotFound)
	// Outermost, so the mux's 301 to a cleaned path logs no date either (RFT-75, D305).
	return redactPrivatePath(httpx.RecordRoutes(mux))
}

// readTimeout bounds the work of one API request (reads are a few queries).
const readTimeout = 15 * time.Second

// requestID is the ID Instrument gave this request, for events it causes.
func requestID(r *http.Request) string {
	if f := httpx.Info(r.Context()); f != nil {
		return f.RequestID
	}
	return ""
}

// ensureUser finds or creates the caller's user row from the verified token.
// A deleted account's token is rejected like any other bad token.
// The smoke account's token (D286) never creates a row and must be the account bound in
// smoke_account, checked first on every request and before any write: a wrong SMOKE_USER_ID is a
// 401 that touches no user's row, never a pass.
func ensureUser(st userStore) func(context.Context, auth.Principal) (model.User, error) {
	return func(ctx context.Context, p auth.Principal) (model.User, error) {
		if p.Smoke {
			bound, err := st.IsSmokeAccount(ctx, p.UserID)
			switch {
			case err != nil:
				return model.User{}, err // a 503: cannot tell, so no pass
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

// publisher is what the handlers publish (an events.Bus; a fake in tests).
type publisher interface {
	PublishIngested(ctx context.Context, ev model.IngestedEvent, dedupID string) error
	PublishSessionCompleted(ctx context.Context, ev model.SessionCompletedEvent, dedupID string) error
}

type handler struct {
	photoConfig                       aigateway.Config
	photoGateway                      *aigateway.Gateway
	photoLimit, unsupportedPhotoLimit int
	photoUploadSlots                  chan struct{}
	namesMealPhoto                    func(version, route string) bool // nil uses model.NamesMealPhotoAI.
	photoAdmitted, photoClaimed       func()                           // Tests arrange races before the next dispatch check.

	plusConfig    config.Plus
	plusVerifier  *storekit.Verifier
	plusApple     plusApple
	plusClock     func() time.Time
	partners      partnerConfig
	coachingClock func() time.Time
	st            *store.Store
	launch        *controls.Controls // the launch controls newMux built (D469); nil: none (handler tests)
	bus           publisher
	outbox        *outbox.Outbox // nil in tests: a session's event then goes through bus
	log           *slog.Logger
	cache         *insightCache
	accounts      *accounts
	engine        *scoring.Engine // pure scoring with store lookups, for session completion
	beta          config.Beta
	// Profile policy and request time can be pinned in tests. The policy check also gates
	// sync.fitness_types in /v1/config; nil is model.NamesProfileBody.
	profilePolicyNames func(string) bool
	profileClock       func() time.Time
	agePolicyNames     func(string) bool // nil uses model.NamesRyftAge
	ageSaveBudget      time.Duration     // 0 uses the const ageSaveBudget; tests force a timeout with it
	statusPolicyNames  func(string) bool // nil uses model.NamesAthleteStatus

	hydrationPolicyNames func(string) bool // nil uses model.NamesHydration
	// emails answers the confirmed email of an account, for a code bound to an email; nil: no code binds.
	emails inviteEmails
	// binding says whether email-bound invites work now (the Supabase project confirms emails); nil: they do not.
	binding bindingGate
	// webURL is PUBLIC_WEB_URL, the base of an invite link; "" is config.DefaultPublicWebURL.
	webURL string
	// analytics is GET /v1/config → analytics; nil (served as null) without a project key (D231).
	analytics *model.AnalyticsConfig
	// importFinish is the training import's finish time; 0 is importFinishTimeout (tests
	// shorten it to make a slow finish fail fast).
	importFinish time.Duration
	// attest serves /v1/app-attest/*; nil without the ring: the routes answer 501 (D247).
	attest *appAttest
	// conn serves the Connections routes and the tick's steps (D257).
	conn *connectAPI
	// attestMode is APP_ATTEST, GET /v1/config → app_attest (AA2); "" is off.
	attestMode config.Mode
	// gaps counts unknown barcodes toward the catalog's gap list (D474); nil: nothing is counted.
	gaps *catalogGaps
}

func (h *handler) agePolicy() func(string) bool {
	if h.agePolicyNames != nil {
		return h.agePolicyNames
	}
	return model.NamesRyftAge
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	u, err := h.withSources(r, userOf(r))
	if err == nil {
		u.AccountHint, err = h.accountHint(r, u)
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if u, err = h.withWeight(r, u); err != nil {
		profileFail(w, r, err)
		return
	}
	if u, err = h.withPlus(r, u); err != nil {
		plusRetry(w)
		return
	}
	served, err := h.st.TodayRecommendationEnabled(r.Context(), u.ID)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	serveGuardrailPreference(&u.Notifications, served)
	h.serveUser(w, r, u)
}

func (h *handler) serveUser(w http.ResponseWriter, r *http.Request, u model.User) {
	// D436: the served detail and its focus list (never null), whoever loaded the row; idempotent after scanUser.
	u.GoalDetail = goals.Served(u.Goal, u.GoalDetail)
	u.FocusMetrics = goals.Focus(u.GoalDetail)
	choices, err := h.st.AIConsents(r.Context(), u.ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	u.AIConsents = choices
	all, err := h.st.Flags(r.Context())
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if flags.Enabled(all, model.FlagNutritionRecognitionMemory, u.ID) {
		enabled, err := h.st.RecognitionMemoryEnabled(r.Context(), u.ID)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		u.RecognitionMemory = &model.RecognitionMemorySetting{
			Enabled: enabled, Applies: h.photoPolicy().AIGranted(choices[model.AIPurposeMealPhoto],
				flags.AllowListed(all, model.FlagNutritionRecognition, u.ID)),
		}
	}
	httpx.WriteJSON(w, 200, u)
}

// withPlus adds User.plus, which every answer that carries a User has from B2 on (D362: always present).
func (h *handler) withPlus(r *http.Request, u model.User) (model.User, error) {
	entitlement := model.Plus{}
	if h.plusVerifier != nil {
		var err error
		if entitlement, err = h.plusEntitlement(r.Context(), u.ID, h.plusNow()); err != nil {
			return u, err
		}
	}
	u.Plus = &entitlement
	return u, nil
}

// sourcesWindow is how far back User.sources looks.
const sourcesWindow = 30 * 24 * time.Hour

// withSources adds User.sources, which the per-request user row does not load.
func (h *handler) withSources(r *http.Request, u model.User) (model.User, error) {
	src, err := h.st.UserSources(r.Context(), u.ID, time.Now().Add(-sourcesWindow))
	for i := range src {
		switch src[i].Origin {
		case "":
			src[i].Origin = model.OriginHealthKit
		case model.OriginDirect:
			// A direct source is stored under its reserved name; the app sees the provider's, and no bundle id.
			if p, ok := connect.ProviderOfSource(src[i].Name); ok && h.conn != nil {
				src[i].Name, src[i].BundleID = h.conn.reg.DisplayName(p), nil
			}
		}
	}
	u.Sources = src
	return u, err
}

func (h *handler) patchMe(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	if h.profileClock != nil {
		now = h.profileClock()
	}
	var p model.UserPatch
	if err := httpx.ReadJSON(w, r, &p, httpx.MaxBodyDefault); err != nil {
		if errors.Is(err, httpx.ErrNUL) && p.GoalDetail.Value != nil && strings.ContainsRune(*p.GoalDetail.Value, 0) {
			httpx.WriteError(w, 422, "invalid goal_detail")
			return
		}
		httpx.WriteDecodeError(w, err)
		return
	}
	if p.MaxHR != nil && (*p.MaxHR < 100 || *p.MaxHR > 230) {
		httpx.WriteError(w, 422, "max_hr out of range")
		return
	}
	if p.SleepBaseMin != nil && (*p.SleepBaseMin < 240 || *p.SleepBaseMin > 720) {
		httpx.WriteError(w, 422, "sleep_base_min out of range")
		return
	}
	if p.SleepBaseMin != nil && p.SleepBaseManual != nil && !*p.SleepBaseManual {
		httpx.WriteError(w, 422, "sleep_base_min sets the baseline by hand; it cannot go with sleep_base_manual false")
		return
	}
	if p.MaxHR != nil && p.MaxHRManual != nil && !*p.MaxHRManual {
		httpx.WriteError(w, 422, "max_hr sets it by hand; it cannot go with max_hr_manual false")
		return
	}
	year := now.UTC().Year()
	if p.BirthYear != nil && !scoring.ValidBirthYear(*p.BirthYear, year) {
		httpx.WriteError(w, 422, fmt.Sprintf("birth_year must be %d to %d", scoring.MinBirthYear, year-scoring.MinAge))
		return
	}
	// The estimate for the birth year in effect after this patch (D81).
	var estimate *int
	if birth := cmp.Or(p.BirthYear, userOf(r).BirthYear); birth != nil {
		e := scoring.EstimatedMaxHR(*birth, year)
		estimate = &e
	}
	if p.TZ != nil {
		if !model.ValidTZ(*p.TZ) {
			httpx.WriteError(w, 422, "tz must be an IANA time zone name")
			return
		}
	}
	if p.GoalDetail.Set {
		if _, err := goals.GoalForDetail(p.GoalDetail.Value, p.Goal.Value, p.Goal.Set); err != nil {
			httpx.WriteError(w, 422, err.Error())
			return
		}
	} else if p.Goal.Value != nil && !scoring.ValidGoal(*p.Goal.Value) {
		httpx.WriteError(w, 422, "invalid goal")
		return
	}
	if p.Sex.Value != nil && !scoring.ValidSex(*p.Sex.Value) {
		httpx.WriteError(w, 422, "invalid sex")
		return
	}
	if p.WeightKG.Value != nil && !scoring.ValidWeightKG(*p.WeightKG.Value) {
		httpx.WriteError(w, 422, "weight_kg out of range")
		return
	}
	current := userOf(r)
	if !p.RecognitionMemory.IsZero() {
		all, err := h.st.Flags(r.Context())
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if !flags.Enabled(all, model.FlagNutritionRecognitionMemory, current.ID) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "recognition memory is unavailable")
			return
		}
		if p.RecognitionMemory.Enabled == nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "recognition_memory.enabled is required")
			return
		}
	}
	namesProfileBody := h.profilePolicy()
	if p.SetsProfileBody() && (current.Consent == nil || !namesProfileBody(current.Consent.PolicyVersion)) {
		profileConsentRequired(w, r)
		return
	}
	if p.WeightKG.Value != nil {
		p.WeightKG.Value = ptr(scoring.RoundWeightKG(*p.WeightKG.Value))
	}
	served, err := h.st.TodayRecommendationEnabled(r.Context(), current.ID)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	u, err := h.st.UpdateUserAt(r.Context(), current.ID, p, estimate, now, namesProfileBody)
	if errors.Is(err, store.ErrProfileConsentRequired) {
		profileConsentRequired(w, r)
		return
	}
	if err != nil {
		profileFail(w, r, err)
		return
	}
	h.cache.forget(u.ID) // max_hr and the baseline feed cards
	if u, err = h.withSources(r, u); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if u, err = h.withWeight(r, u); err != nil {
		profileFail(w, r, err)
		return
	}
	if u, err = h.withPlus(r, u); err != nil {
		plusRetry(w)
		return
	}
	serveGuardrailPreference(&u.Notifications, served)
	h.serveUser(w, r, u)
}

// recomputeEvery is the minimum gap between two recompute requests of a user.
const recomputeEvery = time.Minute

// recompute asks scoring (an ingested event) to rebuild a date range, oldest first.
// Use it after a big HealthKit backfill or after changing max_hr / sleep base.
func (h *handler) recompute(w http.ResponseWriter, r *http.Request) {
	var req model.RecomputeRequest
	if err := httpx.ReadJSON(w, r, &req, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	for _, d := range []string{req.From, req.To} {
		if _, err := time.Parse(dayLayout, d); err != nil {
			httpx.WriteError(w, 422, "from/to must be YYYY-MM-DD")
			return
		}
	}
	if req.From > req.To {
		httpx.WriteError(w, 422, "from must be <= to")
		return
	}
	if n, _ := scoring.RangeDays(req.From, req.To); n > scoring.MaxRangeDays {
		httpx.WriteError(w, 422, fmt.Sprintf("range too large (max %d days)", scoring.MaxRangeDays))
		return
	}
	u := userOf(r)
	// One recompute per user per minute across all replicas: each one can
	// queue 400 days of scoring on the single scoring consumer.
	ok, err := h.st.TryRequestRecompute(r.Context(), u.ID, recomputeEvery)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(recomputeEvery.Seconds())))
		httpx.WriteError(w, http.StatusTooManyRequests, "a recompute was requested less than a minute ago")
		return
	}
	h.rescoreStaleCheckins(r) // a model bump rescores stored check-ins here (D292)
	ev := model.IngestedEvent{UserID: u.ID, Days: []string{req.From, req.To}, Reason: "recompute", RequestID: requestID(r)}
	dedup := fmt.Sprintf("recompute:%s:%s:%s", u.ID, req.From, req.To)
	if err := h.bus.PublishIngested(r.Context(), ev, dedup); err != nil {
		h.log.ErrorContext(r.Context(), "publish recompute", "err", err)
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "queue unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "queued", "from": req.From, "to": req.To})
}
