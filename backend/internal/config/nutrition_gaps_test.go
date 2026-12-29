package config

import (
	"strings"
	"testing"
)

// Unset is off, both halves are needed, a malformed value stops the start, and the error never quotes the value.
func TestLoadNutritionGaps(t *testing.T) {
	const key = "q83vEjRWeJq83vEjRWeJq83vEjRWeJq83vEjRWeJq80=" // 32 bytes
	for _, tc := range []struct {
		name, key, min string
		configured     bool
		wantErr        bool
	}{
		{name: "unset is off"},
		{name: "a key alone counts nobody", key: key},
		{name: "a version alone counts nobody", min: "2027-01-15"},
		{name: "both", key: key, min: "2027-01-15", configured: true},
		{name: "spaces are trimmed", key: " " + key + " ", min: " 2027-01-15 ", configured: true},
		{name: "a short key", key: "c2hvcnQ=", min: "2027-01-15", wantErr: true},
		{name: "a key that is no base64", key: "not base64 at all!", wantErr: true},
		{name: "a URL-safe key is refused", key: strings.NewReplacer("+", "-", "/", "_").Replace("+/+/" + key[4:]), wantErr: true},
		{name: "a version that is no date", key: key, min: "latest", wantErr: true},
		{name: "a version with a suffix", key: key, min: "2027-01-15b", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NUTRITION_GAP_KEY", tc.key)
			t.Setenv("NUTRITION_GAP_MIN_POLICY_VERSION", tc.min)
			g, err := LoadNutritionGaps()
			if tc.wantErr {
				if err == nil {
					t.Fatal("want an error")
				}
				for _, secret := range []string{tc.key, strings.TrimSpace(tc.min)} {
					if secret != "" && strings.Contains(err.Error(), secret) {
						t.Errorf("the error quotes the value: %v", err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if g.Configured() != tc.configured {
				t.Errorf("Configured() = %v, want %v", g.Configured(), tc.configured)
			}
			if tc.key != "" && len(g.Key) != 32 {
				t.Errorf("key of %d bytes", len(g.Key))
			}
		})
	}
}
