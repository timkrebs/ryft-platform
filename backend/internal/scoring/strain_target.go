package scoring

import "github.com/timkrebs/ryft/internal/model"

// StrainTarget uses today's recovery and the Fitness load as of yesterday (D331).
func StrainTarget(recovery int, source string, load *model.TrainingLoad) model.StrainTarget {
	target := model.StrainTarget{Recovery: recovery, RecoverySource: source}
	target.Reasons = []string{recoveryReason(recovery)}
	acute, chronic, ok := combinedLoad(load)
	state := loadForm(acute, chronic, ok)
	if ok {
		form := tenths(chronic - acute)
		target.Form, target.FormState = &form, &state
	}
	shift, reason := targetLoadShift(recovery, state, true)
	if reason != "" {
		target.Reasons = append(target.Reasons, reason)
	}
	r := targetRange(recovery, shift)
	target.Min, target.Max = r.Min, r.Max
	return target
}

const (
	recoveryHigh   = 67
	recoveryMedium = 34
	targetWidth    = 40
	targetLoadDown = -15
	targetLoadUp   = 10
)

func recoveryReason(recovery int) string {
	switch {
	case recovery >= recoveryHigh:
		return model.ReasonRecoveryHigh
	case recovery >= recoveryMedium:
		return model.ReasonRecoveryMedium
	default:
		return model.ReasonRecoveryLow
	}
}

func loadForm(acute, chronic int64, ok bool) string {
	switch {
	case !ok:
		return ""
	case acute > roundHalfUp(chronic*trainingLoadHighTenths, 10):
		return model.FormFatigued
	case acute < roundHalfUp(chronic*trainingLoadLowTenths, 10):
		return model.FormFresh
	default:
		return model.FormNeutral
	}
}

func targetLoadShift(recovery int, form string, allowRaise bool) (int, string) {
	switch {
	case form == model.FormFatigued:
		return targetLoadDown, model.ReasonLoadAboveUsual
	case allowRaise && form == model.FormFresh && recovery >= recoveryHigh:
		return targetLoadUp, model.ReasonLoadBelowUsual
	default:
		return 0, ""
	}
}

func targetRange(recovery, shift int) model.CoachRange {
	lower := targetWidth + recovery + shift
	return model.CoachRange{
		Min: tenths(int64(min(210, max(0, lower)))),
		Max: tenths(int64(min(210, max(0, lower+targetWidth)))),
	}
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
