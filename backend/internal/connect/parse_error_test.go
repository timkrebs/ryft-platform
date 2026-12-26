package connect

import (
	"errors"
	"fmt"
	"testing"
)

// A reason is from the fixed set or "other", and a ParseError stays ErrBadRecord (D468).
func TestParseReasonBounded(t *testing.T) {
	for err, want := range map[error]string{
		ParseError{Code: "day"}:                       "day",
		fmt.Errorf("wrapped: %w", ParseError{"size"}): "size",
		ParseError{Code: "private-value 41.5"}:        "other",
		ParseError{}:                                  "other",
		ErrBadRecord:                                  "other",
		errors.New("transient"):                       "other",
	} {
		if got := ParseReason(err); got != want {
			t.Errorf("%v: %s", err, got)
		}
	}
	for code := range parseCodes {
		if err := (ParseError{Code: code}); !errors.Is(err, ErrBadRecord) || ParseReason(err) != code {
			t.Errorf("code %s", code)
		}
	}
}
