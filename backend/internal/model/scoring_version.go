package model

import (
	"slices"
	"strconv"
	"strings"
)

// ScoringVersionAtLeast reports whether version (YEAR.MONTH.N) is min or a later model,
// comparing the three parts as numbers ("2026.11.10" is after "2026.11.9").
// A version that does not parse is never at least anything.
func ScoringVersionAtLeast(version, min string) bool {
	v, okV := modelParts(version)
	m, okM := modelParts(min)
	return okV && okM && slices.Compare(v[:], m[:]) >= 0
}

func modelParts(version string) ([3]int, bool) {
	var p [3]int
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return p, false
	}
	for i, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || strconv.Itoa(n) != s {
			return p, false
		}
		p[i] = n
	}
	return p, true
}
