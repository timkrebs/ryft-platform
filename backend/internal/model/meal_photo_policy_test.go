package model

import "testing"

// Privacy 2026-12-08 is the first version that names meal photo processing (D386). Every earlier version, and anything
// that is not a published version, must stay closed: a meal_photo grant counts only for a version that names it.
func TestNamesMealPhotoAIOnlyNamingVersions(t *testing.T) {
	for _, version := range []string{"", "2026-10-20", "2026-11-28", "2026-12-01", "test-policy", "2026-12-08 "} {
		if NamesMealPhotoAI(version) {
			t.Fatalf("meal photo processing accepted policy %q, which does not name it", version)
		}
	}
	if !NamesMealPhotoAI("2026-12-08") {
		t.Fatal("privacy 2026-12-08 names meal photo processing, but NamesMealPhotoAI refuses it")
	}
}
