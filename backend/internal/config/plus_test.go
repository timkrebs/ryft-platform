package config

import "testing"

func TestPlusSandboxCloudRun(t *testing.T) {
	t.Setenv("PLUS_SANDBOX", "accept")
	for _, key := range cloudRunEnv {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "service")
			if _, err := LoadPlus(); err == nil {
				t.Fatal("accept on Cloud Run")
			}
		})
	}
}
func TestPlusSandboxBetaOnCloudRun(t *testing.T) {
	t.Setenv("K_SERVICE", "api")
	t.Setenv("PLUS_SANDBOX", "beta")
	c, err := LoadPlus()
	if err != nil || c.Sandbox != "beta" {
		t.Fatalf("beta on Cloud Run: %q, %v", c.Sandbox, err)
	}
}

func TestPlusConfiguration(t *testing.T) {
	t.Setenv("PLUS_PRODUCT_IDS", "first, second")
	t.Setenv("PLUS_FEATURES", `{"coach.ask":false}`)
	c, err := LoadPlus()
	if err != nil || c.Public.ProductIDs[0] != "first" || c.Public.ProductIDs[1] != "second" || c.Public.Features["coach.ask"] || !c.Public.Features["coach.note"] {
		t.Fatalf("config: %v", err)
	}
	t.Setenv("APPSTORE_ISSUER_ID", "issuer")
	if _, err := LoadPlus(); err == nil {
		t.Fatal("partial credentials accepted")
	}
}
