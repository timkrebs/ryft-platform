package config

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var backfillEnv = []string{"CONNECT_GARMIN_BACKFILL_SLEEP_URL", "CONNECT_GARMIN_BACKFILL_HRV_URL", "CONNECT_GARMIN_BACKFILL_MAX_DAYS",
	"CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS", "CONNECT_GARMIN_BACKFILL_SPACING"}

// The re-delivery pins are optional per kind and validated like the other endpoints; the limits have no default (all
// three or the route answers not_configured), and a malformed one refuses the start. Errors name the variable only.
func TestGarminBackfillConfig(t *testing.T) {
	base := map[string]string{"K_SERVICE": "ryft-api"}
	connectEnv(t, base)
	c, err := LoadConnect("api")
	if err != nil || len(c.GarminBackfill.Templates) != 0 || c.GarminBackfill.Limits {
		t.Fatalf("unset: %+v %v", c.GarminBackfill, err)
	}

	// Invented limits: the real ones are the owner's, in Secret Manager only.
	connectEnv(t, map[string]string{"K_SERVICE": "ryft-api",
		"CONNECT_GARMIN_BACKFILL_SLEEP_URL":    "GET https://provider.invalid/redeliver?a={start}&b={end}",
		"CONNECT_GARMIN_BACKFILL_HRV_URL":      " POST https://provider.invalid/r/{start}/{end} ",
		"CONNECT_GARMIN_BACKFILL_MAX_DAYS":     "1",
		"CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS": "2",
		"CONNECT_GARMIN_BACKFILL_SPACING":      "3"})
	c, err = LoadConnect("api")
	b := c.GarminBackfill
	if err != nil || !b.Limits || b.MaxDays != 1 || b.MaxAgeDays != 2 || b.Spacing != 3*time.Second ||
		b.Templates["sleep"].Method != http.MethodGet || b.Templates["hrv"].Method != http.MethodPost {
		t.Fatalf("valid: %+v %v", b, err)
	}
	if got := b.Templates["sleep"].Fill(1700000000, 1700086400); got != "https://provider.invalid/redeliver?a=1700000000&b=1700086400" {
		t.Fatalf("fill: %s", got)
	}

	// Only one kind pinned: the other is absent, nothing refused.
	t.Setenv("CONNECT_GARMIN_BACKFILL_HRV_URL", "")
	if c, err = LoadConnect("api"); err != nil || len(c.GarminBackfill.Templates) != 1 {
		t.Fatalf("one kind: %v", err)
	}
	// Two limits only: not configured, not refused.
	t.Setenv("CONNECT_GARMIN_BACKFILL_SPACING", "")
	if c, err = LoadConnect("api"); err != nil || c.GarminBackfill.Limits {
		t.Fatalf("two limits: %v", err)
	}
	t.Setenv("CONNECT_GARMIN_BACKFILL_SPACING", "3")

	reject := func(key, value string) {
		t.Helper()
		prev := os.Getenv(key)
		t.Setenv(key, value)
		_, err := LoadConnect("api")
		if err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "invalid") {
			t.Errorf("%s=%q: %v", key, value, err)
		}
		t.Setenv(key, prev)
	}
	const k = "CONNECT_GARMIN_BACKFILL_SLEEP_URL"
	for _, v := range []string{
		"https://provider.invalid/r?a={start}&b={end}",             // no method
		"DELETE https://provider.invalid/r?a={start}&b={end}",      // not GET or POST
		"get https://provider.invalid/r?a={start}&b={end}",         // case matters
		"GET https://provider.invalid/r?a={start}",                 // no end
		"GET https://provider.invalid/r?a={end}&b={end}",           // no start
		"GET https://provider.invalid/r?a={start}&b={end}&c={end}", // end twice
		"GET https://{start}.invalid/r?b={end}",                    // a placeholder in the host
		"GET https://sensitive@provider.invalid/r?a={start}&b={end}",
		"GET https://provider.invalid/r?a={start}&b={end}#sensitive",
		"GET http://provider.invalid/r?a={start}&b={end}", // http on Cloud Run
		"GET ftp://provider.invalid/r?a={start}&b={end}",
		"GET https:///r?a={start}&b={end}",
		"GET https://provider.invalid/r?a={start}&b={end} sensitive",
	} {
		reject(k, v)
	}
	for _, l := range []string{"CONNECT_GARMIN_BACKFILL_MAX_DAYS", "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS", "CONNECT_GARMIN_BACKFILL_SPACING"} {
		for _, v := range []string{"x", "1.5", "0", "-1", "400"} {
			if l == "CONNECT_GARMIN_BACKFILL_SPACING" && v == "400" {
				continue // a valid spacing
			}
			reject(l, v)
		}
	}
	reject("CONNECT_GARMIN_BACKFILL_SPACING", "86401")

	// Compose may pin an http endpoint (the local fake provider), Cloud Run never.
	connectEnv(t, map[string]string{k: "GET http://localhost:9999/r?a={start}&b={end}"})
	if c, err = LoadConnect("api"); err != nil || len(c.GarminBackfill.Templates) != 1 {
		t.Fatalf("compose: %v", err)
	}
}
