package config

import (
	"strings"
	"testing"
)

// env sets the variables of one case and clears the others this package reads.
func connectEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range []string{"CONNECT_GARMIN_SLEEP_RESPIRATION", "CONNECT_GARMIN_SLEEP_OXYGEN", "CONNECT_GARMIN_PREVIEW", "CONNECT_GARMIN_APPLY", "CONNECT_GARMIN_PUSH_TYPES", "CONNECT_GARMIN_PUSH_SEGMENT", "CONNECT_GARMIN_PUSH_SEGMENT_PREVIOUS", "CONNECT_GARMIN_PUSH_CIDRS", "CONNECT_GARMIN_PUSH_MAX_BYTES", "CONNECT_FAKE", "CONNECT_PROVIDERS", "CONNECT_FAKE_PUSH_SECRET", "CONNECT_CALLBACK_BASE", "CONNECT_FAKE_USER_CAP",
		"CONNECT_GARMIN_USER_CAP", "CONNECT_GARMIN_CLIENT_ID", "CONNECT_GARMIN_CLIENT_SECRET", "CONNECT_MIN_POLICY_VERSION", "PRIVACY_POLICY_VERSION", "DATA_ENCRYPTION_KEY", "K_SERVICE", "CLOUD_RUN_JOB"} {
		t.Setenv(k, "")
	}
	for _, key := range garminURLs {
		t.Setenv(key, "")
	}
	t.Setenv("CONNECT_GARMIN_TOKEN_AUTH", "")
	for _, key := range backfillEnv {
		t.Setenv(key, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestLoadConnectProduction(t *testing.T) {
	// Production until phase 2: no provider, and a cap of 0 is fine because none is served.
	connectEnv(t, map[string]string{"K_SERVICE": "ryft-api", "CONNECT_GARMIN_USER_CAP": "0", "CONNECT_CALLBACK_BASE": "https://api.ryftlab.de"})
	for _, svc := range []string{"api", "ingest"} {
		c, err := LoadConnect(svc)
		if err != nil || len(c.Providers) != 0 || c.Fake {
			t.Fatalf("%s: %+v %v", svc, c, err)
		}
	}
}

func TestLoadConnectFakeInCompose(t *testing.T) {
	connectEnv(t, map[string]string{"CONNECT_FAKE": "on", "CONNECT_PROVIDERS": "fake", "CONNECT_FAKE_PUSH_SECRET": strings.Repeat("s", 20),
		"CONNECT_CALLBACK_BASE": "http://localhost:8082", "CONNECT_FAKE_USER_CAP": "5", "DATA_ENCRYPTION_KEY": "x"})
	c, err := LoadConnect("api")
	if err != nil || !c.Fake || c.Caps["fake"] != 5 || c.CallbackBase != "http://localhost:8082" || len(c.Clients) != 0 {
		t.Fatalf("api: %+v %v", c, err)
	}
	c, err = LoadConnect("ingest")
	if err != nil || c.FakePushSecret == "" || len(c.Providers) != 1 {
		t.Fatalf("ingest: %+v %v", c, err)
	}
}

func TestLoadConnectRefusals(t *testing.T) {
	good := map[string]string{"CONNECT_FAKE": "on", "CONNECT_PROVIDERS": "fake", "CONNECT_FAKE_PUSH_SECRET": strings.Repeat("s", 20),
		"CONNECT_CALLBACK_BASE": "http://localhost:8082", "CONNECT_FAKE_USER_CAP": "5", "DATA_ENCRYPTION_KEY": "x"}
	with := func(kv map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		for k, v := range kv {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		env map[string]string
		svc string
		msg string
	}{
		"the fake on Cloud Run":            {with(map[string]string{"K_SERVICE": "ryft-api"}), "api", "Cloud Run"},
		"the fake in a Cloud Run job":      {with(map[string]string{"CLOUD_RUN_JOB": "fold"}), "ingest", "Cloud Run"},
		"the fake on Cloud Run, no list":   {with(map[string]string{"K_SERVICE": "ryft-ingest", "CONNECT_PROVIDERS": ""}), "ingest", "Cloud Run"},
		"fake served without the switch":   {with(map[string]string{"CONNECT_FAKE": ""}), "api", "CONNECT_FAKE=on"},
		"a bad switch":                     {with(map[string]string{"CONNECT_FAKE": "yes"}), "api", "CONNECT_FAKE must be"},
		"a malformed id":                   {with(map[string]string{"CONNECT_PROVIDERS": "Fake"}), "api", "not a provider id"},
		"the reserved id":                  {with(map[string]string{"CONNECT_PROVIDERS": "unknown"}), "api", "not a provider id"},
		"a repeated id":                    {with(map[string]string{"CONNECT_PROVIDERS": "fake,fake"}), "api", "twice"},
		"no cap":                           {with(map[string]string{"CONNECT_FAKE_USER_CAP": ""}), "api", "USER_CAP"},
		"a cap of 0":                       {with(map[string]string{"CONNECT_FAKE_USER_CAP": "0"}), "api", "USER_CAP"},
		"no data key":                      {with(map[string]string{"DATA_ENCRYPTION_KEY": ""}), "api", "DATA_ENCRYPTION_KEY"},
		"http callback base":               {with(map[string]string{"CONNECT_CALLBACK_BASE": "http://api.ryftlab.de"}), "api", "https"},
		"a callback base with a path":      {with(map[string]string{"CONNECT_CALLBACK_BASE": "https://api.ryftlab.de/v1"}), "api", "origin only"},
		"no callback base":                 {with(map[string]string{"CONNECT_CALLBACK_BASE": ""}), "api", "CONNECT_CALLBACK_BASE"},
		"a short fake secret":              {with(map[string]string{"CONNECT_FAKE_PUSH_SECRET": "short"}), "ingest", "CONNECT_FAKE_PUSH_SECRET"},
		"a real provider without a client": {with(map[string]string{"CONNECT_PROVIDERS": "garmin", "CONNECT_GARMIN_USER_CAP": "10"}), "api", "CLIENT_ID"},
	} {
		connectEnv(t, c.env)
		_, err := LoadConnect(c.svc)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.msg)
		}
	}
}

var garminURLs = []string{"CONNECT_GARMIN_AUTHORIZE_URL", "CONNECT_GARMIN_TOKEN_URL", "CONNECT_GARMIN_USER_ID_URL", "CONNECT_GARMIN_PERMISSIONS_URL", "CONNECT_GARMIN_REGISTRATION_URL"}

func TestLoadConnectRealProvider(t *testing.T) {
	env := map[string]string{"K_SERVICE": "ryft-api", "CONNECT_PROVIDERS": "garmin", "CONNECT_GARMIN_USER_CAP": "1000",
		"CONNECT_GARMIN_CLIENT_ID": "id", "CONNECT_GARMIN_CLIENT_SECRET": "secret", "CONNECT_CALLBACK_BASE": "https://api.ryftlab.de", "DATA_ENCRYPTION_KEY": "k"}
	for _, k := range garminURLs {
		env[k] = "https://provider.invalid/path"
	}
	connectEnv(t, env)
	c, err := LoadConnect("api")
	if err != nil || c.Caps["garmin"] != 1000 || c.Clients["garmin"].ID != "id" {
		t.Fatal("valid settings refused")
	}
	reject := func(k, value string) {
		t.Helper()
		t.Setenv(k, value)
		_, err := LoadConnect("api")
		if err == nil || !strings.Contains(err.Error(), k) || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("wrong refusal for %s", k)
		} else if (strings.HasSuffix(k, "_URL") || k == "CONNECT_GARMIN_TOKEN_AUTH") && err.Error() != k {
			t.Errorf("expected only the variable name for %s", k)
		}
		t.Setenv(k, env[k])
	}
	for _, k := range garminURLs {
		for _, v := range []string{"", "relative", "//provider.invalid", "https:///sensitive", "https://provider.invalid/%sensitive", "https://sensitive@provider.invalid", "https://provider.invalid/#sensitive", "http://provider.invalid/sensitive", "ftp://provider.invalid"} {
			reject(k, v)
		}
	}
	reject("CONNECT_GARMIN_USER_CAP", "1001")
	reject("CONNECT_GARMIN_CLIENT_ID", " ")
	reject("CONNECT_GARMIN_CLIENT_SECRET", "")
	reject("CONNECT_GARMIN_CLIENT_SECRET", " sensitive")
	reject("CONNECT_GARMIN_CLIENT_SECRET", "sensitive\n")
	t.Setenv("K_SERVICE", "")
	t.Setenv("CLOUD_RUN_JOB", "job")
	reject(garminURLs[0], "http://provider.invalid/sensitive")
	t.Setenv("CLOUD_RUN_JOB", "")
	for _, mode := range []string{"", "basic", "form"} {
		t.Setenv("CONNECT_GARMIN_TOKEN_AUTH", mode)
		if cfg, err := LoadConnect("api"); err != nil || cfg.Clients["garmin"].TokenAuth != mode {
			t.Error("valid token authentication refused")
		}
	}
	for _, mode := range []string{"sensitive", "Basic", " form "} {
		reject("CONNECT_GARMIN_TOKEN_AUTH", mode)
	}
	t.Setenv(garminURLs[0], "http://provider.invalid/path")
	if _, err := LoadConnect("api"); err != nil {
		t.Fatal("compose URL refused")
	}
	// ingest needs none of the api's settings.
	connectEnv(t, map[string]string{"K_SERVICE": "ryft-ingest", "CONNECT_PROVIDERS": "garmin"})
	if c, err = LoadConnect("ingest"); err != nil || len(c.Providers) != 1 {
		t.Fatalf("ingest: %+v %v", c, err)
	}
}

func TestLoadConnectGarminCredentialErrors(t *testing.T) {
	for _, missing := range []string{"CLIENT_ID", "CLIENT_SECRET"} {
		connectEnv(t, map[string]string{
			"CONNECT_PROVIDERS": "garmin", "CONNECT_GARMIN_USER_CAP": "1",
			"CONNECT_CALLBACK_BASE": "https://api.invalid", "DATA_ENCRYPTION_KEY": "k",
			"CONNECT_GARMIN_CLIENT_ID": "private-id", "CONNECT_GARMIN_CLIENT_SECRET": "private-secret",
		})
		t.Setenv("CONNECT_GARMIN_"+missing, "")
		_, err := LoadConnect("api")
		if err == nil || !strings.Contains(err.Error(), "Secret Manager") || strings.Contains(err.Error(), "private-") {
			t.Errorf("missing %s should identify the secret source without exposing credentials", missing)
		}
	}
}

func TestLoadConnectErrorsHoldNoSecret(t *testing.T) {
	const secret = "never-print-me-0123456789"
	connectEnv(t, map[string]string{"CONNECT_FAKE": "on", "CONNECT_PROVIDERS": "fake,fake", "CONNECT_FAKE_PUSH_SECRET": secret, "DATA_ENCRYPTION_KEY": secret})
	if _, err := LoadConnect("api"); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("%v", err)
	}
}

// D259: the consent cutoff is trimmed, empty or a calendar date, not after the policy in force; empty is the policy.
func TestLoadConnectMinPolicyVersion(t *testing.T) {
	for _, tc := range []struct {
		name, min, policy, want, err string
	}{
		{"unset is the policy in force", "", "2026-10-26", "2026-10-26", ""},
		{"blank is the policy in force", "  ", "2026-10-26", "2026-10-26", ""},
		{"the policy itself", "2026-10-26", "2026-10-26", "2026-10-26", ""},
		{"older than the policy", "2026-10-26", "2027-01-15", "2026-10-26", ""},
		{"trimmed", " 2026-10-26 ", "2026-12-01", "2026-10-26", ""},
		{"after the policy", "2026-12-01", "2026-10-26", "", "after PRIVACY_POLICY_VERSION"},
		{"not a date", "26-10-2026", "2026-10-26", "", "must be empty or a date"},
		{"not a calendar date", "2026-02-30", "2026-10-26", "", "must be empty or a date"},
		{"quoted", `"2026-10-26"`, "2026-10-26", "", "must be empty or a date"},
		{"a comment", "2026-10-26 # the cutoff", "2026-10-26", "", "must be empty or a date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connectEnv(t, map[string]string{"CONNECT_MIN_POLICY_VERSION": tc.min, "PRIVACY_POLICY_VERSION": tc.policy})
			c, err := LoadConnect("ingest")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil || c.MinPolicyVersion != tc.want {
				t.Fatalf("%q %v, want %q", c.MinPolicyVersion, err, tc.want)
			}
		})
	}
	// The api does not read it: a bad value there is ingest's to refuse.
	connectEnv(t, map[string]string{"CONNECT_MIN_POLICY_VERSION": "garbage", "PRIVACY_POLICY_VERSION": "2026-10-26"})
	if c, err := LoadConnect("api"); err != nil || c.MinPolicyVersion != "" {
		t.Fatalf("api: %+v %v", c, err)
	}
}

func TestGarminPushConfig(t *testing.T) {
	const base = "CONNECT_GARMIN_PUSH_"
	seg, prev := strings.Repeat("a", 48), strings.Repeat("b", 48)
	const net = "192.0.2.0/24"
	for i, tc := range []struct{ current, previous, cidrs, limit, bad string }{
		{"", "", "", "", ""}, {seg, "", net, "", ""}, {seg, prev, net + ", 2001:db8::/32", "1", ""},
		{seg, "", "", "", "CIDRS"}, {"", "", net, "", "SEGMENT"}, {"", prev, "", "", "SEGMENT"},
		{seg, seg, net, "", "SEGMENT_PREVIOUS"}, {seg, prev + "a", net, "", "SEGMENT_PREVIOUS"},
		{seg[1:], "", net, "", "SEGMENT"}, {strings.ToUpper(seg), "", net, "", "SEGMENT"}, {seg + " ", "", net, "", "SEGMENT"},
		{seg, "", "::/0", "", "CIDRS"}, {seg, "", "0.0.0.0/0", "", "CIDRS"}, {seg, "", "bad", "", "CIDRS"},
		{seg, "", net + ",", "", "CIDRS"}, {seg, "", strings.Repeat(net+",", 40) + net, "", "CIDRS"},
		{seg, "", strings.Repeat(net+",", 39) + net, "4194304", ""},
		{seg, "", net, "4194305", "MAX_BYTES"}, {seg, "", net, "0", "MAX_BYTES"}, {seg, "", net, "bad", "MAX_BYTES"},
	} {
		connectEnv(t, map[string]string{"CONNECT_PROVIDERS": "garmin", base + "TYPES": "deregistrations,permissions", base + "SEGMENT": tc.current, base + "SEGMENT_PREVIOUS": tc.previous, base + "CIDRS": tc.cidrs, base + "MAX_BYTES": tc.limit})
		c, err := LoadConnect("ingest")
		if tc.bad != "" {
			if err == nil || err.Error() != base+tc.bad {
				t.Errorf("case %d: missing or unsafe error", i)
			}
			continue
		}
		want := int64(4 << 20)
		if tc.limit == "1" {
			want = 1
		}
		if err != nil || c.GarminPush.Segment != tc.current || c.GarminPush.Previous != tc.previous || c.GarminPush.MaxBytes != want {
			t.Errorf("case %d: wrong config", i)
		}
	}
	connectEnv(t, map[string]string{base + "SEGMENT": "bad"})
	if _, err := LoadConnect("api"); err != nil {
		t.Fatal("api read receiver config")
	}
}

func TestGarminPushTypes(t *testing.T) {
	const key = "CONNECT_GARMIN_PUSH_TYPES"
	const notices = "deregistrations,permissions"
	for _, tc := range []struct {
		types         string
		active, valid bool
	}{
		{"", false, true}, {"", true, false}, {"  ", true, false},
		{"permissions", true, true}, {"deregistrations", true, true},
		{"sleeps,hrv," + notices, false, true},
		{"sleeps,hrv,dailies,activities," + notices, true, true},
		{"sleeps,permissions", true, false}, {"hrv,deregistrations", true, false},
		{"dailies", false, false}, {"activities,permissions", false, false},
		{"unknown," + notices, false, false}, {"daily," + notices, true, false},
		{"hrv,hrv," + notices, true, false}, {notices + ",permissions", false, false},
		{notices + ",", true, false}, {",permissions", false, false},
	} {
		connectEnv(t, map[string]string{key: tc.types})
		if tc.active {
			t.Setenv("CONNECT_GARMIN_PUSH_SEGMENT", strings.Repeat("a", 48))
			t.Setenv("CONNECT_GARMIN_PUSH_CIDRS", "192.0.2.0/24")
		}
		c, err := LoadConnect("ingest")
		if !tc.valid {
			if err == nil || err.Error() != key {
				t.Error("invalid delivery types accepted or unsafe error")
			}
			continue
		}
		if err != nil {
			t.Fatal("valid delivery types rejected")
		}
		if tc.types != "" {
			if len(c.GarminPush.Types) != strings.Count(tc.types, ",")+1 {
				t.Error("unexpected delivery type")
			}
			for name := range strings.SplitSeq(tc.types, ",") {
				if !c.GarminPush.Types[name] {
					t.Error("missing delivery type")
				}
			}
		}
	}
}

func TestConnectGarminPreview(t *testing.T) {
	for _, svc := range []string{"api", "ingest"} {
		for _, v := range []string{"", "off", "on", "true", " on "} {
			connectEnv(t, map[string]string{"CONNECT_GARMIN_PREVIEW": v})
			c, err := LoadConnect(svc)
			if (err == nil) != (v == "" || v == "off") || c.GarminPreview {
				t.Errorf("%s without garmin, switch %q: %v", svc, v, err)
			}
		}
		env := map[string]string{"CONNECT_GARMIN_PREVIEW": "on", "CONNECT_PROVIDERS": "garmin", "CONNECT_GARMIN_USER_CAP": "1",
			"CONNECT_GARMIN_CLIENT_ID": "id", "CONNECT_GARMIN_CLIENT_SECRET": "secret", "CONNECT_CALLBACK_BASE": "https://example.invalid", "DATA_ENCRYPTION_KEY": "k"}
		for _, key := range garminURLs {
			env[key] = "https://provider.invalid/path"
		}
		connectEnv(t, env)
		for _, policy := range []string{"2026-12-17", "2026-12-08"} {
			t.Setenv("PRIVACY_POLICY_VERSION", policy)
			if c, err := LoadConnect(svc); err != nil || !c.GarminPreview {
				t.Fatalf("%s refused preview: %v", svc, err)
			}
		}
		t.Setenv("CONNECT_GARMIN_USER_CAP", "2")
		if _, err := LoadConnect(svc); (err != nil) != (svc == "api") {
			t.Errorf("%s cap 2: %v", svc, err)
		}
	}
}

// D468 step 3: only "on" applies, and only ingest reads it; absent (empty) and off are off; anything else is off
// and reported unknown, never a refused start.
func TestConnectGarminApply(t *testing.T) {
	for _, tc := range []struct {
		raw         string
		on, unknown bool
	}{
		{raw: ""}, {raw: "off"}, {raw: "on", on: true},
		{raw: "true", unknown: true}, {raw: " on", unknown: true}, {raw: "ON", unknown: true}, {raw: "1", unknown: true},
	} {
		connectEnv(t, map[string]string{"CONNECT_GARMIN_APPLY": tc.raw})
		c, err := LoadConnect("ingest")
		if err != nil || c.GarminApply != tc.on || c.GarminApplyUnknown != tc.unknown {
			t.Errorf("ingest %q: apply %v unknown %v err %v", tc.raw, c.GarminApply, c.GarminApplyUnknown, err)
		}
		if c, err := LoadConnect("api"); err != nil || c.GarminApply || c.GarminApplyUnknown {
			t.Errorf("api read %q", tc.raw)
		}
	}
}

func TestSleepSignalSwitches(t *testing.T) {
	const policy = "2099-12-30" // synthetic only
	for _, tc := range []struct {
		name, flag, version, minimum string
		apply, preview, want         bool
	}{
		{"approved", "on", policy, "", true, false, true},
		{"explicit current minimum", "on", policy, policy, true, false, true},
		{"other signal only", "on", "", "", true, false, false},
		{"off", "off", policy, "", true, false, false},
		{"unknown flag", "true", policy, "", true, false, false},
		{"held", "on", policy, "", false, false, false},
		{"preview", "on", policy, "", true, true, false},
		{"old consent accepted", "on", policy, "2099-01-01", true, false, false},
		{"different policy", "on", "2099-12-31", "", true, false, false},
	} {
		c := Connect{GarminApply: tc.apply, GarminPreview: tc.preview, MinPolicyVersion: tc.minimum}
		if c.sleepSignalAllowed(tc.flag, policy, tc.version) != tc.want {
			t.Error(tc.name)
		}
	}
}

// Preview and general connection consent do not authorize either optional series.
func TestSleepSignalsNeedSpecificPolicy(t *testing.T) {
	for _, policy := range []string{"2026-12-08", "2026-12-17", "2026-12-23", "2099-12-31"} {
		for _, preview := range []string{"off", "on"} {
			connectEnv(t, map[string]string{
				"CONNECT_PROVIDERS": "garmin", "PRIVACY_POLICY_VERSION": policy, "CONNECT_GARMIN_PREVIEW": preview,
				"CONNECT_GARMIN_APPLY": "on", "CONNECT_GARMIN_SLEEP_RESPIRATION": "on", "CONNECT_GARMIN_SLEEP_OXYGEN": "on",
			})
			c, err := LoadConnect("ingest")
			if err != nil || !c.GarminApply || c.GarminSleepOxygen || c.GarminSleepRespiration {
				t.Fatalf("unapproved series in %s, preview %s: %v", policy, preview, err)
			}
		}
	}
}
