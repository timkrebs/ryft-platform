package main

import (
	"log/slog"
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

// -gaps prints raw GTINs: on Cloud Run (a job or a service) that is the log, so it refuses before any connection.
func TestGapsRefuseCloudRun(t *testing.T) {
	for _, env := range []string{"CLOUD_RUN_JOB", "K_SERVICE"} {
		t.Run(env, func(t *testing.T) {
			t.Setenv("CLOUD_RUN_JOB", "")
			t.Setenv("K_SERVICE", "")
			t.Setenv(env, "nutrition-import")
			t.Setenv("NUTRITION_IMPORT_DATABASE_URL", "postgres://unused.invalid/db")
			var b strings.Builder
			err := run(t.Context(), []string{"-gaps"}, &b, slog.New(slog.DiscardHandler))
			if err == nil || !strings.Contains(err.Error(), "never on Cloud Run") || b.Len() != 0 {
				t.Errorf("err %v, output %q", err, b.String())
			}
		})
	}
	for _, tc := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{}, true},
		{map[string]string{"CLOUD_RUN_JOB": "nutrition-import"}, false},
		{map[string]string{"K_SERVICE": "api"}, false},
		{map[string]string{"CLOUD_RUN_JOB": "x", "K_SERVICE": "y"}, false},
	} {
		if got := gapsHere(func(k string) string { return tc.env[k] }) == nil; got != tc.want {
			t.Errorf("%v: allowed %v, want %v", tc.env, got, tc.want)
		}
	}
}

func TestPrintGaps(t *testing.T) {
	var b strings.Builder
	if err := printGaps(&b, []store.CatalogGapRow{{GTIN: "04006040197012", Accounts: "20-49"},
		{GTIN: "00012345678905", Accounts: "5-9"}}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "gtin accounts" ||
		strings.Join(strings.Fields(lines[1]), " ") != "04006040197012 20-49" ||
		strings.Join(strings.Fields(lines[2]), " ") != "00012345678905 5-9" {
		t.Errorf("table:\n%s", b.String())
	}
}
