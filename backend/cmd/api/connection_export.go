package main

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// GET /v1/me/connections/{provider}/export (D466): what the account's connection to the provider delivered, paged.
// A read of one's own data: no consent, whatever the flag connect.<provider> and whether the provider is served,
// configured or accepting now, and outside the beta gate (isConnectionExport); the App Attest check applies.

// knownProvider says whether the server knows provider at all: one GET /v1/me/connections → providers names, or one
// this server is configured with (the fake on a local stack). Never a flag, the preview or the consent.
func (c *connectAPI) knownProvider(provider string) bool {
	if !connect.ValidProvider(provider) || provider == connect.ReservedProvider {
		return false
	}
	if slices.Contains(catalogProviders, provider) {
		return true
	}
	_, ok := c.reg.Get(provider)
	return ok
}

// isConnectionExport says whether r is GET /v1/me/connections/{provider}/export: exempt from the beta gate like the
// two account exports (it keeps the App Attest check).
func isConnectionExport(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/me/connections/")
	if !ok {
		return false
	}
	p, ok := strings.CutSuffix(rest, "/export")
	return ok && p != "" && !strings.Contains(p, "/")
}

// exportQuery reads after and limit: each at most once, nothing else.
func exportQuery(raw string) (after string, limit int, ok bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "", 0, false
	}
	for key, values := range q {
		if (key != "after" && key != "limit") || len(values) != 1 {
			return "", 0, false
		}
	}
	limit = model.ConnectionExportDefaultLimit
	if q.Has("limit") {
		if limit, err = strconv.Atoi(q.Get("limit")); err != nil {
			return "", 0, false
		}
	}
	if limit < 1 || limit > model.ConnectionExportMaxLimit {
		return "", 0, false
	}
	if q.Has("after") {
		if after = q.Get("after"); after == "" {
			return "", 0, false
		}
	}
	return after, limit, true
}

func (c *connectAPI) export(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), userOf(r)
	w.Header().Set("Cache-Control", "no-store")
	name := r.PathValue("provider")
	if !c.knownProvider(name) {
		metrics.ConnectExports.WithLabelValues(connect.ReservedProvider, "unknown_provider").Inc()
		httpx.WriteCodedError(w, r, http.StatusNotFound, model.CodeUnknownProvider, "this provider is not known")
		return
	}
	after, limit, ok := exportQuery(r.URL.RawQuery)
	if !ok {
		metrics.ConnectExports.WithLabelValues(name, "invalid").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "after must be a previous page's next_after and limit 1-5000")
		return
	}
	page, err := c.st.ExportConnection(ctx, u.ID, name, after, limit)
	switch {
	case errors.Is(err, store.ErrConnectionExportInvalid):
		metrics.ConnectExports.WithLabelValues(name, "invalid").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "after must be a previous page's next_after and limit 1-5000")
		return
	case err != nil:
		// Never a partial page: a failed read is a 5xx and the app starts the page again.
		metrics.ConnectExports.WithLabelValues(name, "error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	out := model.ConnectionExportPage{Provider: name, SleepSegments: page.Sleep, Samples: page.Samples,
		Workouts: []model.ConnectionExportWorkout{}, NextAfter: page.NextAfter}
	if out.SleepSegments == nil {
		out.SleepSegments = []model.ConnectionExportSleepSegment{}
	}
	if out.Samples == nil {
		out.Samples = []model.ConnectionExportSample{}
	}
	if page.Connection != nil {
		conn := c.toModel(*page.Connection)
		out.Connection = &conn
	}
	metrics.ConnectExports.WithLabelValues(name, "ok").Inc()
	// The provider and counts only: never the account, a record id or a value.
	c.log.InfoContext(ctx, "connect export", "provider", name, "sleep_segments", len(out.SleepSegments),
		"samples", len(out.Samples), "connected", out.Connection != nil, "last_page", out.NextAfter == nil)
	httpx.WriteJSON(w, http.StatusOK, out)
}
