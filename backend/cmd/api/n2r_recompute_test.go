package main

import (
	"io"
	"testing"
)

func TestParseN2RRecomputeDays(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want int
		ok   bool
	}{
		{"default", nil, 60, true},
		{"minimum (the tuning lookback and today)", []string{"-days", "30"}, 30, true},
		{"shorter than the tuning lookback", []string{"-days", "29"}, 0, false},
		{"maximum", []string{"-days=120"}, 120, true},
		{"zero", []string{"-days", "0"}, 0, false},
		{"negative", []string{"-days=-1"}, 0, false},
		{"over maximum", []string{"-days", "121"}, 0, false},
		{"malformed", []string{"-days", "today"}, 0, false},
		{"missing", []string{"-days"}, 0, false},
		{"unknown flag", []string{"-from"}, 0, false},
		{"unexpected argument", []string{"60"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseN2RRecomputeDays(tc.args, io.Discard)
			if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
				t.Fatalf("got %d, %v, want %d, success=%t", got, err, tc.want, tc.ok)
			}
		})
	}
}
