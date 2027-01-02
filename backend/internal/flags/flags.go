package flags

import (
	"crypto/sha256"
	"encoding/binary"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// TTL is how long the app may cache an evaluation (GET /v1/config ttl_sec).
const TTL = 6 * 60 * 60

// keyPattern is a flag key: dotted lowercase segments, e.g. "train.enabled"
// (the same CHECK as migration 0014).
var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// nutrition.recognition takes a rollout since D412; the learning cohort stays allow-list-only.
var allowListOnlyKeys = map[string]struct{}{
	model.FlagConnectGarmin:              {}, // D459
	model.FlagNutritionRecognitionMemory: {}, // Meal recognition cohort (D406).
	model.FlagActivitiesGPSWalking:       {}, // D481, GPS pilot allow-list only.
	model.FlagActivitiesGPSRunning:       {}, // D481, GPS pilot allow-list only.
	// The pilot keys (D483): no percentage, and at most one account (Pilot).
	model.FlagNutritionDiary:      {},
	model.FlagHydration:           {},
	model.FlagActivitiesManual:    {},
	model.FlagActivitiesRecording: {},
}

// PilotKeys are the single-account pilot flags (D483): on only for the one account the row lists.
var PilotKeys = []string{model.FlagNutritionDiary, model.FlagHydration, model.FlagActivitiesManual, model.FlagActivitiesRecording}

// AllowListOnly reports whether a flag has no percentage rollout.
func AllowListOnly(key string) bool {
	_, ok := allowListOnlyKeys[key]
	return ok
}

// Pilot reports whether key is a single-account pilot flag (PilotKeys; a switch, so no caller can widen it).
func Pilot(key string) bool {
	switch key {
	case model.FlagNutritionDiary, model.FlagHydration, model.FlagActivitiesManual, model.FlagActivitiesRecording:
		return true
	}
	return false
}

// ValidKey says whether key may name a flag.
func ValidKey(key string) bool { return len(key) <= 64 && keyPattern.MatchString(key) }

// Bucket places a user in 0–99 for a flag: the first four bytes of
// SHA-256("<key>:<user id>"), big-endian, modulo 100. Stable per user and
// flag, independent between flags, so raising rollout_pct only adds users.
func Bucket(user uuid.UUID, key string) int {
	sum := sha256.Sum256([]byte(key + ":" + user.String()))
	return int(binary.BigEndian.Uint32(sum[:4]) % 100)
}

// On says whether user gets flag f: it is enabled, and the user is on its
// allow-list or in its first rollout_pct buckets, where rollout is supported. A pilot key is on only when its
// list is exactly the user: a row with two entries, even a duplicate, is off for everyone (D483, the D459 rule).
func On(f model.FeatureFlag, user uuid.UUID) bool {
	if !f.Enabled {
		return false
	}
	if Pilot(f.Key) {
		return len(f.AllowUserIDs) == 1 && f.AllowUserIDs[0] == user
	}
	return OnAllowList(f, user) || (!AllowListOnly(f.Key) && Bucket(user, f.Key) < f.RolloutPct)
}

// OnAllowList reports whether the flag explicitly lists the user.
func OnAllowList(f model.FeatureFlag, user uuid.UUID) bool {
	return slices.Contains(f.AllowUserIDs, user)
}

// AllowListed reports whether the user is explicitly listed for the key.
func AllowListed(all []model.FeatureFlag, key string, user uuid.UUID) bool {
	for _, f := range all {
		if f.Key == key {
			return OnAllowList(f, user)
		}
	}
	return false
}

// Evaluate is every flag for one user.
func Evaluate(all []model.FeatureFlag, user uuid.UUID) map[string]bool {
	out := make(map[string]bool, len(all))
	for _, f := range all {
		out[f.Key] = On(f, user)
	}
	return out
}

// FoodDiaryOn is the diary routes' flag gate (D478): the nutrition pilot or the diary cohort. The api's route gate,
// GET /v1/config's purposes and the store's write transaction all read it.
func FoodDiaryOn(all []model.FeatureFlag, user uuid.UUID) bool {
	return Enabled(all, model.FlagNutrition, user) || Enabled(all, model.FlagNutritionDiary, user)
}

// HydrationOn is the hydration routes' flag gate (D478), read like FoodDiaryOn.
func HydrationOn(all []model.FeatureFlag, user uuid.UUID) bool {
	return Enabled(all, model.FlagHydration, user)
}

// Enabled says whether user gets the flag key; a flag that does not exist is off.
func Enabled(all []model.FeatureFlag, key string, user uuid.UUID) bool {
	for _, f := range all {
		if f.Key == key {
			return On(f, user)
		}
	}
	return false
}
