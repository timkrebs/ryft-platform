package scoring

// noNightKey is the details key a day without a night carries (dayDetails);
// the store reads it back as recovery_missing "no_night"
// (model.RecoveryMissingNoNight, D434).
const noNightKey = "no_night"

// HasNight reports whether a day has a night of data from the user's device,
// from what loadNight read for it. Any one of these is enough:
//   - a sleep segment of the day's night (SplitDay: a segment ending in the
//     day's sleep window, the one source picked for it) of any stage, awake
//     and in bed included (details.sleep_start is set exactly then);
//   - an overnight HRV (in overnightWindow: without a sleep record that is
//     the whole night window, 20:00 to 13:00, a known limit, D434);
//   - an overnight respiratory rate (likewise).
//
// A resting HR is none of them: a watch or a phone app writes a day's resting
// HR from the waking hours as well, some at local midnight for the whole day,
// so it cannot stand in for a night that was not recorded. Neither is an SpO2
// alone. A day without a night has no recovery and no readiness (recoveryOf),
// whatever resting HR it has; its strain and every other score are unchanged
// (D434, docs/SCORING.md → No night, no recovery).
func HasNight(sleep SleepTotals, hrv, resp *float64) bool {
	return !sleep.Start.IsZero() || positive(hrv) || positive(resp)
}

func positive(v *float64) bool { return v != nil && *v > 0 }
