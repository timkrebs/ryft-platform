package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The owner runs it against production with ADMIN_API_KEY (docs/OPERATIONS.md → Garmin → Re-deliver older nights):
// a dry run first (the default), then -request. Limits come only from the api's answer, so they live in one place
// (config.env). It prints the owner's own days, checks, counts and states only: never the key, the account id, a
// token, a provider URL or an answer body. It never repeats a chunk by itself, and it stops on the first state other
// than accepted (unknown_outcome included).

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, os.Getenv, &http.Client{Timeout: 30 * time.Second}, time.Sleep))
}

const usage = "garmin-backfill: -user <uuid> -from YYYY-MM-DD -to YYYY-MM-DD [-types hrv,sleep] [-dry-run | -request [-repeat]]; " +
	"ADMIN_API_KEY set, API_URL optional (default " + defaultAPI + ")"

const defaultAPI = "https://api.ryftlab.de"

// spacingMargin is added to the api's spacing between two calls: the audit row the api counts from is written just
// after its answer.
const spacingMargin = 2 * time.Second

// The exit codes: 0 done (every chunk ready, or every chunk accepted), 1 stopped or not ready (the lines say why),
// 2 usage.
const (
	exitStopped = 1
	exitUsage   = 2
)

type client struct {
	http *http.Client
	base string
	key  string
	user uuid.UUID
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string, hc *http.Client, sleep func(time.Duration)) int {
	flags := flag.NewFlagSet("garmin-backfill", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	account := flags.String("user", "", "the account UUID")
	fromFlag := flags.String("from", "", "the first day, YYYY-MM-DD (the account's zone)")
	toFlag := flags.String("to", "", "the last day, YYYY-MM-DD (inclusive)")
	typesFlag := flags.String("types", "hrv,sleep", "the kinds, in order: hrv, sleep")
	dry := flags.Bool("dry-run", true, "check and print the plan; nothing is requested (the default)")
	request := flags.Bool("request", false, "request the chunks one by one")
	repeat := flags.Bool("repeat", false, "with -request: also ranges an earlier accepted request overlaps")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		fmt.Fprintln(stderr, usage)
		return exitUsage
	}
	explicitDry := false
	flags.Visit(func(f *flag.Flag) { explicitDry = explicitDry || f.Name == "dry-run" })
	user, err := uuid.Parse(*account)
	from, ferr := time.Parse(time.DateOnly, *fromFlag)
	to, terr := time.Parse(time.DateOnly, *toFlag)
	types, typesOK := parseTypes(*typesFlag)
	base, baseOK := apiBase(getenv("API_URL"))
	key := getenv("ADMIN_API_KEY")
	switch {
	case err != nil || user == uuid.Nil || ferr != nil || terr != nil || to.Before(from) || !typesOK || !baseOK || key == "":
		fmt.Fprintln(stderr, usage)
		return exitUsage
	case *request && explicitDry && *dry, !*request && !*dry, *repeat && !*request:
		fmt.Fprintln(stderr, "garmin-backfill: -dry-run and -request exclude each other; -repeat needs -request")
		return exitUsage
	}
	c := client{http: hc, base: base, key: key, user: user}
	status := 0
	for i, kind := range types {
		var code int
		if *request {
			code = c.requestType(ctx, stdout, kind, from, to, *repeat, i > 0, sleep)
		} else {
			code = c.dryRunType(ctx, stdout, kind, from, to)
		}
		if code != 0 {
			if *request {
				return code // stop on the first refusal
			}
			status = code
		}
	}
	return status
}

func parseTypes(s string) ([]string, bool) {
	var out []string
	for t := range strings.SplitSeq(s, ",") {
		t = strings.TrimSpace(t)
		if (t != "hrv" && t != "sleep") || slices.Contains(out, t) {
			return nil, false
		}
		out = append(out, t)
	}
	return out, len(out) > 0
}

// apiBase is API_URL (the default when empty): https, or http only to this machine (the admin key never crosses a
// network in the clear).
func apiBase(raw string) (string, bool) {
	if raw == "" {
		raw = defaultAPI
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	switch u.Scheme {
	case "https":
	case "http":
		if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
			return "", false
		}
	default:
		return "", false
	}
	return u.String(), true
}

// chunk is a range of days, both included.
type chunk struct{ from, to time.Time }

func (c chunk) String() string {
	return c.from.Format(time.DateOnly) + ".." + c.to.Format(time.DateOnly)
}

// chunks splits [from, to] into ranges of at most maxDays calendar days, the last one partial. Days are dates, not
// durations: a day with a clock change is one day like any other.
func chunks(from, to time.Time, maxDays int) []chunk {
	if maxDays < 1 || to.Before(from) {
		return nil
	}
	var out []chunk
	for start := from; !start.After(to); start = start.AddDate(0, 0, maxDays) {
		end := start.AddDate(0, 0, maxDays-1)
		if end.After(to) {
			end = to
		}
		out = append(out, chunk{start, end})
	}
	return out
}

// post sends one request; ok is false when no evaluated answer came (the line says which status, never the body).
func (c client) post(ctx context.Context, kind string, ch chunk, dry, repeat bool) (model.GarminBackfillAnswer, string, bool) {
	body, _ := json.Marshal(model.GarminBackfillPost{Type: kind, From: ch.from.Format(time.DateOnly), To: ch.to.Format(time.DateOnly), DryRun: &dry, Repeat: repeat})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/admin/users/"+c.user.String()+"/garmin/backfill", bytes.NewReader(body))
	if err != nil {
		return model.GarminBackfillAnswer{}, "the request could not be built", false
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return model.GarminBackfillAnswer{}, "no answer from the api", false
	}
	defer res.Body.Close()
	var a model.GarminBackfillAnswer
	if res.StatusCode != http.StatusOK {
		return a, fmt.Sprintf("the api answered %d", res.StatusCode), false
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&a) != nil || !slices.Contains(model.BackfillStates, a.State) {
		return model.GarminBackfillAnswer{}, "the api's answer could not be read", false
	}
	return a, "", true
}

// limits reads the limits with a dry run over the whole range (the api answers them whatever the range's state).
func (c client) limits(ctx context.Context, w io.Writer, kind string, from, to time.Time) (*model.GarminBackfillLimits, bool) {
	a, why, ok := c.post(ctx, kind, chunk{from, to}, true, false)
	switch {
	case !ok:
		fmt.Fprintf(w, "%s: %s\n", kind, why)
		return nil, false
	case a.Limits == nil || a.Limits.MaxDays < 1:
		fmt.Fprintf(w, "%s: %s (no limits)\n", kind, a.State)
		return nil, false
	}
	return a.Limits, true
}

func (c client) dryRunType(ctx context.Context, w io.Writer, kind string, from, to time.Time) int {
	l, ok := c.limits(ctx, w, kind, from, to)
	if !ok {
		return exitStopped
	}
	chs := chunks(from, to, l.MaxDays)
	spacing := time.Duration(l.SpacingSeconds) * time.Second
	fmt.Fprintf(w, "%s: %d chunk(s) of at most %d days, %d call(s), expected time %s (spacing %s)\n",
		kind, len(chs), l.MaxDays, len(chs), time.Duration(len(chs))*spacing, spacing)
	status := 0
	for i, ch := range chs {
		a, why, ok := c.post(ctx, kind, ch, true, false)
		if !ok {
			fmt.Fprintf(w, "  %d/%d %s: %s\n", i+1, len(chs), ch, why)
			return exitStopped
		}
		if i == 0 {
			fmt.Fprintf(w, "  checks: %s\n", checks(a.Checks))
		}
		fmt.Fprintf(w, "  %d/%d %s: %s%s\n", i+1, len(chs), ch, a.State, counts(a))
		if a.State != model.BackfillReady {
			status = exitStopped
		}
	}
	return status
}

func (c client) requestType(ctx context.Context, w io.Writer, kind string, from, to time.Time, repeat, waitFirst bool, sleep func(time.Duration)) int {
	l, ok := c.limits(ctx, w, kind, from, to)
	if !ok {
		return exitStopped
	}
	chs := chunks(from, to, l.MaxDays)
	spacing := time.Duration(l.SpacingSeconds) * time.Second
	fmt.Fprintf(w, "%s: %d chunk(s), one call each, spacing %s\n", kind, len(chs), spacing)
	for i, ch := range chs {
		if i > 0 || waitFirst {
			sleep(spacing + spacingMargin)
		}
		a, why, ok := c.post(ctx, kind, ch, false, repeat)
		if !ok {
			fmt.Fprintf(w, "  %d/%d %s: %s; stopped (the outcome is unknown: check garmin-inventory.sh before repeating)\n", i+1, len(chs), ch, why)
			return exitStopped
		}
		fmt.Fprintf(w, "  %d/%d %s: %s%s\n", i+1, len(chs), ch, a.State, counts(a))
		if a.State != model.BackfillAccepted {
			fmt.Fprintf(w, "  stopped at %d/%d\n", i+1, len(chs))
			return exitStopped
		}
		if a.Limits != nil {
			spacing = time.Duration(a.Limits.SpacingSeconds) * time.Second
		}
	}
	return 0
}

// checks prints the checks in their order: ok, FAIL or - (not reached).
func checks(c model.GarminBackfillChecks) string {
	var b strings.Builder
	for _, x := range []struct {
		name string
		v    *bool
	}{
		{"served", c.Served}, {"cap_one", c.CapOne}, {"configured", c.Configured}, {"range", c.Range},
		{"not_blocked", c.NotBlocked}, {"not_paused", c.NotPaused}, {"link", c.Connected}, {"consent", c.Consent},
		{"permission", c.Permission}, {"token", c.TokenValid}, {"spacing", c.Spacing}, {"not_repeated", c.NotRepeated},
	} {
		v := "-"
		if x.v != nil && *x.v {
			v = "ok"
		} else if x.v != nil {
			v = "FAIL"
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(x.name + "=" + v)
	}
	return b.String()
}

// counts prints the answer's counts and times, never anything else of it.
func counts(a model.GarminBackfillAnswer) string {
	var parts []string
	if a.StoredNights != nil {
		parts = append(parts, fmt.Sprintf("stored_nights=%d", *a.StoredNights))
	}
	if a.EarlierRequests != nil {
		parts = append(parts, fmt.Sprintf("earlier_requests=%d", *a.EarlierRequests))
	}
	if a.RetryAfterSeconds != nil {
		parts = append(parts, fmt.Sprintf("retry_after=%ds", *a.RetryAfterSeconds))
	}
	if a.Token != nil && a.Token.AccessExpiresAt != nil {
		parts = append(parts, "token_expires="+a.Token.AccessExpiresAt.UTC().Format(time.RFC3339))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, " ") + ")"
}
