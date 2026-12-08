package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"

	"github.com/timkrebs/ryft/internal/metrics"
)

func TestMealPhotoSpendTick(t *testing.T) {
	// In the local timezone it is January, but the UTC ledger is still December.
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, time.FixedZone("test", 3600))
	for _, tc := range []struct {
		name    string
		spend   uint64
		ceiling int64
		ratio   float64
		warn    bool
	}{
		{"below threshold", 799, 1000, .799, false},
		{"at threshold", 800, 1000, .8, true},
		{"above threshold", 1000, 1000, 1, true},
		{"closed ceiling", 1000, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			reads := 0
			read := func(_ context.Context, at time.Time) (uint64, error) {
				reads++
				if !at.Equal(now) {
					t.Errorf("reading spend at %s, want %s", at, now)
				}
				return tc.spend, nil
			}
			if err := checkMealPhotoSpend(t.Context(), read, log, tc.ceiling, now); err != nil {
				t.Fatal(err)
			}
			if reads != 1 {
				t.Errorf("spend reads = %d, want 1", reads)
			}
			var metric dto.Metric
			if err := metrics.MealPhotoSpendRatio.Write(&metric); err != nil || metric.GetGauge().GetValue() != tc.ratio {
				t.Errorf("gauge = %g, want %g: %v", metric.GetGauge().GetValue(), tc.ratio, err)
			}
			if !tc.warn {
				if logs.Len() != 0 {
					t.Errorf("unexpected notice: %s", &logs)
				}
				return
			}
			var entry map[string]any
			line := strings.TrimSpace(logs.String())
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("want one notice line, got %q: %v", line, err)
			}
			if entry["level"] != "WARN" || entry["msg"] != "meal photo spend high" ||
				entry["ratio"] != tc.ratio || entry["spend_micro_usd"] != float64(tc.spend) ||
				entry["ceiling_micro_usd"] != float64(tc.ceiling) || entry["month"] != "2026-12" || len(entry) != 7 {
				t.Errorf("unexpected notice: %s", line)
			}
		})
	}
}
