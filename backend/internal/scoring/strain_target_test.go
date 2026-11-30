package scoring

import (
	"slices"
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

func targetLoadPart(acute, chronic float64) model.LoadPart {
	state := model.LoadStateOptimal
	return model.LoadPart{Acute7D: acute, Chronic28DWeekly: chronic, State: &state}
}

func TestStrainTargetRanges(t *testing.T) {
	high := []string{"recovery_high"}
	medium := []string{"recovery_medium"}
	highDown := []string{"recovery_high", "load_above_usual"}
	highUp := []string{"recovery_high", "load_below_usual"}
	lowDown := []string{"recovery_low", "load_above_usual"}
	loads := map[string]*model.TrainingLoad{
		"neutral":  {Cardio: targetLoadPart(600, 600)},
		"fatigued": {Cardio: targetLoadPart(810, 600)},
		"fresh":    {Cardio: targetLoadPart(479.9, 600)},
	}
	for _, test := range []struct {
		recovery int
		state    string
		min, max float64
		reasons  []string
	}{
		{72, "", 11.2, 15.2, high},
		{72, "neutral", 11.2, 15.2, high},
		{72, "fatigued", 9.7, 13.7, highDown},
		{72, "fresh", 12.2, 16.2, highUp},
		{67, "fresh", 11.7, 15.7, highUp},
		{66, "fresh", 10.6, 14.6, medium},
		{50, "neutral", 9.0, 13.0, medium},
		{33, "fatigued", 5.8, 9.8, lowDown},
		{100, "fresh", 15.0, 19.0, highUp},
		{1, "fatigued", 2.6, 6.6, lowDown},
		{0, "fatigued", 2.5, 6.5, lowDown},
	} {
		source := model.RecoverySourceWearable
		if test.recovery == 0 {
			source = model.RecoverySourceCheckin
		}
		got := StrainTarget(test.recovery, source, loads[test.state])
		if got.Min != test.min || got.Max != test.max || got.Recovery != test.recovery ||
			got.RecoverySource != source || !slices.Equal(got.Reasons, test.reasons) {
			t.Errorf("recovery %d, %q: %+v, want %.1f–%.1f and %v", test.recovery, test.state, got, test.min, test.max, test.reasons)
		}
		if (test.state == "" && got.FormState != nil) || (test.state != "" && (got.FormState == nil || *got.FormState != test.state)) {
			t.Errorf("recovery %d: want form_state %q, got %v", test.recovery, test.state, got.FormState)
		}
	}
	for recovery := 0; recovery <= 100; recovery++ {
		for _, load := range loads {
			got := StrainTarget(recovery, model.RecoverySourceCheckin, load)
			if got.Min <= 0 || got.Max >= 21 || loadMicro(got.Max)-loadMicro(got.Min) != loadMicro(4) {
				t.Errorf("clamp bound at recovery %d: %v", recovery, got)
			}
		}
	}
}

func TestStrainTargetForm(t *testing.T) {
	empty := targetLoadPart(0, 0)
	part := targetLoadPart
	for _, test := range []struct {
		name           string
		cardio, muscle model.LoadPart
		form           float64
		state          string
	}{
		{"fatigued", part(810, 600), empty, -210, "fatigued"},
		{"upper edge", part(780, 600), empty, -180, "neutral"},
		{"lower edge", part(480, 600), empty, 120, "neutral"},
		{"below lower edge", part(479.9, 600), empty, 120.1, "fresh"},
		{"combined neutral", part(612, 540), part(118, 150), -40, "neutral"},
		{"rounded upper edge", part(13.3, 10.2), empty, -3.1, "neutral"},
		{"above rounded upper edge", part(13.4, 10.2), empty, -3.2, "fatigued"},
		{"below rounded lower edge", part(8.1, 10.2), empty, 2.1, "fresh"},
		{"zero load", empty, empty, 0, "neutral"},
		{"zero chronic", part(12.5, 0), empty, -12.5, "fatigued"},
		{"cardio only", part(760, 600), model.LoadPart{Acute7D: 120, Chronic28DWeekly: 30}, -160, "neutral"},
		{"muscular only", model.LoadPart{Acute7D: 400, Chronic28DWeekly: 100}, part(150, 140), -10, "neutral"},
		{"neither", model.LoadPart{Acute7D: 200}, model.LoadPart{Acute7D: 100}, 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := StrainTarget(72, model.RecoverySourceWearable, &model.TrainingLoad{Cardio: test.cardio, Muscular: test.muscle})
			if test.state == "" {
				if got.Form != nil || got.FormState != nil {
					t.Fatalf("want null form and form_state: %+v", got)
				}
			} else if got.Form == nil || got.FormState == nil || *got.Form != test.form || *got.FormState != test.state {
				t.Fatalf("want form %.1f and form_state %q: %+v", test.form, test.state, got)
			}
		})
	}
}
