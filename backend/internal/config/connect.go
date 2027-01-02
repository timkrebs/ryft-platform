package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Connect configures direct connections (D257, design 9) in api and ingest.
type Connect struct {
	// Providers are the served providers (CONNECT_PROVIDERS, comma-separated ids, sorted, each once); empty serves
	// none, which is production until phase 2. api and ingest must be given the same list (check_cloudrun.py).
	Providers     []string
	GarminPreview bool       // D459, api and ingest
	GarminPush    GarminPush // ingest only (D453)
	// GarminApply is CONNECT_GARMIN_APPLY=on (ingest only, D468 step 3): the consumer applies Garmin sleep and hrv
	// deliveries instead of holding them, and the tick drains the held ones. Absent, empty and "off" are off; any
	// other value is off too, with GarminApplyUnknown set so the start logs one warning (the value is not echoed).
	GarminApply                               bool
	GarminApplyUnknown                        bool
	GarminSleepRespiration, GarminSleepOxygen bool
	// Fake is CONNECT_FAKE=on: the fake provider may be served. Compose only; refused on Cloud Run.
	Fake bool
	// FakePushSecret signs and verifies the fake's pushes (CONNECT_FAKE_PUSH_SECRET, ingest and the smoke).
	FakePushSecret string

	// MinPolicyVersion is CONNECT_MIN_POLICY_VERSION (ingest only): the oldest privacy policy version whose consent the
	// hook and the consumer accept (D259). Trimmed; empty or a YYYY-MM-DD date not after PRIVACY_POLICY_VERSION. Unset it
	// is PRIVACY_POLICY_VERSION itself, the policy in force. The api's start and confirm ignore it.
	MinPolicyVersion string

	// The rest is the api's. CallbackBase is CONNECT_CALLBACK_BASE: the redirect URI is
	// <base>/v1/connect/<provider>/callback. Caps are CONNECT_<PROVIDER>_USER_CAP, each at least 1 for a served
	// provider. Clients are the real providers' OAuth client id and secret (CONNECT_<PROVIDER>_CLIENT_ID and
	// _CLIENT_SECRET; the fake has none). DataKey is DATA_ENCRYPTION_KEY, which seals the tokens.
	CallbackBase string
	Caps         map[string]int
	Clients      map[string]ConnectClient
	DataKey      string

	// GarminBackfill is the owner-run re-delivery of older Garmin nights (api only; docs/OPERATIONS.md → Garmin).
	GarminBackfill GarminBackfill
}

// GarminBackfill configures POST /v1/admin/users/{id}/garmin/backfill. Templates holds the kinds whose request is
// pinned (CONNECT_GARMIN_BACKFILL_SLEEP_URL, CONNECT_GARMIN_BACKFILL_HRV_URL from Secret Manager). The limits have no
// default. The five are all or none (loadGarminBackfill): Limits is false and Templates empty unless all five are
// usable, and the route then answers not_configured. No value here is ever logged or answered; Problems names the
// unusable variables only.
type GarminBackfill struct {
	Templates  map[string]BackfillTemplate // by connect kind ("sleep", "hrv")
	Problems   []BackfillProblem           // the unusable variables when some are set but the set is unusable
	Limits     bool                        // all five are set and usable
	MaxDays    int                         // CONNECT_GARMIN_BACKFILL_MAX_DAYS: the longest range of one request
	MaxAgeDays int                         // CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS: the oldest first day, at most MaxBackfillAgeDays
	Spacing    time.Duration               // CONNECT_GARMIN_BACKFILL_SPACING (seconds): between two calls to the provider
}

// BackfillTemplate is one pinned request: the method and the URL template whose {start} and {end} the api fills with
// Unix seconds.
type BackfillTemplate struct{ Method, URL string }

// Fill is the request URL for the half-open range [start, end) in Unix seconds. Only digits are inserted.
func (t BackfillTemplate) Fill(start, end int64) string {
	return strings.NewReplacer(BackfillStart, strconv.FormatInt(start, 10), BackfillEnd, strconv.FormatInt(end, 10)).Replace(t.URL)
}

// The placeholders of a backfill template, and the bounds of its limits. MaxBackfillAgeDays stays under ingest's
// window: records ending more than 400 days ago are dropped stale on arrival.
const (
	BackfillStart      = "{start}"
	BackfillEnd        = "{end}"
	MaxBackfillAgeDays = 399
	maxBackfillSpacing = 24 * 60 * 60
)

// The reason classes of an unusable backfill value (BackfillProblem.Reason).
const (
	BackfillMissing         = "missing"
	BackfillNotANumber      = "not_a_number"
	BackfillOutOfRange      = "out_of_range"
	BackfillInvalidTemplate = "invalid_template"
)

// BackfillKeys are the five backfill variables (each from its own Secret Manager secret on Cloud Run).
var BackfillKeys = []string{"CONNECT_GARMIN_BACKFILL_SLEEP_URL", "CONNECT_GARMIN_BACKFILL_HRV_URL", "CONNECT_GARMIN_BACKFILL_MAX_DAYS",
	"CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS", "CONNECT_GARMIN_BACKFILL_SPACING"}

// BackfillProblem is one unusable backfill value: its variable and a reason class, never the value.
type BackfillProblem struct{ Key, Reason string }

// loadGarminBackfill reads the backfill pins and limits. It never refuses the start: the feature is all or none. With
// none of the five set it is off, silently (not_configured). With any set, every one must be usable, or the whole
// feature is off (no template, no limits: the route answers not_configured) and Problems lists each unusable one
// (missing, not_a_number, out_of_range, invalid_template), for the api to warn once per variable at start.
func loadGarminBackfill() GarminBackfill {
	b := GarminBackfill{Templates: map[string]BackfillTemplate{}}
	cloud := slices.ContainsFunc(cloudRunEnv, func(k string) bool { return os.Getenv(k) != "" })
	if !slices.ContainsFunc(BackfillKeys, func(k string) bool { return strings.TrimSpace(os.Getenv(k)) != "" }) {
		return b
	}
	var problems []BackfillProblem
	bad := func(key, reason string) { problems = append(problems, BackfillProblem{Key: key, Reason: reason}) }
	for _, kt := range []struct{ kind, key string }{{"sleep", BackfillKeys[0]}, {"hrv", BackfillKeys[1]}} {
		raw := strings.TrimSpace(os.Getenv(kt.key))
		if raw == "" {
			bad(kt.key, BackfillMissing)
			continue
		}
		t, ok := parseBackfillTemplate(raw, cloud)
		if !ok {
			bad(kt.key, BackfillInvalidTemplate)
			continue
		}
		b.Templates[kt.kind] = t
	}
	for _, l := range []struct {
		key      string
		dest     *int
		min, max int
	}{
		{BackfillKeys[2], &b.MaxDays, 1, MaxBackfillAgeDays},
		{BackfillKeys[3], &b.MaxAgeDays, 1, MaxBackfillAgeDays},
		{BackfillKeys[4], nil, 1, maxBackfillSpacing},
	} {
		raw := strings.TrimSpace(os.Getenv(l.key))
		if raw == "" {
			bad(l.key, BackfillMissing)
			continue
		}
		n, err := strconv.Atoi(raw)
		switch {
		case err != nil && !integerText.MatchString(raw):
			bad(l.key, BackfillNotANumber)
			continue
		case err != nil || n < l.min || n > l.max:
			bad(l.key, BackfillOutOfRange)
			continue
		}
		if l.dest != nil {
			*l.dest = n
		} else {
			b.Spacing = time.Duration(n) * time.Second
		}
	}
	if len(problems) > 0 {
		return GarminBackfill{Templates: map[string]BackfillTemplate{}, Problems: problems}
	}
	b.Limits = true
	return b
}

// integerText is an optionally signed run of digits: one that does not fit an int is out of range, not "not a number".
var integerText = regexp.MustCompile(`^[+-]?[0-9]+$`)

// parseBackfillTemplate reads "<METHOD> <url-template>": GET or POST, then a URL with {start} and {end} exactly once
// each, outside the host. With both replaced by digits it must be https (http only off Cloud Run, as the other
// endpoints), with a host, no userinfo and no fragment.
func parseBackfillTemplate(raw string, cloud bool) (BackfillTemplate, bool) {
	method, tmpl, ok := strings.Cut(raw, " ")
	tmpl = strings.TrimSpace(tmpl)
	if !ok || (method != "GET" && method != "POST") || strings.ContainsAny(tmpl, " \t\r\n#") ||
		strings.Count(tmpl, BackfillStart) != 1 || strings.Count(tmpl, BackfillEnd) != 1 {
		return BackfillTemplate{}, false
	}
	t := BackfillTemplate{Method: method, URL: tmpl}
	const a, b = 1111111111, 2222222222
	u, err := url.Parse(t.Fill(a, b))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		strings.Contains(u.Host, strconv.Itoa(a)) || strings.Contains(u.Host, strconv.Itoa(b)) ||
		(u.Scheme != "https" && (cloud || u.Scheme != "http")) {
		return BackfillTemplate{}, false
	}
	return t, true
}

// ConnectClient is a provider's OAuth client. Cloud Run injects Garmin's credentials
// and five endpoints from numbered Secret Manager versions (D456).
type ConnectClient struct {
	ID, Secret                                                         string
	AuthorizeURL, TokenURL, UserIDURL, PermissionsURL, RegistrationURL string
	TokenAuth                                                          string
}

// FakeName is the fake provider's id.
const FakeName = "fake"

var connectProviderID = regexp.MustCompile(`^[a-z][a-z0-9]{1,31}$`)

// MinFakeSecret is the shortest CONNECT_FAKE_PUSH_SECRET.
const MinFakeSecret = 16

// ConnectEnvName is the upper-case form of a provider id in a variable name.
func ConnectEnvName(provider string) string { return strings.ToUpper(provider) }

// LoadConnect reads the settings of service ("api" or "ingest"). It refuses what must not run: CONNECT_FAKE on Cloud
// Run (K_SERVICE or CLOUD_RUN_JOB), "fake" served without CONNECT_FAKE=on, a malformed or repeated provider id (and
// the id "unknown", which the callback's redirect uses for a path without a provider), and for the api a provider
// without its cap (at least 1), the data key, a callback base that is not an https origin (http only for localhost)
// and, for a real provider, its OAuth client. No error holds a secret.
func LoadConnect(service string) (Connect, error) {
	c := Connect{Caps: map[string]int{}, Clients: map[string]ConnectClient{}}
	switch v := strings.TrimSpace(os.Getenv("CONNECT_FAKE")); v {
	case "", "off":
	case "on":
		c.Fake = true
	default:
		return c, fmt.Errorf("CONNECT_FAKE must be on or off, got %q", v)
	}
	if c.Fake {
		for _, k := range cloudRunEnv {
			if os.Getenv(k) != "" {
				return c, errors.New("CONNECT_FAKE=on is refused on Cloud Run (K_SERVICE or CLOUD_RUN_JOB is set): the fake provider is for compose and tests (D257)")
			}
		}
	}
	if raw := strings.TrimSpace(os.Getenv("CONNECT_PROVIDERS")); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			p = strings.TrimSpace(p)
			switch {
			case !connectProviderID.MatchString(p) || p == "unknown":
				return c, fmt.Errorf("CONNECT_PROVIDERS: %q is not a provider id (lower-case letters and digits, 2 to 32 characters)", p)
			case slices.Contains(c.Providers, p):
				return c, fmt.Errorf("CONNECT_PROVIDERS: %q twice", p)
			}
			c.Providers = append(c.Providers, p)
		}
		slices.Sort(c.Providers)
	}
	switch os.Getenv("CONNECT_GARMIN_PREVIEW") {
	case "", "off":
	case "on":
		if !slices.Contains(c.Providers, "garmin") {
			return c, errors.New("CONNECT_GARMIN_PREVIEW=on requires garmin in CONNECT_PROVIDERS")
		}
		c.GarminPreview = true
	default:
		return c, errors.New("CONNECT_GARMIN_PREVIEW must be on or off")
	}
	if slices.Contains(c.Providers, FakeName) && !c.Fake {
		return c, errors.New("CONNECT_PROVIDERS names fake, which needs CONNECT_FAKE=on (compose only)")
	}
	if c.Fake {
		c.FakePushSecret = os.Getenv("CONNECT_FAKE_PUSH_SECRET")
		if service == "ingest" && slices.Contains(c.Providers, FakeName) && len(c.FakePushSecret) < MinFakeSecret {
			return c, fmt.Errorf("CONNECT_FAKE_PUSH_SECRET must be at least %d characters to serve fake", MinFakeSecret)
		}
	}
	if service == "ingest" {
		var err error
		if c.GarminPush, err = loadGarminPush(); err != nil {
			return c, err
		}
		if c.MinPolicyVersion, err = minPolicyVersion(os.Getenv("CONNECT_MIN_POLICY_VERSION"), os.Getenv("PRIVACY_POLICY_VERSION")); err != nil {
			return c, err
		}
		c.GarminApply, c.GarminApplyUnknown = garminApply(os.Getenv("CONNECT_GARMIN_APPLY"))
		policy := os.Getenv("PRIVACY_POLICY_VERSION")
		c.GarminSleepRespiration = c.sleepSignalAllowed(os.Getenv("CONNECT_GARMIN_SLEEP_RESPIRATION"), policy, respirationPolicies)
		c.GarminSleepOxygen = c.sleepSignalAllowed(os.Getenv("CONNECT_GARMIN_SLEEP_OXYGEN"), policy, oxygenPolicies)
	}
	if service != "api" {
		return c, nil
	}
	// The key is read whatever is served: the api pins it, and tokens queued earlier still have to be opened.
	c.DataKey = os.Getenv("DATA_ENCRYPTION_KEY")
	c.GarminBackfill = loadGarminBackfill()
	if len(c.Providers) == 0 {
		return c, nil
	}
	c.CallbackBase = strings.TrimSpace(os.Getenv("CONNECT_CALLBACK_BASE"))
	if err := originHTTPSOrLocal(c.CallbackBase); err != nil {
		return c, fmt.Errorf("CONNECT_CALLBACK_BASE: %w", err)
	}
	if c.DataKey == "" {
		return c, errors.New("serving a connection provider needs DATA_ENCRYPTION_KEY to seal its tokens")
	}
	for _, p := range c.Providers {
		name := ConnectEnvName(p)
		raw := strings.TrimSpace(os.Getenv("CONNECT_" + name + "_USER_CAP"))
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1_000_000 {
			return c, fmt.Errorf("CONNECT_%s_USER_CAP must be a whole number from 1 (the provider's user cap), got %q", name, raw)
		}
		if p == "garmin" && c.GarminPreview && n != 1 {
			return c, errors.New("CONNECT_GARMIN_PREVIEW=on requires CONNECT_GARMIN_USER_CAP=1")
		}
		if p == "garmin" && n > 1000 {
			return c, errors.New("CONNECT_GARMIN_USER_CAP must be at most 1000")
		}
		c.Caps[p] = n
		if p == FakeName {
			continue
		}
		cl := ConnectClient{ID: strings.TrimSpace(os.Getenv("CONNECT_" + name + "_CLIENT_ID")), Secret: os.Getenv("CONNECT_" + name + "_CLIENT_SECRET")}
		if cl.Secret != strings.TrimSpace(cl.Secret) {
			return c, fmt.Errorf("CONNECT_%s_CLIENT_SECRET from Secret Manager must not have surrounding whitespace", name)
		}
		if cl.ID == "" || cl.Secret == "" {
			return c, fmt.Errorf("serving %s needs CONNECT_%s_CLIENT_ID and CONNECT_%s_CLIENT_SECRET from pinned Secret Manager versions", p, name, name)
		}
		if p == "garmin" {
			if err := cl.loadGarminSettings(); err != nil {
				return c, err
			}
		}
		c.Clients[p] = cl
	}
	return c, nil
}

// garminApply reads CONNECT_GARMIN_APPLY: only "on" applies. A value that is neither on nor off fails safe (off,
// never a refused start: the hold is the safe state) and is reported as unknown.
func garminApply(raw string) (on, unknown bool) {
	switch raw {
	case "on":
		return true, false
	case "", "off":
		return false, false
	}
	return false, true
}

// minPolicyVersion validates CONNECT_MIN_POLICY_VERSION against PRIVACY_POLICY_VERSION (both as the environment gave
// them): the cutoff is trimmed, empty or a calendar date, and not after the policy in force; empty is the policy.
// An unset policy version is LoadBeta's and RequirePolicy's to refuse, so a cutoff is then taken as it is.
func minPolicyVersion(raw, policyRaw string) (string, error) {
	min, policy := strings.TrimSpace(raw), strings.TrimSpace(policyRaw)
	if min == "" {
		return policy, nil
	}
	if _, err := time.Parse(time.DateOnly, min); err != nil {
		return "", fmt.Errorf("CONNECT_MIN_POLICY_VERSION must be empty or a date (YYYY-MM-DD), got %q", min)
	}
	if policy != "" && min > policy {
		return "", fmt.Errorf("CONNECT_MIN_POLICY_VERSION %s is after PRIVACY_POLICY_VERSION %s: no consent could meet it", min, policy)
	}
	return min, nil
}

// originHTTPSOrLocal accepts https://host[:port] and, for localhost, 127.0.0.1 and [::1], http://host[:port]: an
// origin only, no path, query, fragment or userinfo.
func originHTTPSOrLocal(s string) error {
	u, err := url.Parse(s)
	switch {
	case s == "":
		return errors.New("required while a provider is served (https://api.ryftlab.de)")
	case err != nil || u.Host == "" || u.Hostname() == "":
		return fmt.Errorf("%q is not a URL", s)
	case u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Opaque != "":
		return fmt.Errorf("%q must be an origin only: no path, trailing slash, query, fragment or userinfo", s)
	case u.Scheme == "https":
	case u.Scheme == "http" && slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname()):
	default:
		return fmt.Errorf("%q must be https (http only for localhost, 127.0.0.1 and [::1])", s)
	}
	return nil
}

func (cl *ConnectClient) loadGarminSettings() error {
	cloud := slices.ContainsFunc(cloudRunEnv, func(k string) bool { return os.Getenv(k) != "" })
	for _, field := range []struct {
		name string
		dest *string
	}{
		{"AUTHORIZE", &cl.AuthorizeURL}, {"TOKEN", &cl.TokenURL}, {"USER_ID", &cl.UserIDURL},
		{"PERMISSIONS", &cl.PermissionsURL}, {"REGISTRATION", &cl.RegistrationURL},
	} {
		key := "CONNECT_GARMIN_" + field.name + "_URL"
		raw := strings.TrimSpace(os.Getenv(key))
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") ||
			(u.Scheme != "https" && (cloud || u.Scheme != "http")) {
			return errors.New(key)
		}
		*field.dest = raw
	}
	cl.TokenAuth = os.Getenv("CONNECT_GARMIN_TOKEN_AUTH")
	switch cl.TokenAuth {
	case "", "basic", "form":
	default:
		return errors.New("CONNECT_GARMIN_TOKEN_AUTH")
	}
	return nil
}

// GarminPush is the unsigned delivery gate. Empty Segment leaves the mux unchanged.
type GarminPush struct {
	Types             map[string]bool // Allowed route names, including link notices (D453).
	Segment, Previous string
	CIDRs             []netip.Prefix
	MaxBytes          int64
	CloudRun          bool
}

func loadGarminPush() (GarminPush, error) {
	const (
		types    = "CONNECT_GARMIN_PUSH_TYPES"
		segment  = "CONNECT_GARMIN_PUSH_SEGMENT"
		previous = "CONNECT_GARMIN_PUSH_SEGMENT_PREVIOUS"
		cidrs    = "CONNECT_GARMIN_PUSH_CIDRS"
		limit    = "CONNECT_GARMIN_PUSH_MAX_BYTES"
		// R9 keeps config a leaf. Ingest also caps its reader at connect.MaxPushBytes.
		maxBytes = 4 << 20
	)
	g := GarminPush{Segment: os.Getenv(segment), Previous: os.Getenv(previous), MaxBytes: maxBytes, CloudRun: os.Getenv("K_SERVICE") != ""}
	// Validate the list even while dark. Report only the variable name, as for the secret pins.
	if list := strings.TrimSpace(os.Getenv(types)); list != "" {
		g.Types = make(map[string]bool)
		data := false
		for name := range strings.SplitSeq(list, ",") {
			name = strings.TrimSpace(name)
			switch name {
			case "sleeps", "hrv", "dailies", "activities":
				data = true
			case "deregistrations", "permissions":
			default:
				return GarminPush{}, errors.New(types)
			}
			if g.Types[name] {
				return GarminPush{}, errors.New(types)
			}
			g.Types[name] = true
		}
		if data && (!g.Types["deregistrations"] || !g.Types["permissions"]) {
			return GarminPush{}, errors.New(types)
		}
	}
	raw := os.Getenv(cidrs)
	if v := os.Getenv(limit); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > maxBytes {
			return GarminPush{}, errors.New(limit)
		}
		g.MaxBytes = n
	}
	if g.Segment == "" && g.Previous == "" && raw == "" {
		return g, nil
	}
	valid := regexp.MustCompile("^[0-9a-f]{48}$")
	if !valid.MatchString(g.Segment) {
		return GarminPush{}, errors.New(segment)
	}
	if len(g.Types) == 0 {
		return GarminPush{}, errors.New(types)
	}
	if g.Previous != "" && (!valid.MatchString(g.Previous) || g.Previous == g.Segment) {
		return GarminPush{}, errors.New(previous)
	}
	for v := range strings.SplitSeq(raw, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(v))
		if err != nil || p.Bits() == 0 || len(g.CIDRs) >= 40 {
			return GarminPush{}, errors.New(cidrs)
		}
		g.CIDRs = append(g.CIDRs, p)
	}
	return g, nil
}

// D471/D472. No published policy covers either series from this provider.
// Add an exact version independently at release, after unit confirmation.
// Respiration also requires a model release. Preview never expands its scope.
const (
	respirationPolicies = ""
	oxygenPolicies      = ""
)

// With no explicit cutoff the hook requires the current policy. Never let a
// more permissive cutoff admit an older grant for either optional series.
func (c Connect) sleepSignalAllowed(flag, policy, approved string) bool {
	return c.GarminApply && flag == "on" && !c.GarminPreview &&
		(c.MinPolicyVersion == "" || c.MinPolicyVersion == policy) &&
		slices.Contains(strings.Fields(approved), policy)
}
