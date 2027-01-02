## D472 — Garmin overnight oxygen: confirm units before release (2026-12-28)

**Status: proposed.** The owner decides separately from D471. Turning the series on
(`CONNECT_GARMIN_SLEEP_OXYGEN=on`) is a later PR.

**Purpose.** A Garmin sleep summary can carry the oxygen series: overnight oxygen saturation points keyed by
seconds. RYFT would store it as `spo2` samples (unit `%`), one instant point per key, from `ryft-direct-garmin`.

**What the code does now.** These parts are as in D471 and apply to oxygen separately:
- the switch, off by default and in the deploy config;
- the key and value rules;
- the budget: `connect.MaxSeriesRows` = 1440 of its own, apart from segments and from the breathing series;
- the replace rule: only a series that was read is replaced or deleted, and the points kept while off move to
  the correcting record;
- the pipelined inserts.

Oxygen never drops because respiration is large, and the reverse holds too.

**No percent factor is assumed.** The unit is unknown: the owner's anonymized night has an empty oxygen series.
The parser keeps #498's 0 < v <= 100 rule and does not rescale.
- If any otherwise valid point is in (0,1], reject the entire series, including mixed units.
  A rejected series never clears existing points. A valid correction that omits it can clear them.
- No series logging or unit classification while off. Even a bucketed line links to a delivery by time
  and would require reading measurements before the owner can establish consent.
- Require an authorized non-empty example and confirmation of percentage units, offset origin, cadence
  and missing markers before release. See the checklist in OPERATIONS. Leave oxygen off independently
  if evidence is missing, including when respiration has been approved.

**Consent.** As in D471, no privacy text names oxygen from Garmin.
- 2026-12-08 (the sleep route's floor): names only sleep stages and times and overnight HRV from Garmin, and says
  further data needs a new version first.
- 2026-12-17 (in force): no Garmin section. It names blood oxygen only as an Apple Health type.
- 2026-12-23: the draft of PR #462 (not merged). It names Garmin sleep stages, HRV, daily summaries and activities,
  not oxygen.

Activation needs a later privacy version that names oxygen, an exact match in oxygenPolicies, preview off and current consent. The list is empty.

**Garmin permission.** The health permission, as for sleep. No new scope.

**Retention, withdrawal, deletion.** As in D471:
- Stored points are direct samples.
- Disconnecting, deregistration and account deletion erase them (`deleteDirectData`).
- A withdrawal stops processing and deletes held rows. Under the text in force it deletes no stored sample.
- The switch turned off deletes nothing.

**Score.** This series is **display only.** `loadNight` reads `spo2` into `n.spo2`.
- It goes to the day summary (`daily_scores.spo2`, `DailyScore.SpO2`).
- It is copied into the insights input, where no rule reads it.
- It is not in `RecoveryInputs`, in any baseline or in `HasNight`, which says an SpO2 alone is no night.

Turning it on moves no score, but it changes what the user reads (the day's SpO2). That needs the privacy version
and the owner's decision, not a model release.

**Why.** A fraction stored as a percentage would show nonsense, and a guessed factor would hide a wrong
assumption. Confirm the format first.
