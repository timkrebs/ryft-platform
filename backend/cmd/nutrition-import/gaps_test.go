package main

import (
	"strings"
	"testing"

	"github.com/timkrebs/ryft/internal/store"
)

// -gaps stands alone and keeps k at 5 or more; the table holds what the database listed and nothing else.
func TestGapsSettings(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"-gaps"}, true},
		{[]string{"-gaps", "-gap-k", "12"}, true},
		{[]string{"-gaps", "-gap-k", "4"}, false},
		{[]string{"-gaps", "-gap-k", "0"}, false},
		{[]string{"-gaps", "-write"}, false},
		{[]string{"-gaps", "-stats"}, false},
		{[]string{"-gaps", "-input", "x.jsonl"}, false},
	} {
		s, err := readSettings(tc.args)
		if (err == nil) != tc.ok {
			t.Errorf("%v: err %v", tc.args, err)
		}
		if err == nil && !s.gaps {
			t.Errorf("%v: not the gap list", tc.args)
		}
	}
	if s, err := readSettings([]string{"-gaps"}); err != nil || s.gapK != 5 {
		t.Errorf("default k %d, %v", s.gapK, err)
	}
}

func TestPrintGaps(t *testing.T) {
	var b strings.Builder
	if err := printGaps(&b, []store.CatalogGapRow{{GTIN: "04006040197012", Accounts: "20-49", MonthsSeen: 3},
		{GTIN: "00012345678905", Accounts: "5-9", MonthsSeen: 1}}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || strings.Fields(lines[0])[0] != "gtin" ||
		strings.Join(strings.Fields(lines[1]), " ") != "04006040197012 20-49 3" ||
		strings.Join(strings.Fields(lines[2]), " ") != "00012345678905 5-9 1" {
		t.Errorf("table:\n%s", b.String())
	}
}
