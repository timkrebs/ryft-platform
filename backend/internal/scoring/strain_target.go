package scoring

import "github.com/timkrebs/ryft/internal/model"

// StrainTarget uses today's recovery and the Fitness load as of yesterday (D331).
func StrainTarget(recovery int, source string, load *model.TrainingLoad) model.StrainTarget {
	target := model.StrainTarget{Recovery: recovery, RecoverySource: source}
	reason := model.ReasonRecoveryLow
	switch {
	case recovery >= 67:
		reason = model.ReasonRecoveryHigh
	case recovery >= 34:
		reason = model.ReasonRecoveryMedium
	}
	target.Reasons = []string{reason}
	shift := 0
	if acute, chronic, ok := combinedLoad(load); ok {
		form := float64(chronic-acute) / 10
		state := model.FormNeutral
		switch {
		case acute > roundHalfUp(chronic*trainingLoadHighTenths, 10):
			state = model.FormFatigued
			shift = -15
			target.Reasons = append(target.Reasons, model.ReasonLoadAboveUsual)
		case acute < roundHalfUp(chronic*trainingLoadLowTenths, 10):
			state = model.FormFresh
			if recovery >= 67 {
				shift = 10
				target.Reasons = append(target.Reasons, model.ReasonLoadBelowUsual)
			}
		}
		target.Form, target.FormState = &form, &state
	}
	target.Min = float64(min(210, max(0, 40+recovery+shift))) / 10
	target.Max = float64(min(210, max(0, 80+recovery+shift))) / 10
	return target
}

// combinedLoad adds the served tenths from the parts with enough data for a state.
func combinedLoad(load *model.TrainingLoad) (acute, chronic int64, ok bool) {
	if load == nil {
		return 0, 0, false
	}
	for _, part := range []model.LoadPart{load.Cardio, load.Muscular} {
		if part.State == nil {
			continue
		}
		acute += roundHalfUp(loadMicro(part.Acute7D), trainingLoadMicroPerTenth)
		chronic += roundHalfUp(loadMicro(part.Chronic28DWeekly), trainingLoadMicroPerTenth)
		ok = true
	}
	return acute, chronic, ok
}
