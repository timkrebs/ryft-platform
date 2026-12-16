package model

import "testing"

func TestNamesMealPhotoPublic(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"2026-12-17", false},
		{"2026-12-08", false},
		{"2026-12-18", false},
		{"", false},
	} {
		if got := NamesMealPhotoPublic(tc.version); got != tc.want {
			t.Errorf("NamesMealPhotoPublic(%q) = %t, want %t", tc.version, got, tc.want)
		}
	}
}
