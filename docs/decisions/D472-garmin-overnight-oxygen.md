## D472 — Garmin overnight oxygen: no assumed unit, shape evidence first (2026-12-28)

**Status: proposed.** The owner decides. Turning the series on (`CONNECT_GARMIN_SLEEP_OXYGEN=on`) is a later PR.

**Purpose.** A Garmin sleep summary can carry an overnight oxygen saturation series (`timeOffsetSleepSpo2`).
RYFT would store it as `spo2` samples (unit `%`), one instant point per key, from `ryft-direct-garmin`.

**What the code does now.** The switch, key and value rules, the budget (`connect.MaxSeriesRows` = 1440, its own,
apart from segments and respiration), the replace rule (`Records.Series`: only a series that was read is replaced
or deleted, so a switch turned off never deletes) and the pipelined inserts are as in D471. They apply to oxygen
separately. Oxygen never drops because respiration is large, and the reverse holds too.

**No percent factor is assumed.** The unit is unknown: the owner's anonymized night has an empty oxygen map. The
parser keeps #498's 0 < v <= 100 rule and does not rescale. A series whose every valid value lies in (0,1] reads
as a fraction. It is refused whole and counted as dropped, so a fraction is never stored as a percentage. A series
with values on both sides of 1 is kept under the 0 < v <= 100 rule. That case is open until the shape is known; if
the evidence shows such series, decide it before activation.

**The shape path.** While the switch is off, ingest logs, on a delivery's first attempt, one line per non-empty
unread series. It covers respiration too. Example with synthetic numbers:

```
{"time":"…","level":"INFO","msg":"garmin sleep series shape","service":"ingest","series":"spo2","points":480,"spacing_s":60,"unit_class":"percent"}
```

- `points` is the series' entry count, valid or not.
- `spacing_s` is the median gap between the sorted valid offsets, in whole seconds (the lower middle gap for an
  even count; 0 under two offsets).
- `unit_class` is `fraction` (every value a number in (0,1]), `percent` (every value in (1,100]) or `other`.
- The line has no value, offset, date, account, record or inbox id, and no request field: it is logged with
  `logx.WithoutFields`. A test pins its exact keys.
- It is computed by a pure function in `internal/connect/garmin` (`seriesShape`, returned on
  `connect.Records.Shapes`).

If no delivery carries the series, the fallback is the owner's anonymized example through `cmd/garmin-shapes`,
values replaced, structure kept. Decide the unit only from one of these two.

**Consent.** As in D471: the 2026-12-08 text (the sleep route's floor) names only sleep stages and times and
overnight HRV from Garmin, and says further data needs a new version first. The 2026-12-17 text in force has no
Garmin section. It names blood oxygen only as an Apple Health type. No app privacy text dated 2026-12-23 exists.
**No privacy text names oxygen from Garmin**, so activation needs a new privacy version that does.

**Garmin permission.** `HEALTH_EXPORT`, as for sleep. No new scope.

**Retention, withdrawal, deletion.** As in D471. Stored points are direct samples. Disconnecting, deregistration
and account deletion erase them (`deleteDirectData`). A withdrawal stops processing and deletes held rows but no
stored sample. The switch turned off deletes nothing.

**Score.** This series is **display only.** `loadNight` reads `spo2` into `n.spo2`. It goes to the day summary
(`daily_scores.spo2`, `DailyScore.SpO2`) and is copied into the insights input, where no rule reads it. It is not
in `RecoveryInputs`, any baseline or `HasNight`, which says an SpO2 alone is no night. Turning it on moves no
score. It does change what the user reads (the day's SpO2). That needs the privacy version and the owner's
decision, not a model release.

**Why.** A fraction stored as a percentage would show nonsense, and a guessed factor would hide a wrong
assumption. Measuring the shape while off costs nothing and stores no value.
