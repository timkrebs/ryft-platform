package config

import (
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"time"
)

// NutritionGaps is the api's setting for counting unknown barcodes toward the catalog's gap list (D474, migration
// 0131). Both halves are needed: without the key or without the policy version nothing is counted.
type NutritionGaps struct {
	// Key is NUTRITION_GAP_KEY decoded: 32 random bytes (Secret Manager `nutrition-gap-key`), the HMAC key that maps an
	// account to its sketch slot. Nil when unset.
	Key []byte
	// MinPolicyVersion is NUTRITION_GAP_MIN_POLICY_VERSION: the first privacy text (YYYY-MM-DD) that names the
	// counting and its purpose. An account is counted only while its consent in force is of this version or later.
	// Empty: nobody is counted.
	MinPolicyVersion string
}

// Configured says whether both halves are set; the api still counts only while the text in force names the
// counting (cmd/api) and the switch is on (the database).
func (g NutritionGaps) Configured() bool { return len(g.Key) > 0 && g.MinPolicyVersion != "" }

// gapKeyBytes is the size of NUTRITION_GAP_KEY once decoded.
const gapKeyBytes = 32

// LoadNutritionGaps reads the two settings. A malformed value stops the start; its error quotes nothing of it.
func LoadNutritionGaps() (NutritionGaps, error) {
	var g NutritionGaps
	if raw := strings.TrimSpace(os.Getenv("NUTRITION_GAP_KEY")); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != gapKeyBytes {
			return NutritionGaps{}, errors.New("NUTRITION_GAP_KEY must be the standard base64 of 32 random bytes " +
				"(openssl rand -base64 32); unset, no unknown barcode is counted")
		}
		g.Key = key
	}
	if v := strings.TrimSpace(os.Getenv("NUTRITION_GAP_MIN_POLICY_VERSION")); v != "" {
		if _, err := time.Parse(time.DateOnly, v); err != nil {
			return NutritionGaps{}, errors.New("NUTRITION_GAP_MIN_POLICY_VERSION must be a privacy policy version " +
				"(YYYY-MM-DD); unset, no unknown barcode is counted")
		}
		g.MinPolicyVersion = v
	}
	return g, nil
}
