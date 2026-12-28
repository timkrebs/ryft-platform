## D471 — Garmin overnight respiration: safe to process, still off (2026-12-28)

**Status: proposed.** The owner decides. This records what the code does with the switch off and what turning
it on would need. Turning it on (`CONNECT_GARMIN_SLEEP_RESPIRATION=on`) is a later PR.

**Purpose.** A Garmin sleep summary can carry an overnight respiration series (`timeOffsetSleepRespiration`).
RYFT would store it as `respiratory_rate` samples (breaths per minute, unit `breaths/min`), one instant point per
key, from the direct source `ryft-direct-garmin`, the way Apple Health respiratory rate is stored.

**What the code does now (PR `connect/garmin-signal-switches`).**
- The switch is ingest-only and needs `CONNECT_GARMIN_APPLY=on` (`internal/config/connect.go`). Absent, empty or
  any value but `on` is off, and today it is off.
- Off: the series is not read and nothing is stored or deleted. If the series is non-empty, ingest logs one
  `garmin sleep series shape` line per delivery on its first attempt (`series`, `points`, `spacing_s`,
  `unit_class`), without the request's fields and without a value, offset, id or date (D472 has the details).
- On: keys are canonical whole seconds since the UTC start, inside `[0, duration)`. The local offset is never
  added. A value must be a finite JSON number with 0 < v <= 100 (#498's parser bound). Fractions are kept. Any
  other key or value is dropped and counted.
- Budget: the series has its own bound, `connect.MaxSeriesRows` = 1440 (one point a minute over 24 hours). It
  is apart from the segments' `connect.MaxRows` = 600 and from the oxygen series. A larger series drops whole,
  never as a subset, and never displaces stages or oxygen. With 60 s points, nights of 8, 10 and 12 hours keep
  480, 600 and 720 points and every segment. The consumer's screen counts the same way.
- Replace: `connect.Records.Series` and `store.DirectRecord.Series` name the types the parser read. The store
  replaces and deletes stored points of those types only. With the switch on, a correction that omits the series
  deletes the old points (#498's behaviour). With it off, a redelivery or a correction keeps them.
- Inserts are pipelined (`pgx.Batch`), so a record of up to some 3500 rows does not cost a round trip per row
  under the apply lock. A record that large is not batched with others (`store.MaxBatchRows`).

**Unit evidence.** Nothing confirms the unit or the cadence yet. The owner's anonymized fixture
(`failed-sleep-1.json`) shows the shape: an object of 429 integer-keyed entries. Its keys were renumbered and its
values scrambled, so its spacing (1 s) and unit class (`other`) are artefacts, not evidence. Breaths per minute is
an assumption. Before activation, the shape lines from real deliveries should show a spacing and a `percent`-range
class (1 < v <= 100) consistent with breaths per minute. A cadence finer than 60 s would also matter: at 24 s, a
10-hour night is 1500 points, over the bound, and drops whole. If the lines show that, revisit the bound (a new
decision) before activation.

**Consent.** The route's floor is policy 2026-12-08 (`garminRoutes` in `cmd/ingest/garmin.go`). Its Section 4
names Garmin direct connections receiving only "your sleep (its stages and times) and overnight heart rate
variability". It also says further data from a provider needs a new version of the policy first. The text in force,
2026-12-17 (`PRIVACY_POLICY_VERSION`), has no Garmin section. It names respiratory rate only as an Apple Health
type. No app privacy text dated 2026-12-23 exists: that date belongs to the website privacy notice
(`website-privacy`) and to the daily and activity routes' floor (D452). **No privacy text names breathing from
Garmin.** Activation needs a new privacy version that names it, and that route-level floor for the series. Legal
texts are not edited here.

**Garmin permission.** `HEALTH_EXPORT` (`health` in `internal/connect/garmin/provisional.go`), the permission
that already covers the sleep kind (`Covers`). No new scope.

**Retention, withdrawal, deletion.** Stored points are direct samples like any other. They are kept like health
data from Apple Health until the connection ends or the account is deleted. A consent withdrawal stops processing
(the consumer's and the lock's consent check) and deletes held inbox rows. It deletes no stored sample (the
standing rule; D336's exceptions do not cover samples). Disconnecting, a deregistration notice and account
deletion run `deleteDirectData`, which deletes every direct sample of the provider, so erasure covers these
points. Turning the switch off deletes nothing.

**Score.** This series **changes scores.** `loadNight` (`internal/scoring/compute_steps.go`) reads
`respiratory_rate` from the night's chosen source into `n.resp`, and with a Garmin direct night that source is the
direct one. `n.resp` enters Recovery (`RecoveryInputs.RespRate` against `RespBase`, weight `wResp`). It enters the
respiration baseline of later days. It also enters `HasNight`, where a respiration reading alone counts as a night,
so a day can gain a recovery it did not have. It is shown as `resp_rate` and in the drivers. Activation needs a
model release from the head architect (a `ModelVersion`, a changelog entry, `SCORING.md`) and a planned rescore.
None is part of this PR.

**Why.** At about one point a minute, the shared 600-row budget of #498 would have dropped a 10-hour night's
breathing, and oxygen at 8 hours, or failed the record. A switch turned off would also have deleted stored values
on a redelivery. Both had to be safe before anyone turns the switch on.
