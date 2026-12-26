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

### Step 3 — apply instead of hold (2026-12-26)

**What.** `CONNECT_GARMIN_APPLY` (ingest only; `on` applies, absent, empty, `off` and any other value are off, an
unknown value logs one warning) sends Garmin `sleep` and `hrv` through the normal direct apply path (`ApplyDirect`:
the apply lock, consent, link and permission checks in the transaction, an `ingested` event keyed
`inbox:<id>:<revision>`). `daily` and `activity` stay held. Turning it off again holds new deliveries and stops the
drain; what was applied stays.
- **Rank at the hook.** A sleep summary without `changeTimeInSeconds` takes version 1 (provisional) or 2 (final,
  `validation` in the allowlist). The inbox keeps a revision at least as high as the stored one, so a late
  provisional copy of a final night is `stale`, a final after a provisional or a second final (a revision) replaces.
- **Rank in the store.** A Garmin record replaces every earlier direct record of its kind whose rows overlap its span,
  whole records, so two copies of one night never sum even under another summary id. A provisional night over a
  stored final one writes nothing (`dropped / stale`, no day, no event).
- **Held rows.** While the switch is on, the tick drains held `sleep`/`hrv` rows (oldest first, a small batch per
  tick, unblocked accounts, not while connections is paused) through the same parse, screen and checks
  (`ApplyHeld`): `held → processed` or `dropped`, never back to `pending` (0120), no manual SQL. A held row that
  does not parse stays held until its 14-day purge.
- **The two failed rows.** `scripts/garmin_replay.sh` (`cmd/garmin-replay`), run by the owner: a read-only check, then
  one transaction that moves exactly the account's two `failed / parse` rows (one `hrv`, one `sleep`) back to
  `pending` at a new revision, or rolls back. Receipt time untouched, so no window is extended; the tick's
  republish sends their event.
- **Not yet.** The night HRV path reads SDNN only (`internal/scoring/compute_steps.go`): Garmin's RMSSD is stored and
  does not move recovery until step 4.

**Why.** The decoder works on real data (26 Dec, held, no parse failure); the owner asked to start step 3. A switch
keeps the score change under the owner's hand during the freeze; ranking closes review item 2 before anything is
applied.

**Later steps** (separate PRs, score changes under the freeze, each with its own model version from the head
architect): apply instead of hold and the owner-run reset of exactly the two failed rows; the delivery state for the
app; HRV in recovery per metric (D257); one night per real night; late data.
