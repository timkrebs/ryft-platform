package nutrition

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// gtinCasesPath is the table the Python ETL's tests/test_gtin.py reads too: one set of rules for both (D474).
var gtinCasesPath = filepath.Join("..", "..", "..", "scripts", "etl", "tests", "gtin_cases.json")

type gtinCase struct {
	Input  string  `json:"input"`
	Valid  bool    `json:"valid"`
	GTIN14 *string `json:"gtin14"`
	Reason string  `json:"reason"`
	Note   string  `json:"note"`
}

func TestGTINSharedCases(t *testing.T) {
	raw, err := os.ReadFile(gtinCasesPath)
	if err != nil {
		t.Fatalf("read the shared GTIN table: %v", err)
	}
	var table struct {
		Cases []gtinCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatalf("parse %s: %v", gtinCasesPath, err)
	}
	if len(table.Cases) < 20 {
		t.Fatalf("the shared table has %d cases; it lost rows", len(table.Cases))
	}
	reasons := map[string]bool{}
	for _, tc := range table.Cases {
		reasons[tc.Reason] = true
		want := ""
		if tc.GTIN14 != nil {
			want = *tc.GTIN14
		}
		if tc.Valid != (tc.GTIN14 != nil) || tc.Valid != (tc.Reason == GTINOK) {
			t.Errorf("%q (%s): the row contradicts itself", tc.Input, tc.Note)
			continue
		}
		got, reason := CheckGTIN(tc.Input)
		if got != want || reason != tc.Reason {
			t.Errorf("CheckGTIN(%q) (%s) = %q, %q; want %q, %q", tc.Input, tc.Note, got, reason, want, tc.Reason)
		}
		normal, err := GTIN(tc.Input)
		if normal != want || (err == nil) != tc.Valid {
			t.Errorf("GTIN(%q) (%s) = %q, %v; want %q, valid %t", tc.Input, tc.Note, normal, err, want, tc.Valid)
		}
		if tc.Valid && len(normal) != 14 {
			t.Errorf("GTIN(%q) = %q: the normal form has 14 digits", tc.Input, normal)
		}
	}
	for _, reason := range []string{GTINOK, GTINNonDigit, GTINLength, GTINAllZeros, GTINCheckDigit} {
		if !reasons[reason] {
			t.Errorf("the shared table has no %s case", reason)
		}
	}
}
