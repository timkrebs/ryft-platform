# Fitness tiles: VO₂ max, its 7-day change, heart-rate recovery — specification (copied from the documentation)

All windows are in the account's local calendar; they include the first local midnight and exclude the last. In the
vectors the zone is UTC and every reading has a `start` timestamp.

- **VO₂ max (`vo2max`)** is the latest reading in ml/kg/min from the start of day − 29 to the start of day + 1. The
  larger value wins when two readings share a start time. Without a reading, the tile is `null`. One decimal.
- **7-day change (`vo2max_delta_7d`)** is the shown value minus the value **shown for day − 7**: that day's own
  `vo2max` by the rule above (the latest reading from the start of day − 36 to the start of day − 6). Both values are
  rounded to one decimal as shown before subtracting. `null` when day − 7 had no value, `null` when day − 7 has no
  stored score (`week_ago_scored` false), and `null` unless the shown reading falls from the start of day − 6 to the
  start of day + 1.
- **Heart-rate recovery (`hrr_bpm`)** is the mean of the day's plausible `heart_rate_recovery` readings (start on the
  local day), rounded to one decimal in bpm. `null` without a usable reading.
- **Plausibility bounds**: a VO₂ max reading counts only from 10 to 100 ml/kg/min and a recovery reading only from 0 to
  120 bpm, both inclusive. A reading outside them is ignored as if it had not arrived.

Rounding: half away from zero.

## Task

For each vector print vo2max, vo2max_delta_7d and hrr_bpm.
