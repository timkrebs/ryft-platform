## D468 — Garmin: the observed structure, the HRV metric and one night per real night (2026-12-25)

**What (step 2, the decoder).** The Garmin `hrv` and `sleep` mapping reads the outer structure the owner observed
in production (outer keys and JSON types only), not the provisional names of D454:
HRV `lastNightAvg` (one RMSSD sample over the night), `lastNight5MinHigh` (a separate maximum, never a sample),
`hrvValues` (points); sleep `sleepLevelsMap` (intervals), `validation` (the night's state), the duration sums
(checked, never turned into stages), Garmin's own scores and the respiration/SpO2 objects (consumed, unused);
common `calendarDate`, `startTimeInSeconds`, `startTimeOffsetInSeconds`, `durationInSeconds`.

- Instants stay UTC; the local offset and the provider's wake day are carried (`connect.Records.Offset`, `.Day`),
  never added to an instant. `calendarDate` must lie within a day of the local date of the night's end.
- Integer seconds only; ranges, end after start, no overflow. Intervals sorted, duplicates collapsed, overlaps
  trimmed (an interval inside an earlier one is dropped, the earlier stage wins), gaps kept, awake kept, clipped to
  the night's window. Naps and unmeasurable time are never sleep.
- Only an allowlist of `validation` values finalises a night; any other value is provisional, never a refusal.
- A broken optional field or element is dropped and counted (`Records.Dropped`); broken core fields, identity and
  the size limits refuse (`failed / parse`). A sleep map that carried stage intervals of which none is usable
  refuses with `levels`, so a wrong inner-shape assumption fails loudly instead of being stored as in-bed time.
- Failures carry a bounded reason code (`connect.ParseError`, `connect.ParseReason`), logged with counts only.
- The inner shapes are assumptions A1–A6 (`Assumption (D468)` in `internal/connect/garmin`) until the owner's
  synthetic fixtures of the two failed rows (`cmd/garmin-shapes -failed`, PR #482) confirm or correct them.
- Hold mode is unchanged: a delivery is still stored `held` and changes no score.

**Why.** Real deliveries failed with `parse` because the adapter knew only provisional names; the decoder had to be
right before any Garmin value may reach scoring.

**Later steps** (separate PRs, score changes under the freeze, each with its own model version from the head
architect): apply instead of hold and the owner-run reset of exactly the two failed rows; the delivery state for the
app; HRV in recovery per metric (D257); one night per real night; late data.
