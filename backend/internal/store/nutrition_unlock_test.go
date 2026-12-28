package store

import (
	"errors"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/config"
)

// TestRecognitionPlusPolicyDefaultIsPlusOnly pins what the default feature map means for meal photos:
// "nutrition.photo": true requires an active Plus entitlement; false would offer photos without Plus; a map
// without the key offers no photos. The diary has no such check (cmd/api TestNutritionUnlockMatrix).
func TestRecognitionPlusPolicyDefaultIsPlusOnly(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	entitled := func(active bool) func(PlusAccountFacts, time.Time) bool {
		return func(PlusAccountFacts, time.Time) bool { return active }
	}
	defaults := config.DefaultPlusConfig().Features
	if !defaults["nutrition.photo"] {
		t.Fatal(`the default Plus features must carry "nutrition.photo": true`)
	}
	for _, tc := range []struct {
		name     string
		policy   RecognitionPlusPolicy
		refused  bool
		needPlus bool
	}{
		{"default without Plus", RecognitionPlusPolicy{Features: defaults, IsEntitled: entitled(false)}, true, true},
		{"default with Plus", RecognitionPlusPolicy{Features: defaults, IsEntitled: entitled(true)}, false, true},
		{"default without an evaluator", RecognitionPlusPolicy{Features: defaults}, true, true},
		{"offered to everyone", RecognitionPlusPolicy{Features: map[string]bool{"nutrition.photo": false}, IsEntitled: entitled(false)}, false, false},
		{"not offered", RecognitionPlusPolicy{Features: map[string]bool{}, IsEntitled: entitled(true)}, true, false},
	} {
		err := tc.policy.check(PlusAccountFacts{}, now)
		if refused := errors.Is(err, ErrRecognitionPlus); refused != tc.refused || (err != nil && !refused) {
			t.Errorf("%s: error %v, want refused=%t", tc.name, err, tc.refused)
		}
		if tc.policy.requiresPlus() != tc.needPlus {
			t.Errorf("%s: requiresPlus=%t", tc.name, !tc.needPlus)
		}
	}
}
