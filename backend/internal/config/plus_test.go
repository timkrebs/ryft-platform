package config

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

// The erasure key is base64 of exactly 32 bytes; a trailing newline (openssl's output) is trimmed, anything else
// refuses to start, and the refusal never carries the value. Keys are made at runtime: no secret-looking literal.
func TestPlusErasureKey(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	encode := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	for _, tc := range []struct {
		name, env string
		want      []byte
		fail      bool
	}{
		{"unset", "", nil, false},
		{"blank", " \n", nil, false},
		{"valid", encode(key), key, false},
		{"trailing newline", encode(key) + "\n", key, false},
		{"surrounding space", "  " + encode(key) + " \r\n", key, false},
		{"31 bytes", encode(key[:31]), nil, true},
		{"33 bytes", encode(append(bytes.Clone(key), 1)), nil, true},
		{"not base64", strings.Repeat("!", 44), nil, true},
		{"unpadded", strings.TrimRight(encode(key), "="), nil, true},
		{"url alphabet", base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xff}, 16)), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PLUS_ERASURE_KEY", tc.env)
			c, err := LoadPlus()
			switch {
			case tc.fail && err == nil:
				t.Fatal("accepted")
			case tc.fail && strings.Contains(err.Error(), strings.TrimSpace(tc.env)):
				t.Fatalf("the refusal repeats the value: %v", err)
			case !tc.fail && err != nil:
				t.Fatal(err)
			case !bytes.Equal(c.ErasureKey, tc.want):
				t.Fatalf("key %d bytes, want %d", len(c.ErasureKey), len(tc.want))
			}
		})
	}
}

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
