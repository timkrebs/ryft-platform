## D434 — No recovery without a night; a carried resting HR stays out of the baseline (2026-12-15)

**Decision (product, head architect).** RYFT scores Recovery from the night. A day without a night of data from the
user's device has no Recovery and no Readiness (`null`), whatever resting HR it has, and the user reads why. A daytime
resting HR does not stand in for the night. Model 2026.12.4.

**What counts as a night** (`scoring.HasNight`, pure, from what the scorer already reads): a sleep segment of the
day's night (staged, asleep or in bed only), an overnight HRV, or an overnight respiratory rate. Any one is enough.
A resting HR or an SpO2 alone is not. A night with sleep but no HRV scores as before (D294).

**The field.** `DailyScore.recovery_missing`, an optional string, closed enum in v1 with one value, `no_night`.
`docs/API.md` keeps `calibrating_reason` closed, so the reason is a new field, not a fourth reason: calibrating says
how good the baselines are, `recovery_missing` says why there is no score at all, and the two can hold together.
It is absent (not `null`, not `false`) unless it applies, like `sleep_estimated`, so an older app sees nothing new
and shows its no-score state. Scoring stores `details.no_night: true`; the store serves the field from it only on a
row whose `recovery` is `null`, so a row an older image wrote again after a rollback never pairs a recovery with a
reason for its absence. No migration: the key lives in `details`, as `rhr_carried` and `sleep_in_bed_only` do.

**Carried resting HR.** A day without its own resting HR keeps showing the day before's (`details.rhr_carried`), but
that value no longer counts in the next days' resting-HR baseline (mean, SD, `baseline_rhr_days`) nor in the
calibration window `W` (`store.History.HasData`). It was the same reading counted twice. `rhr_carried` becomes a
history input, so a day turning from carried to measured with the same value rescores the days after it, and
`store.BehindHistoryDays` counts resting-HR nights the same way, so the 15-minute pass does not chase carried days.

**Not changed, on purpose.** A day's own resting HR still enters the baseline even on a day without a night: the
brief scoped the baseline change to carried values, and leaving every no-night day out would move the baselines of
users who wear a watch by day only. Revisit if the rescore shows daytime values skewing baselines.

**Rollout.** Bump to 2026.12.4 with its changelog entry; after the deploy the one-off 455-day rescore job
(OPERATIONS.md → Rescoring → Every account on GCP). A rollback to 2026.12.3 rescoring a day writes it without the
key, so the field disappears with the recovery coming back; nothing else to undo.
