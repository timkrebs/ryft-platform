## D472 — Garmin overnight oxygen: no assumed unit, shape evidence first (2026-12-28)

**Status: proposed.** The owner decides, including whether to keep the shape line. Turning the series on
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
- A series whose every valid value lies in (0,1] reads as a fraction. It is refused whole and counted as dropped,
  so a fraction is never stored as a percentage.
- A series with values on both sides of 1 is kept under the 0 < v <= 100 rule. That case is open until the shape
  is known. If the evidence shows such series, decide it before activation.

**The shape line (proposed).** While a switch is off, ingest writes one line per non-empty unread series. It covers
the breathing series too. The line is written once per row revision, with the transaction that holds or stores
the row: the consumer's own row, or a row stored in its batch. A retry, a redelivered event and a held row's
later drain write none. Example with synthetic numbers:

```
{"time":"…","level":"INFO","msg":"garmin sleep series shape","service":"ingest","series":"spo2","points_bucket":"100-499","spacing_s":60,"unit_class":"percent"}
```

- `points_bucket`: the series' entry count, valid or not, as one of `<100`, `100-499`, `500-999`, `1000-1440` or
  `>1440`. Never the exact count.
- `spacing_s`: the median gap between the sorted valid offsets, in whole seconds (the lower middle gap for an
  even count; 0 under two offsets).
- `unit_class`: `fraction` (every value a number in (0,1]), `percent` (every value in (1,100]) or `other`.
- It holds no value, offset, date, account, record or inbox id, and no request field: it is logged with
  `logx.WithoutFields`. A test pins its exact keys.
- It is computed by a pure function in `internal/connect/garmin` (`seriesShape`, on `connect.Records.Shapes`).

**What the line costs.** It reads values of a series the user has not consented to: the unit class is derived
from them, though no value is kept. It is also pseudonymous rather than anonymous: its time sits next to the
delivery's other ingest lines, which carry the request and the account. The owner decides whether to keep it.
The alternative is to merge without the line and decide the unit from an owner-made anonymized example through
`cmd/garmin-shapes` (structure kept, values replaced). Decide the unit only from one of these two.

**What it decides.** For the activation PR:
- spacing × the hours of the longest nights must stay under 1440, or the bound is revisited first;
- `unit_class` must read `percent` before oxygen goes on. Lines reading `fraction` or `other` mean the unit
  question is open.

**Consent.** As in D471, no privacy text names oxygen from Garmin.
- 2026-12-08 (the sleep route's floor): names only sleep stages and times and overnight HRV from Garmin, and says
  further data needs a new version first.
- 2026-12-17 (in force): no Garmin section. It names blood oxygen only as an Apple Health type.
- 2026-12-23: the draft of PR #462 (not merged). It names Garmin sleep stages, HRV, daily summaries and activities,
  not oxygen.

Activation needs a later privacy version that names oxygen.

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
assumption. Evidence of the shape comes first, through the line or the owner's example.
