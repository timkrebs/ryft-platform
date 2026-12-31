package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// -inventory (docs/OPERATIONS.md → Garmin: the inventory): one account's Garmin link, consent and permissions, and
// per local wake day, signal and source what arrived, what is stored and whether the day has a value, read only.
// With SCORES_DATABASE_URL (ryft_api) it also reads the stored score per day: presence and closed labels only.
// It prints states, yes/no, whole hours and dates only: never a value, a record id, the account or a payload.

// dayRule is scoring's own read of a day's overnight signals: the path of the stored value GET /v1/days/{day}
// returns (daily_scores itself is not readable as ryft_ingest).
var dayRule = store.DayRule{Start: scoring.DayStart, Span: scoring.OvernightSpan, Overnight: scoring.OvernightOf, Source: scoring.OvernightSource,
	HRV: scoring.InventoryHRV, HRVReading: scoring.HRVReading}

// doInventory reads everything first and prints only when every read worked: a failed step prints nothing on
// stdout. scoresURL is SCORES_DATABASE_URL: "" leaves the stored scores unread (not an error).
func doInventory(ctx context.Context, st *store.Store, user uuid.UUID, from, to, scoresURL string, stdout, stderr io.Writer) int {
	p := garmin.New(garmin.Config{}) // the series off: a payload only places its delivery on a day
	inv, err := st.GarminInventory(ctx, user, from, to, nightRule, dayRule, func(kind string, raw []byte) (connect.Records, error) {
		return p.ParseRecord(kind, raw)
	})
	if errors.Is(err, store.ErrNotFound) {
		fmt.Fprintln(stderr, "garmin-replay: no such account, nothing read")
		return 1
	}
	if err != nil {
		return failed(stderr, err)
	}
	var scores []store.InventoryScore // nil: not read
	if scoresURL != "" {
		pool, err := db.Connect(ctx, scoresURL, 1)
		if err != nil {
			fmt.Fprintln(stderr, "garmin-replay: no connection for the stored scores, nothing changed")
			return exitDatabase
		}
		defer pool.Close()
		if scores, err = store.New(pool).InventoryScores(ctx, user, from, to); err != nil {
			return failed(stderr, err)
		}
	}
	writeInventory(stdout, inv, scores, from, to, permissionLabel(p))
	return 0
}

// permissionLabel is our own name for a permission, by what the adapter lets it carry: "health" (sleep, HRV, the
// daily summaries' kinds), "activity" (workouts), "other" for a name that carries nothing. The provider's own
// strings are never printed.
func permissionLabel(p *garmin.Provider) func(string) string {
	return func(name string) string {
		switch {
		case p.Covers(connect.KindSleep, []string{name}):
			return "health"
		case p.Covers(connect.KindActivity, []string{name}):
			return "activity"
		}
		return "other"
	}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// date prints a stored version or day only when it is a date, else "other".
func date(s string) string {
	if t, err := time.Parse(time.DateOnly, s); err == nil && t.Format(time.DateOnly) == s {
		return s
	}
	return "other"
}

// permissionNames are the names' labels, each once, sorted.
func permissionNames(names []string, label func(string) string) string {
	set := map[string]bool{}
	for _, n := range names {
		set[label(n)] = true
	}
	if len(set) == 0 {
		return "none"
	}
	return strings.Join(slices.Sorted(maps.Keys(set)), ", ")
}

var sourceLabel = map[string]string{store.InventoryDirect: "direct", store.InventoryApple: "apple"}

const rowFormat = "%-10s  %-11s  %-6s  %-5s  %-10s  %-4s  %-6s  %-6s  %-5s  %-7s  %-7s  %s\n"

func writeDays(w io.Writer, days []store.InventoryDay) {
	fmt.Fprintf(w, rowFormat, "day", "signal", "source", "deliv", "state", "left", "stored", "window", "value", "summary", "sum_win",
		"reason")
	for _, d := range days {
		for _, sig := range store.InventorySignals {
			for _, src := range store.InventorySources {
				c := d.Cells[store.InventoryKey{Signal: sig, Source: src}]
				deliv, state, left := "n/a", "n/a", "-"
				if src == store.InventoryDirect {
					deliv, state = yesNo(c.Delivery), "-"
					if c.State != "" {
						state = c.State
					}
				}
				if c.HoursLeft >= 0 {
					left = fmt.Sprintf("%dh", c.HoursLeft)
				}
				reason := c.Reason
				if c.Value {
					reason = "-"
				}
				// The night summary is Garmin's HRV only.
				summary, sumWin := "n/a", "n/a"
				if sig == store.InventoryHRV && src == store.InventoryDirect {
					summary, sumWin = yesNo(c.Summary), yesNo(c.SummaryInWindow)
				}
				fmt.Fprintf(w, rowFormat, d.Day, sig, sourceLabel[src], deliv, state, left, yesNo(c.Stored), yesNo(c.InWindow),
					yesNo(c.Value), summary, sumWin, reason)
			}
		}
	}
}

// writeInventory prints inv; scores is the stored scores per wake day, nil when SCORES_DATABASE_URL is unset (a read
// returns one per day of the window, never none).
func writeInventory(w io.Writer, inv store.Inventory, scores []store.InventoryScore, from, to string, label func(string) string) {
	fmt.Fprintln(w, "inventory: read only, nothing written")
	link := inv.Link == "connected" || inv.Link == "needs_reauth"
	zone := inv.Zone
	if !inv.ZoneValid {
		zone = "invalid (days in UTC)"
	}
	fmt.Fprintf(w, "account: link active %s (%s); blocked %s; zone %s\n", yesNo(link), linkState(inv.Link), yesNo(inv.Blocked), zone)
	consent := "none"
	if inv.Consent != "" {
		consent = date(inv.Consent)
	}
	fmt.Fprintf(w, "consent in force names Garmin: %s (version %s)\n", yesNo(inv.NamesGarmin), consent)
	fmt.Fprintf(w, "permissions: %s\n", permissionNames(inv.Permissions, label))
	fmt.Fprintf(w, "window %s to %s: wake days in the account's zone; apple = Apple Health\n", from, to)
	writeDays(w, inv.Window)
	writeScores(w, scores)
	fmt.Fprintf(w, "history: every day with a delivery or a sample: %d\n", len(inv.History))
	writeDays(w, inv.History)
	for _, sig := range store.InventorySignals {
		var parts []string
		for _, src := range store.InventorySources {
			d := inv.Earliest[store.InventoryKey{Signal: sig, Source: src}]
			if d == "" {
				d = "none"
			}
			parts = append(parts, sourceLabel[src]+" "+d)
		}
		fmt.Fprintf(w, "earliest usable day, %s: %s\n", sig, strings.Join(parts, ", "))
	}
	undated := "none"
	if len(inv.Undated) > 0 {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(inv.Undated)) {
			parts = append(parts, fmt.Sprintf("%s %d", k, inv.Undated[k]))
		}
		undated = strings.Join(parts, ", ")
	}
	fmt.Fprintf(w, "deliveries without a day: %s\n", undated)
	fmt.Fprintf(w, "replay pair (failed hrv 1 + failed sleep 1, error parse, ≥%d h left): %s\n",
		int(store.ReplayMinLeft/time.Hour), yesNo(inv.Replay.Ready()))
}

const scoreFormat = "%-10s  %-3s  %-10s  %-6s  %-10s  %s\n"

// writeScores prints the stored score per wake day (nil: the line that says it was not read), then the counts.
// Presence and closed labels only: never hrv_ms's number, nor a stored version or label outside the closed sets.
func writeScores(w io.Writer, scores []store.InventoryScore) {
	if scores == nil {
		fmt.Fprintln(w, "stored scores: not read (SCORES_DATABASE_URL unset)")
		return
	}
	fmt.Fprintln(w, "stored scores (daily_scores):")
	fmt.Fprintf(w, scoreFormat, "day", "row", "model", "hrv_ms", "hrv_metric", "coverage")
	var rows, hrv, rmssd int
	for _, s := range scores {
		metric := metricLabel(s.HRVMetric)
		if s.Row {
			rows++
		}
		if s.HRV {
			hrv++
		}
		if metric == "rmssd" {
			rmssd++
		}
		fmt.Fprintf(w, scoreFormat, date(s.Day), yesNo(s.Row), modelLabel(s.Model), yesNo(s.HRV), metric, coverageLabel(s.HRVMetric))
	}
	fmt.Fprintf(w, "stored scores: %d days with a row, %d with hrv_ms, %d with rmssd label\n", rows, hrv, rmssd)
}

// modelVersion is the shape of a model version (scoring.ModelVersion, e.g. 2026.12.5).
var modelVersion = regexp.MustCompile(`^[0-9]{4}\.[0-9]{1,2}\.[0-9]{1,2}$`)

// modelLabel is the stored model_version when it is a version, "other" when it is not, "none" for NULL.
func modelLabel(v *string) string {
	switch {
	case v == nil:
		return "none"
	case modelVersion.MatchString(*v):
		return *v
	}
	return "other"
}

// metricLabel is the stored hrv_metric in the closed set rmssd, sdnn, none (NULL), other.
func metricLabel(m *string) string {
	switch {
	case m == nil:
		return "none"
	case *m == "rmssd" || *m == "sdnn":
		return *m
	}
	return "other"
}

// coverageLabel is what GET /v1/days/{day} returns as coverage.hrv_metric on model 2026.12.5: the stored label,
// absent for NULL; "other" for a label outside the CHECK (migration 0042), which cannot be stored.
func coverageLabel(m *string) string {
	if m == nil {
		return "absent"
	}
	return metricLabel(m)
}

// linkState keeps the status to the closed set the table allows.
func linkState(s string) string {
	switch s {
	case "connected", "needs_reauth", "revoked", "none":
		return s
	}
	return "other"
}
