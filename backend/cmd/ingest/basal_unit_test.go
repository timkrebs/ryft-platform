package main

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// Codex's first round on #270 (D310): basal_energy is kcal (API.md → the unit table). A sample in another unit
// (kJ, "Cal", none) is no kcal value however plausible its number looks, so it is dropped and counted like a
// value outside 0–5 000 (D312): ignored.samples.unknown_type, 200, nothing else refused.
func TestScreenDropsBasalEnergyNotInKcal(t *testing.T) {
	now := time.Now()
	sample := func(typ, unit string, value float64) model.Sample {
		return model.Sample{Type: typ, Start: now, End: now, Value: value, Unit: unit, Source: "Watch"}
	}
	req := model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{
		sample(model.SampleBasalEnergy, "kcal", 60),
		sample(model.SampleBasalEnergy, "kJ", 60),
		sample(model.SampleBasalEnergy, "Cal", 60),
		sample(model.SampleBasalEnergy, "", 60),
		sample(model.SampleHeartRateRecovery, "bpm", 40),
		sample(model.SampleActiveEnergy, "kcal", 60),
	}}
	if err := validate(&req); err != nil {
		t.Fatalf("a basal_energy sample in another unit must not be refused: %v", err)
	}
	ig, _ := screen(&req, now)
	if ig.Samples != (model.IgnoredCounts{UnknownType: 3}) || len(req.Samples) != 3 {
		t.Fatalf("ignored %+v, kept %d samples, want 3 unknown_type and 3 kept", ig.Samples, len(req.Samples))
	}
	for _, s := range req.Samples {
		if s.Type == model.SampleBasalEnergy && s.Unit != "kcal" {
			t.Fatalf("a basal_energy sample in %q was kept", s.Unit)
		}
	}
}
