package controls

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

// Class is what the launch controls do with one route.
type Class struct {
	// Narrow is the narrow path (docs/API.md → Launch controls → Account block): answered for a blocked account
	// and below the hard minimum build.
	Narrow bool
	// Config is GET /v1/config: answered below the hard minimum (it reports app_update), refused when blocked.
	Config bool
	// Scope is the maintenance scope of the route (a model.Scope* value but ScopeAll); "" = never paused.
	Scope string
	// BodyBlock: Block lets a blocked account through and the handler decides from the body (ingest's sync: a page
	// of deletions only is applied, anything else is RefuseBlocked before anything is stored; review SEC3).
	BodyBlock bool
}

// The classes a Table holds.
var (
	Plain      = Class{}
	NarrowPath = Class{Narrow: true}
	ConfigRead = Class{Config: true}
)

// In is the class of a route the scope pauses.
func In(scope string) Class { return Class{Scope: scope} }

// InBodyBlock is In(scope) for a route whose handler decides a blocked account's request from its body.
func InBodyBlock(scope string) Class { return Class{Scope: scope, BodyBlock: true} }

// Table is a service's classification of its user routes, by ServeMux pattern. A pattern missing from it is
// Plain: a block and the hard minimum refuse it, no pause covers it. Each service's test fails on a missing one.
type Table map[string]Class

// Pauses reads every stored pause of a known scope (store.MaintenancePauses).
type Pauses func(ctx context.Context) ([]model.AdminMaintenancePause, error)

// pauseReadTimeout bounds the separate reads of the pause state (GET /v1/config, the workers); past it the state
// is unknown (closed). A covered request reads on its own deadline instead (admitScope).
const pauseReadTimeout = 3 * time.Second

// unknownRetryAfter is the Retry-After of a 503 whose pause state could not be read.
const unknownRetryAfter = 30

// The answers' fixed texts: none holds a value of the request, an account or a reason.
const (
	msgBlocked          = "this account is on hold: nothing was deleted; export, consent withdrawal and account deletion stay available"
	msgUpdateRequired   = "this app build is no longer supported: update the app"
	msgMaintenance      = "this part of the service is paused for maintenance: send the same request again after Retry-After"
	msgMaintenanceState = "the maintenance state could not be read: send the same request again after Retry-After"
)

// Controls are one service's launch controls.
type Controls struct {
	Service string // "api" or "ingest": the metric's label
	// Lookup gives a request's ServeMux pattern (the user chain's muxes); Table classifies it.
	Lookup func(*http.Request) string
	Table  Table
	// Pauses reads the pause state; nil reads nothing and pauses nothing (a mux built without a database in tests).
	Pauses Pauses
	Builds config.AppMinBuild
	Log    *slog.Logger // nil: slog.Default()
}

// Class is the request's route class.
func (c *Controls) Class(r *http.Request) Class {
	if c == nil || c.Lookup == nil {
		return Plain
	}
	return c.Table[c.Lookup(r)]
}

// Block answers 403 account_blocked for a blocked account outside the narrow path. It runs right after the user
// row is loaded (auth.LoadUser), before App Attest and every gate. Without a user row (a chain that loads none)
// it passes: there is no block to read.
func (c *Controls) Block(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := auth.UserFrom(r.Context()); ok && u.Blocked() && !c.Class(r).Narrow && !c.Class(r).BodyBlock {
			c.RefuseBlocked(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RefuseBlocked writes 403 account_blocked: for Block, and for a narrow route's part that is not on the narrow
// path (a granted AI consent).
func (c *Controls) RefuseBlocked(w http.ResponseWriter, r *http.Request) {
	c.count(model.CodeAccountBlocked, "none", "none")
	httpx.WriteCodedError(w, r, http.StatusForbidden, model.CodeAccountBlocked, msgBlocked)
}

// Launch answers 403 update_required below the hard minimum (except the narrow path and GET /v1/config), then 503
// maintenance on a route whose scope, or all, is paused, or whose pause state cannot be read. It runs after App
// Attest and before the invite gate; it never reads the body.
func (c *Controls) Launch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		class := c.Class(r)
		if !class.Narrow && !class.Config && c.BelowHard(r) {
			c.RefuseUpdate(w, r)
			return
		}
		if class.Scope != "" && !c.admitScope(w, r, class.Scope) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// BelowHard says whether the request's X-RYFT-App-Build is below APP_MIN_BUILD_HARD. A missing or malformed header,
// or no hard minimum, is never below.
func (c *Controls) BelowHard(r *http.Request) bool {
	if c == nil || c.Builds.Hard == "" {
		return false
	}
	b := gate.AppBuild(r)
	return b != "" && config.CompareBuild(b, c.Builds.Hard) < 0
}

// RefuseUpdate writes 403 update_required.
func (c *Controls) RefuseUpdate(w http.ResponseWriter, r *http.Request) {
	c.count(model.CodeUpdateRequired, "none", "none")
	httpx.WriteCodedError(w, r, http.StatusForbidden, model.CodeUpdateRequired, msgUpdateRequired)
}

// admitScope reads the pause state for a request of scope and answers 503 maintenance when the scope or all is
// paused, or when the state cannot be read. True when the request may go on. The read runs on the request's own
// context and deadline (the service's request timeout, the client's hang-up), not a budget of its own: a slow
// database makes the request slow, as its handler's queries would, instead of a 503 unknown (review SRE2).
func (c *Controls) admitScope(w http.ResponseWriter, r *http.Request, scope string) bool {
	if c.Pauses == nil {
		return true
	}
	pauses, err := c.Pauses(r.Context())
	if err != nil {
		// Closed for this scope only: a failed read never lifts a pause. The error is the database's, never a
		// value of the request. An error line (Sentry): unknown is a fault, not the operator's pause.
		c.log().ErrorContext(r.Context(), "maintenance state unknown", "scope", scope, "err", err)
		c.refuseMaintenance(w, r, scope, model.MaintenanceStateUnknown, unknownRetryAfter)
		return false
	}
	if named, retry, paused := Covering(pauses, scope); paused {
		c.refuseMaintenance(w, r, named, model.MaintenancePaused, retry)
		return false
	}
	return true
}

// Paused is the pause state for a worker of scope (notify's pushes, scoring, the connection ticks): true when
// scope or all is paused. It reads on every call, at most 3 s, like a request. A nil read pauses nothing (a service
// built without a database in tests). A failed read returns true with the error: closed for that scope, never open;
// the caller sends, claims and processes nothing, and a Pub/Sub handler returns the error so the event comes again.
func Paused(ctx context.Context, read Pauses, scope string) (bool, error) {
	if read == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pauseReadTimeout)
	defer cancel()
	pauses, err := read(ctx)
	if err != nil {
		return true, err
	}
	_, _, paused := Covering(pauses, scope)
	return paused, nil
}

// The causes of metrics.LaunchSkips, a closed set.
const (
	CausePaused  = "paused"
	CauseBlocked = "blocked"
	CauseUnknown = "unknown" // the pause state could not be read
)

// Skipped counts one piece of a worker's work the launch controls held back (metrics.LaunchSkips). work is the
// service's own closed name of the step; never an account.
func Skipped(service, work, cause string) {
	metrics.LaunchSkips.WithLabelValues(service, work, cause).Inc()
}

// Cause is CausePaused for a read that worked and CauseUnknown for one that failed.
func Cause(err error) string {
	if err != nil {
		return CauseUnknown
	}
	return CausePaused
}

// Covering says whether the pauses cover a route of scope, which scope the 503 names and its Retry-After: the
// route's own scope when it is paused (with the larger Retry-After when all is paused as well), else all.
func Covering(pauses []model.AdminMaintenancePause, scope string) (named string, retryAfterSec int, paused bool) {
	var own, all *model.AdminMaintenancePause
	for i := range pauses {
		switch pauses[i].Scope {
		case scope:
			own = &pauses[i]
		case model.ScopeAll:
			all = &pauses[i]
		}
	}
	switch {
	case own != nil && all != nil:
		return scope, max(own.RetryAfterSec, all.RetryAfterSec), true
	case own != nil:
		return scope, own.RetryAfterSec, true
	case all != nil:
		return model.ScopeAll, all.RetryAfterSec, true
	}
	return "", 0, false
}

func (c *Controls) refuseMaintenance(w http.ResponseWriter, r *http.Request, scope, state string, retryAfterSec int) {
	c.count(model.CodeMaintenance, scope, state)
	if state == model.MaintenancePaused {
		// Only the operator's pause is an expected 503; an unknown state is a fault and counts against availability.
		httpx.MarkExpectedUnavailable(r)
	}
	httpx.SetCode(r, model.CodeMaintenance)
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSec))
	msg := msgMaintenance
	if state != model.MaintenancePaused {
		msg = msgMaintenanceState
	}
	code := model.CodeMaintenance
	httpx.WriteJSON(w, http.StatusServiceUnavailable, model.APIError{Error: msg, Code: &code, Scope: &scope, State: &state,
		RequestID: w.Header().Get(httpx.RequestIDHeader)})
}

// AppUpdate is GET /v1/config → app_update for the request.
func (c *Controls) AppUpdate(r *http.Request) model.AppUpdate {
	var b config.AppMinBuild
	if c != nil {
		b = c.Builds
	}
	out := model.AppUpdate{State: model.AppUpdateNone, SoftMinBuild: orNil(b.Soft), HardMinBuild: orNil(b.Hard)}
	if b.Soft == "" && b.Hard == "" {
		return out // no minimum applies to any build
	}
	build := gate.AppBuild(r)
	switch {
	case build == "":
		out.State = model.AppUpdateUnknown
	case b.Hard != "" && config.CompareBuild(build, b.Hard) < 0:
		out.State = model.AppUpdateHard
	case b.Soft != "" && config.CompareBuild(build, b.Soft) < 0:
		out.State = model.AppUpdateSoft
	}
	return out
}

// MaintenanceState is GET /v1/config → maintenance: the pauses, or state unknown with nothing listed when they
// cannot be read (the config itself never fails because of it).
func (c *Controls) MaintenanceState(ctx context.Context) model.MaintenanceState {
	out := model.MaintenanceState{State: model.MaintenanceKnown, Paused: []model.MaintenancePause{}}
	if c == nil || c.Pauses == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, pauseReadTimeout)
	defer cancel()
	pauses, err := c.Pauses(ctx)
	if err != nil {
		c.log().ErrorContext(ctx, "maintenance state unknown", "scope", "config", "err", err)
		return model.MaintenanceState{State: model.MaintenanceUnknown, Paused: []model.MaintenancePause{}}
	}
	for _, p := range pauses {
		out.Paused = append(out.Paused, model.MaintenancePause{Scope: p.Scope, RetryAfterSec: p.RetryAfterSec, Since: p.Since})
	}
	return out
}

// LoadBuilds reads APP_MIN_BUILD_SOFT and APP_MIN_BUILD_HARD for a service's start-up: a malformed value is one
// error line and counts as empty (no minimum), never a refused start. The info line names the minimums, which are
// the operator's settings, not anyone's build.
func LoadBuilds(log *slog.Logger, getenv func(string) string) config.AppMinBuild {
	m, errs := config.LoadAppMinBuild(getenv)
	for _, err := range errs {
		log.Error("app min build", "err", err)
	}
	log.Info("app min build", "soft", m.Soft, "hard", m.Hard)
	return m
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (c *Controls) count(code, scope, state string) {
	service := ""
	if c != nil {
		service = c.Service
	}
	metrics.LaunchRefusals.WithLabelValues(code, scope, state, service).Inc()
}

func (c *Controls) log() *slog.Logger {
	if c != nil && c.Log != nil {
		return c.Log
	}
	return slog.Default()
}
