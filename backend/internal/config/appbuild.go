package config

import (
	"fmt"
	"regexp"
	"strings"
)

// AppMinBuild is the minimum app build of api and ingest (D469; docs/API.md → Conventions → Launch controls →
// Minimum build). Each value is "" (no minimum) or a build in the form of X-RYFT-App-Build.
type AppMinBuild struct {
	Soft string // APP_MIN_BUILD_SOFT: below it GET /v1/config says app_update soft; nothing is refused
	Hard string // APP_MIN_BUILD_HARD: below it every user route but the narrow path and GET /v1/config is 403 update_required
}

// buildForm is AA1's X-RYFT-App-Build: digits and up to three dots (gate.AppBuild reads the header with the same rule).
var buildForm = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}$`)

// maxBuildLen is the longest build the header may carry.
const maxBuildLen = 24

// ValidBuild says whether s is a build in the header's form.
func ValidBuild(s string) bool { return len(s) <= maxBuildLen && buildForm.MatchString(s) }

// LoadAppMinBuild reads APP_MIN_BUILD_SOFT and APP_MIN_BUILD_HARD (both empty by default, trimmed). A value that
// is not a build counts as empty and is returned as one error each, for one error line at start-up: a minimum
// never stops a service from starting, and a malformed one refuses nothing (D469). No error holds the value.
func LoadAppMinBuild(getenv func(string) string) (AppMinBuild, []error) {
	var m AppMinBuild
	var errs []error
	for _, v := range []struct {
		name string
		to   *string
	}{{"APP_MIN_BUILD_SOFT", &m.Soft}, {"APP_MIN_BUILD_HARD", &m.Hard}} {
		raw := strings.TrimSpace(getenv(v.name))
		switch {
		case raw == "":
		case ValidBuild(raw):
			*v.to = raw
		default:
			errs = append(errs, fmt.Errorf("%s is not a build (digits and up to three dots, at most %d characters): ignored, no minimum", v.name, maxBuildLen))
		}
	}
	return m, errs
}

// CompareBuild compares two valid builds component by component as whole numbers, a missing component counting
// as 0: -1 when a is below b, 0 when equal, 1 when above. The components are compared as digit strings, so no
// value overflows.
func CompareBuild(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		x, y := "0", "0"
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		if c := compareDigits(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// compareDigits compares two non-empty digit strings as numbers.
func compareDigits(x, y string) int {
	x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
	switch {
	case len(x) != len(y):
		if len(x) < len(y) {
			return -1
		}
		return 1
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}
