package main

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
)

// Values that must never reach a log line: a distinctive limit and the parts of a malformed template.
const (
	bfBadSpacing  = "12x34"
	bfBadTemplate = "GET https://bad-template.invalid/q?only={start}"
)

// loadBackfillEnv sets the five backfill values (the rest of the connect env neutral, off Cloud Run) and loads the
// api's connect config, which must never refuse the start because of them.
func loadBackfillEnv(t *testing.T, kv map[string]string) config.Connect {
	t.Helper()
	for _, k := range []string{"CONNECT_PROVIDERS", "CONNECT_FAKE", "CONNECT_GARMIN_PREVIEW", "CONNECT_GARMIN_APPLY", "K_SERVICE", "CLOUD_RUN_JOB",
		"CONNECT_MIN_POLICY_VERSION", "PRIVACY_POLICY_VERSION"} {
		t.Setenv(k, "")
	}
	for _, k := range config.BackfillKeys {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
	c, err := config.LoadConnect("api")
	if err != nil {
		t.Fatalf("a backfill value stopped the start: %v", err)
	}
	return c
}

func usableBackfillEnv(sleepURL string) map[string]string {
	return map[string]string{ // invented limits
		"CONNECT_GARMIN_BACKFILL_SLEEP_URL": "POST " + sleepURL, "CONNECT_GARMIN_BACKFILL_HRV_URL": "POST " + sleepURL,
		"CONNECT_GARMIN_BACKFILL_MAX_DAYS": "3", "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS": "111", "CONNECT_GARMIN_BACKFILL_SPACING": "33"}
}

// One warning per unusable value, naming the variable and the reason class only; a set left wholly unpinned is silent.
func TestWarnBackfillConfigNamesTheVariableOnly(t *testing.T) {
	env := usableBackfillEnv("https://provider.invalid/redeliver?a={start}&b={end}")
	env["CONNECT_GARMIN_BACKFILL_SPACING"] = bfBadSpacing
	env["CONNECT_GARMIN_BACKFILL_SLEEP_URL"] = bfBadTemplate
	delete(env, "CONNECT_GARMIN_BACKFILL_MAX_DAYS")
	c := loadBackfillEnv(t, env)
	if c.GarminBackfill.Limits || len(c.GarminBackfill.Templates) != 0 {
		t.Fatalf("backfill still on: %+v", c.GarminBackfill)
	}
	logs := &lockedBuffer{}
	warnBackfillConfig(logx.NewWriter(logs, "api", slog.LevelDebug), c.GarminBackfill)
	out := logs.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 warnings, got %d: %s", len(lines), out)
	}
	for _, want := range []string{
		`"variable":"CONNECT_GARMIN_BACKFILL_SLEEP_URL","reason":"invalid_template"`,
		`"variable":"CONNECT_GARMIN_BACKFILL_MAX_DAYS","reason":"missing"`,
		`"variable":"CONNECT_GARMIN_BACKFILL_SPACING","reason":"not_a_number"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	if !strings.Contains(out, `"level":"WARN"`) {
		t.Errorf("not a warning: %s", out)
	}
	for _, secret := range []string{bfBadSpacing, bfBadTemplate, "bad-template", "only=", "{start}", "provider.invalid", "redeliver"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q: %s", secret, out)
		}
	}

	quiet := &lockedBuffer{}
	warnBackfillConfig(logx.NewWriter(quiet, "api", slog.LevelDebug), loadBackfillEnv(t, nil).GarminBackfill)
	if quiet.String() != "" {
		t.Fatalf("unpinned set warned: %s", quiet.String())
	}
}

// The api with an unusable backfill secret: an existing admin route answers 200, the backfill route not_configured,
// and the provider is never called.
func TestGarminBackfillBadSecretLeavesTheApiUpOnPostgres(t *testing.T) {
	g := newBFPGWith(t, func(srvURL string) config.GarminBackfill {
		env := usableBackfillEnv(srvURL + "/redeliver?a={start}&b={end}")
		env["CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS"] = "400"
		b := loadBackfillEnv(t, env).GarminBackfill
		if len(b.Problems) != 1 || b.Problems[0].Key != "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS" || b.Problems[0].Reason != config.BackfillOutOfRange {
			t.Fatalf("problems: %+v", b.Problems)
		}
		return b
	})
	if a := do(g.chain, http.MethodGet, "/v1/admin/users/"+g.user.String()[:8], testAdminKey, ""); a.status != http.StatusOK {
		t.Fatalf("user detail: %d %s", a.status, a.body)
	}
	if a := g.ask(`,"dry_run":false`); a.State != model.BackfillNotConfigured || g.prov.calls() != 0 {
		t.Fatalf("backfill: %s, calls %d", a.State, g.prov.calls())
	}
}
