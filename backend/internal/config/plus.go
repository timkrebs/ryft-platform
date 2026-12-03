package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// PlusPublic holds the purchase configuration the API serves to the app.
type PlusPublic struct {
	ProductIDs          []string
	SubscriptionGroupID *string
	Features            map[string]bool
}

// Plus holds the environment settings for App Store verification and purchases.
type Plus struct {
	Public                                  PlusPublic
	Retired                                 []string
	Sandbox, Bundle, IssuerID, KeyID, KeyP8 string
	// ErasureKey keys the hash an account's deletion leaves per purchase (D362): 32 bytes, nil when unset.
	ErasureKey []byte
}

// plusErasureKeyLen is the size of PLUS_ERASURE_KEY once decoded.
const plusErasureKeyLen = 32

// LoadPlus validates and reads the API’s Plus settings.
func LoadPlus() (Plus, error) {
	c := Plus{Sandbox: strings.TrimSpace(os.Getenv("PLUS_SANDBOX")), Bundle: strings.TrimSpace(os.Getenv("APPSTORE_BUNDLE_ID")),
		IssuerID: strings.TrimSpace(os.Getenv("APPSTORE_ISSUER_ID")), KeyID: strings.TrimSpace(os.Getenv("APPSTORE_KEY_ID")), KeyP8: strings.TrimSpace(os.Getenv("APPSTORE_KEY_P8"))}
	switch c.Sandbox {
	case "":
		c.Sandbox = "refuse"
	case "refuse", "allowlist":
	case "accept":
		for _, key := range cloudRunEnv {
			if os.Getenv(key) != "" {
				return Plus{}, errors.New("PLUS_SANDBOX=accept is refused on Cloud Run")
			}
		}
	default:
		return Plus{}, errors.New("PLUS_SANDBOX must be refuse, allowlist or accept")
	}
	if c.Bundle == "" {
		c.Bundle = "dev.timkrebs.ryft"
	}
	if (c.IssuerID != "" || c.KeyID != "" || c.KeyP8 != "") && (c.IssuerID == "" || c.KeyID == "" || c.KeyP8 == "") {
		return Plus{}, errors.New("APPSTORE_ISSUER_ID, APPSTORE_KEY_ID and APPSTORE_KEY_P8 must be set together")
	}
	// Secret Manager values made with `openssl rand -base64 32` end in a newline: trimmed. Never in an error.
	if raw := strings.TrimSpace(os.Getenv("PLUS_ERASURE_KEY")); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != plusErasureKeyLen {
			return Plus{}, errors.New("PLUS_ERASURE_KEY must be the base64 of exactly 32 bytes")
		}
		c.ErasureKey = key
	}
	c.Public = DefaultPlusConfig()
	c.Public.ProductIDs = plusProducts(os.Getenv("PLUS_PRODUCT_IDS"))
	c.Retired = plusProducts(os.Getenv("PLUS_RETIRED_PRODUCT_IDS"))
	if group := strings.TrimSpace(os.Getenv("PLUS_SUBSCRIPTION_GROUP_ID")); group != "" {
		c.Public.SubscriptionGroupID = &group
	}
	if raw := strings.TrimSpace(os.Getenv("PLUS_FEATURES")); raw != "" {
		var overrides map[string]*bool
		if json.Unmarshal([]byte(raw), &overrides) != nil || overrides == nil {
			return Plus{}, errors.New("PLUS_FEATURES must be a JSON object of booleans")
		}
		for k, v := range overrides {
			if v == nil || k == "" {
				return Plus{}, errors.New("PLUS_FEATURES must be a JSON object of booleans")
			}
			c.Public.Features[k] = *v
		}
	}
	return c, nil
}

// DefaultPlusConfig returns an empty catalog with the five Plus features enabled.
func DefaultPlusConfig() PlusPublic {
	return PlusPublic{ProductIDs: []string{}, Features: map[string]bool{
		"coach.note": true, "coach.weekly_review": true, "coach.proposals": true, "coach.ask": true, "nutrition.photo": true}}
}

func plusProducts(raw string) []string {
	ids := []string{}
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
