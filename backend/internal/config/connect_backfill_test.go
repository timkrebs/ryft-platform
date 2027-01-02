package config

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

var backfillEnv = BackfillKeys

// validBackfill is a usable set with invented limits: the real ones are the owner's, in Secret Manager only.
func validBackfill() map[string]string {
	return map[string]string{"K_SERVICE": "ryft-api",
		"CONNECT_GARMIN_BACKFILL_SLEEP_URL":    "GET https://provider.invalid/redeliver?a={start}&b={end}",
		"CONNECT_GARMIN_BACKFILL_HRV_URL":      " POST https://provider.invalid/r/{start}/{end} ",
		"CONNECT_GARMIN_BACKFILL_MAX_DAYS":     "1",
		"CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS": "2",
		"CONNECT_GARMIN_BACKFILL_SPACING":      "3"}
}

// The five backfill values are all or none and never refuse the start: none set is off and silent; all usable is
// on; any set but the set unusable is off (no template, no limits) with one problem per unusable variable.
func TestGarminBackfillConfig(t *testing.T) {
	connectEnv(t, map[string]string{"K_SERVICE": "ryft-api"})
	c, err := LoadConnect("api")
	if err != nil || len(c.GarminBackfill.Templates) != 0 || c.GarminBackfill.Limits || len(c.GarminBackfill.Problems) != 0 {
		t.Fatalf("unset: %+v %v", c.GarminBackfill, err)
	}

	connectEnv(t, validBackfill())
	c, err = LoadConnect("api")
	b := c.GarminBackfill
	if err != nil || !b.Limits || len(b.Problems) != 0 || b.MaxDays != 1 || b.MaxAgeDays != 2 || b.Spacing != 3*time.Second ||
		b.Templates["sleep"].Method != http.MethodGet || b.Templates["hrv"].Method != http.MethodPost {
		t.Fatalf("valid: %+v %v", b, err)
	}
	if got := b.Templates["sleep"].Fill(1700000000, 1700086400); got != "https://provider.invalid/redeliver?a=1700000000&b=1700086400" {
		t.Fatalf("fill: %s", got)
	}

	// Compose may pin an http endpoint (the local fake provider), Cloud Run never.
	local := validBackfill()
	delete(local, "K_SERVICE")
	local["CONNECT_GARMIN_BACKFILL_SLEEP_URL"] = "GET http://localhost:9999/r?a={start}&b={end}"
	connectEnv(t, local)
	if c, err = LoadConnect("api"); err != nil || !c.GarminBackfill.Limits || len(c.GarminBackfill.Templates) != 2 {
		t.Fatalf("compose: %+v %v", c.GarminBackfill, err)
	}
}

// One bad or missing value among the five: the config loads, the whole feature is off, and exactly that variable is
// named with its reason class. The value is never part of the problem.
func TestGarminBackfillBadValueDisablesOnlyTheFeature(t *testing.T) {
	const sleep, hrv = "CONNECT_GARMIN_BACKFILL_SLEEP_URL", "CONNECT_GARMIN_BACKFILL_HRV_URL"
	const days, age, spacing = "CONNECT_GARMIN_BACKFILL_MAX_DAYS", "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS", "CONNECT_GARMIN_BACKFILL_SPACING"
	type tc struct{ key, value, reason string }
	cases := []tc{
		{days, "0", BackfillOutOfRange}, {days, "400", BackfillOutOfRange}, {days, "x", BackfillNotANumber}, {days, "1.5", BackfillNotANumber},
		{age, "0", BackfillOutOfRange}, {age, "400", BackfillOutOfRange}, {age, "-1", BackfillOutOfRange}, {age, "seven", BackfillNotANumber},
		{spacing, "0", BackfillOutOfRange}, {spacing, "86401", BackfillOutOfRange}, {spacing, "99999999999999999999", BackfillOutOfRange},
		{spacing, "1m", BackfillNotANumber},
	}
	for _, k := range []string{days, age, spacing, sleep, hrv} {
		cases = append(cases, tc{k, "", BackfillMissing})
	}
	for _, k := range []string{sleep, hrv} {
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
			cases = append(cases, tc{k, v, BackfillInvalidTemplate})
		}
	}
	for _, c := range cases {
		env := validBackfill()
		env[c.key] = c.value
		connectEnv(t, env)
		got, err := LoadConnect("api")
		b := got.GarminBackfill
		if err != nil || b.Limits || len(b.Templates) != 0 || !slices.Equal(b.Problems, []BackfillProblem{{Key: c.key, Reason: c.reason}}) {
			t.Errorf("%s=%q: %+v %v, want only %s", c.key, c.value, b.Problems, err, c.reason)
		}
	}
	// Two bad values: one problem each, in the variables' order.
	env := validBackfill()
	env[hrv], env[spacing] = "GET https://provider.invalid/r", "x"
	connectEnv(t, env)
	got, err := LoadConnect("api")
	if err != nil || !slices.Equal(got.GarminBackfill.Problems, []BackfillProblem{{hrv, BackfillInvalidTemplate}, {spacing, BackfillNotANumber}}) {
		t.Fatalf("two bad: %+v %v", got.GarminBackfill.Problems, err)
	}
}
