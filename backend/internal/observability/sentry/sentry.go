package sentryx

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"

	"github.com/timkrebs/ryft/internal/httpx"
)

// FlushTimeout bounds the last delivery attempt during service shutdown.
const FlushTimeout = 2 * time.Second

var buildRelease string // Set by the service image's linker flags.

var euDSN = regexp.MustCompile(`^https://[0-9a-f]{32}@o[0-9]+\.ingest\.de\.sentry\.io/[0-9]+$`)
var environmentName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var releaseName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type settings struct {
	dsn, environment, release string
	rate                      float64
}

func loadSettings() (settings, error) {
	cfg := settings{
		dsn:         os.Getenv("SENTRY_DSN"),
		environment: os.Getenv("SENTRY_ENVIRONMENT"),
		release:     os.Getenv("SENTRY_RELEASE"),
		rate:        1,
	}
	if cfg.dsn != "" && !euDSN.MatchString(cfg.dsn) {
		return settings{}, errors.New("SENTRY_DSN must be empty or a Sentry EU HTTPS DSN")
	}
	if cfg.environment == "" {
		cfg.environment = "local"
	}
	if !environmentName.MatchString(cfg.environment) {
		return settings{}, errors.New("SENTRY_ENVIRONMENT must be a lowercase environment name")
	}
	if cfg.release == "" {
		cfg.release = buildRelease
	}
	// The release goes on every event: a commit SHA or a short label, never free text.
	if cfg.release != "" && !releaseName.MatchString(cfg.release) {
		return settings{}, errors.New("SENTRY_RELEASE must be a commit SHA or a short label ([A-Za-z0-9._-], at most 64)")
	}
	if cfg.environment == "production" {
		cfg.rate = 0.1
	}
	if raw := os.Getenv("SENTRY_TRACES_SAMPLE_RATE"); raw != "" {
		rate, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(rate) || rate < 0 || rate > 1 {
			return settings{}, errors.New("SENTRY_TRACES_SAMPLE_RATE must be a number in [0,1]")
		}
		cfg.rate = rate
	}
	return cfg, nil
}

// Monitor holds the service's client. A nil monitor leaves handlers unchanged.
type Monitor struct {
	client *sentry.Client
}

// Init reads the environment and opens the service's client when a DSN is set.
// The returned shutdown flushes pending events for at most FlushTimeout, or does
// nothing when disabled. It never calls Close: with the SDK's own transport that
// waits for its telemetry processor (5 s) and a send in flight (its client's 30 s),
// past Cloud Run's budget, and the process exits right after anyway.
func Init(service string) (*Monitor, func(), error) {
	cfg, err := loadSettings()
	if err != nil {
		return nil, nil, err
	}
	if cfg.dsn == "" {
		return nil, func() {}, nil
	}
	client, err := sentry.NewClient(clientOptions(service, cfg))
	if err != nil {
		// SDK errors may include the invalid value.
		return nil, nil, errors.New("could not initialize Sentry")
	}
	return &Monitor{client: client}, func() { client.Flush(FlushTimeout) }, nil
}

type requestKey struct{}

type requestState struct {
	original *http.Request
	probe    bool
	route    string // the ServeMux pattern, from httpx's route sink
}

func clientOptions(service string, cfg settings) sentry.ClientOptions {
	scrub := func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
		if clientError(event.Tags["status"]) {
			return nil
		}
		clean := scrubEvent(event)
		// The SDK guesses a release from the checkout when its option is empty.
		clean.Environment, clean.ServerName, clean.Release = cfg.environment, service, cfg.release
		return clean
	}
	return sentry.ClientOptions{
		Dsn:         cfg.dsn,
		Environment: cfg.environment,
		Release:     cfg.release,
		ServerName:  service,
		// SendDefaultPII stays false (its zero value): it is deprecated and ignored once
		// DataCollection is set, whose defaults collect bodies, query strings and headers
		// through a denylist. Turn every category off; the scrubbers stay the real barrier.
		DataCollection:   noDataCollection(),
		AttachStacktrace: true,
		// Logs leave only through a Sentry log handler, which no service installs;
		// drop logs and metrics anyway, so a later integration cannot start them.
		BeforeSendLog:    func(*sentry.Log) *sentry.Log { return nil },
		BeforeSendMetric: func(*sentry.Metric) *sentry.Metric { return nil },
		EnableTracing:    true,
		TracesSampler: func(sc sentry.SamplingContext) float64 {
			if state, _ := sc.Span.Context().Value(requestKey{}).(*requestState); state != nil && state.probe {
				return 0
			}
			return cfg.rate
		},
		TraceIgnoreStatusCodes: [][]int{{400, 499}},
		DisableClientReports:   true,
		BeforeSend: func(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
			if hint != nil && hint.RecoveredException == http.ErrAbortHandler { //nolint:errorlint // identity, as in net/http
				return nil
			}
			return scrub(event, hint)
		},
		BeforeSendTransaction: scrub,
		BeforeBreadcrumb:      scrubBreadcrumb,
	}
}

func noDataCollection() *sentry.DataCollection {
	off := func() *sentry.KeyValueCollectionBehavior {
		return &sentry.KeyValueCollectionBehavior{Mode: sentry.CollectionOff}
	}
	return &sentry.DataCollection{
		UserInfo:    sentry.Set(false),
		Cookies:     off(),
		HTTPHeaders: &sentry.HeaderCollectionConfig{Request: off(), Response: off()},
		HTTPBodies:  []sentry.BodyType{},
		QueryParams: off(),
	}
}

// Middleware reports panics and 5xx responses while preserving the original handler.
func (m *Monitor) Middleware(next http.Handler) http.Handler {
	if m == nil {
		return next
	}
	sdk := sentryhttp.New(sentryhttp.Options{Repanic: true, WaitForDelivery: false})
	wrapped := sdk.Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serve(next, w, r)
	}))
	service := m.client.Options().ServerName
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := methodTag(r.Method)
		scope := sentry.NewScope()
		scope.SetTag("service", service)
		scope.SetTag("method", method)
		hub := sentry.NewHub(m.client, scope)
		state := &requestState{original: r, probe: httpx.IsLive(r) || httpx.IsReady(r)}
		ctx := context.WithValue(sentry.SetHubOnContext(r.Context(), hub), requestKey{}, state)
		ctx = httpx.WithRouteSink(ctx, func(pattern string) { state.route = pattern })
		// Give the SDK only what it needs to start a local span. It otherwise reads
		// headers for trace propagation and can buffer the body for a panic event.
		sdkRequest := &http.Request{Method: method, URL: &url.URL{}, ProtoMajor: r.ProtoMajor}
		wrapped.ServeHTTP(w, sdkRequest.WithContext(ctx))
	})
}

func serve(next http.Handler, w http.ResponseWriter, sdkRequest *http.Request) {
	ctx := sdkRequest.Context()
	state := ctx.Value(requestKey{}).(*requestState)
	hub := sentry.GetHubFromContext(ctx)
	span := sentry.TransactionFromContext(ctx)
	// The pinned HTTP SDK's wrapper tracks the first response status and unwraps
	// for http.ResponseController, including the upload read deadlines.
	response, _ := w.(interface{ Status() int })
	var failure *sentry.Event
	completed := false
	defer func() {
		status := http.StatusOK
		if response != nil {
			status = response.Status()
		}
		if !completed && status == http.StatusOK {
			status = http.StatusInternalServerError
		}
		route := routeTag(state.route)
		hub.Scope().SetTag("route", route)
		hub.Scope().SetTag("status", strconv.Itoa(status))
		span.Name, span.Source = route, sentry.SourceRoute
		span.SetTag("route", route)
		span.SetTag("status", strconv.Itoa(status))
		// Health probes never report (an outage would turn every uptime check into an
		// event), and neither does a 503 written directly: the start gate's "starting",
		// a push before Google's keys arrived, a readiness check. Those are load and
		// start-up, retried by design. httpx.Fail's 503 (a timeout) carries its cause
		// in failure and still reports.
		if completed && serverError(status) && !state.probe && (failure != nil || status != http.StatusServiceUnavailable) {
			if failure == nil {
				// Push retries and other direct 5xx responses log their own cause.
				failure = hub.Client().EventFromException(errors.New(http.StatusText(status)), sentry.LevelError)
			}
			hub.CaptureEvent(failure)
		}
	}()
	ctx = httpx.WithServerErrorCapture(ctx, func(_ int, err error) {
		if failure == nil {
			// Take the stack at Fail and send only after seeing the response status.
			failure = hub.Client().EventFromException(err, sentry.LevelError)
		}
	})
	next.ServeHTTP(w, state.original.WithContext(ctx))
	completed = true
}

func serverError(status int) bool { return status >= 500 && status < 600 }

func clientError(status string) bool {
	code, err := strconv.Atoi(status)
	return err == nil && code >= 400 && code < 500
}
