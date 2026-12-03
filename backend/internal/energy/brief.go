package energy

// BriefFuelDay pairs a completed day with its rule-independent frozen energy reference.
type BriefFuelDay struct {
	Day
	// FrozenEnergy is ref(d) (SCORING → Inputs): the energy target of the rule-independent plan the reader picks
	// for d (the frozen plan, with D295's recovery_off and D332's protective variant where they count), never the
	// brief's own variants, so a loosened or paused day does not feed back into the balance (vector E16). 0 when d
	// has no frozen plan. The name is A2's; the value is ref.
	FrozenEnergy float64
}

// BriefFuelCounting reads the 14 completed dates, oldest first (D-14 to D-1): the days with a fasting day without a
// log as zero intake, and which of days3 (D-3, D-2, D-1) count: credible against the median of the 14, complete
// (intake_complete), and with a frozen plan.
func BriefFuelCounting(history [14]BriefFuelDay) (days [14]Day, counts [3]bool) {
	for i, entry := range history {
		day := entry.Day
		if day.Fasting && day.Intake == nil {
			zero := 0.
			day.Intake = &zero
		}
		days[i] = day
	}
	median := MedianLogged(days[:])
	for i := range counts {
		d := len(days) - 3 + i
		counts[i] = days[d].IntakeConfirmed && history[d].FrozenEnergy > 0 && CredibleIntake(days[d], median)
	}
	return days, counts
}

// BriefFuelGate reports whether two of the three most recent days count.
func BriefFuelGate(hasPlan bool, history [14]BriefFuelDay) bool {
	_, counts := BriefFuelCounting(history)
	return hasPlan && (counts[0] && counts[1] || counts[0] && counts[2] || counts[1] && counts[2])
}
