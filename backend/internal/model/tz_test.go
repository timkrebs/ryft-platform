package model

import "testing"

// ValidTZ is the profile's zone rule: an IANA name, never "" or "Local", which Go loads and PostgreSQL refuses.
func TestValidTZ(t *testing.T) {
	for tz, want := range map[string]bool{
		"Europe/Berlin": true, "UTC": true, "America/Argentina/Buenos_Aires": true, "Etc/GMT-14": true,
		"Local": false, "": false, " UTC": false, "UTC\n": false, "Mars/Olympus": false, "../etc/passwd": false,
	} {
		if got := ValidTZ(tz); got != want {
			t.Errorf("ValidTZ(%q) = %v, want %v", tz, got, want)
		}
	}
}
