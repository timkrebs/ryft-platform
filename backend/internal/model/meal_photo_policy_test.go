package model

import "testing"

func TestNamesMealPhotoAIClosesUntilPublication(t *testing.T) {
	for _, version := range []string{"", "2026-12-01", "test-policy"} {
		if NamesMealPhotoAI(version) {
			t.Fatalf("meal photo processing accepted unpublished policy %q", version)
		}
	}
}
