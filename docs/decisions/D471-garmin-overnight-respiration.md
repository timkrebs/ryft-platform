## D471 — Garmin overnight respiration: safe to process, still off (2026-12-28)

**Status: proposed.** The owner decides. This records what the code does with the switch off and what turning
it on would need. Turning it on (`CONNECT_GARMIN_SLEEP_RESPIRATION=on`) is a later PR.

**Purpose.** A Garmin sleep summary can carry the breathing series: overnight respiration points keyed by
seconds. RYFT would store it as `respiratory_rate` samples (breaths per minute, unit `breaths/min`), one instant
point per key, from the direct source `ryft-direct-garmin`. This is how Apple Health respiratory rate is stored.

**What the code does now (PR `connect/garmin-signal-switches`).**
- The switch is ingest-only and needs `CONNECT_GARMIN_APPLY=on` (`internal/config/connect.go`). Absent, empty or
  any value but `on` is off. The deploy config adds it off.
- Off: the series is not read and nothing is stored or deleted. A non-empty series is described once per row
  revision by the shape line (D472; that line is itself proposed).
- On: keys are canonical whole seconds since the UTC start, inside `[0, duration)`. The local offset is never
  added. A value must be a finite JSON number with 0 < v <= 100 (#498's parser bound). Fractions are kept. Any
  other key or value is dropped and counted.
- Budget: the series has its own bound, `connect.MaxSeriesRows` = 1440 (one point a minute over 24 hours). It
  is apart from the segments' `connect.MaxRows` = 600 and from the oxygen series. A larger series drops whole,
  never as a subset, and never displaces stages or oxygen. With 60 s points, nights of 8, 10 and 12 hours keep
  480, 600 and 720 points and every segment. The consumer's screen counts the same way.
- Replace: `connect.Records.Series` and `store.DirectRecord.Series` name the series the parser read. The store
  replaces and deletes stored points of those types only. With the switch on, a correction that omits the series
  deletes the old points (#498's behaviour). With it off, a redelivery or a correction keeps them. A correction
  under another record id moves the kept points to its own record id in the same transaction. So after the
  switch goes on again, the next correction finds and replaces them, whatever its span.
- Inserts are pipelined (`pgx.Batch`). One record holds at most 600 + 2 × 1440 = 3480 rows. A record above
  `store.MaxBatchRows` (1500) is stored without other records.

**Unit evidence.** Nothing confirms the unit or the cadence yet. The owner's anonymized night shows only the
structure: an object of integer-keyed entries. Its keys were renumbered and its values scrambled, so the spacing
and unit class computed from it are artefacts, not evidence. Breaths per minute is an assumption. Before
activation, the shape lines (if the owner keeps them, D472) or an owner-made anonymized example should show a
spacing and a `percent`-range class (1 < v <= 100) consistent with breaths per minute. The cadence matters as
well: spacing × hours of the longest nights must stay under 1440. At 24 s, a 10-hour night is 1500 points and
drops whole. If the evidence shows that, revisit the bound in a new decision before activation.

**Consent.** The route's floor is policy 2026-12-08 (`garminRoutes` in `cmd/ingest/garmin.go`).
- 2026-12-08: its Garmin section names only sleep stages and times and overnight heart rate variability. It says
  further data from a provider needs a new version of the policy first.
- 2026-12-17 (in force, `PRIVACY_POLICY_VERSION`): no Garmin section. It names respiratory rate only as an Apple
  Health type.
- 2026-12-23: the draft in PR #462 (branch `legal/privacy-garmin`, not merged). It names Garmin sleep stages,
  overnight HRV, daily summaries and activities. It does not name breathing.

**No privacy text names breathing from Garmin.** Activation needs a later privacy version that names it, and a
route-level floor for the series at that version. Legal texts are not edited here.

**Garmin permission.** The health permission that already covers the sleep kind (`Covers` in
`internal/connect/garmin`). No new scope.

**Retention, withdrawal, deletion.** Stored points are direct samples like any other. They are kept like health
data from Apple Health until the connection ends or the account is deleted.
- A consent withdrawal stops processing (the consumer's and the lock's consent check) and deletes held inbox
  rows. Under the text in force it deletes no stored sample (D336's exceptions do not cover samples). The
  2026-12-23 draft would change that.
- Disconnecting, a deregistration notice and account deletion run `deleteDirectData`, which deletes every direct
  sample of the provider. Erasure covers these points.
- Turning the switch off deletes nothing.

**Score.** This series **changes scores.** `loadNight` (`internal/scoring/compute_steps.go`) reads
`respiratory_rate` from the night's chosen source into `n.resp`. For a Garmin direct night, that source is the
direct one.
- `n.resp` enters Recovery: `RecoveryInputs.RespRate` against `RespBase`, weight `wResp`.
- It enters the respiration baseline of later days.
- It enters `HasNight`, where a respiration reading alone counts as a night, so a day can gain a recovery it did
  not have.
- It is shown as `resp_rate` and in the drivers.

Activation needs a model release: a `ModelVersion` (the number comes from the head architect), a changelog
entry, `SCORING.md` and a planned rescore. None is part of this PR.

**Why.** At about one point a minute, the shared 600-row budget of #498 would have dropped a 10-hour night's
breathing, and oxygen at 8 hours, or failed the record. A switch turned off would also have deleted stored values
on a redelivery. Both had to be safe before anyone turns the switch on.
