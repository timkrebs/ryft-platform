# Heart-zone minutes per day (documented formula)

Copied from SCORING.md → Heart-zone minutes per day. Not from code.

"Weekly minutes at a moderate or vigorous effort by the source's rule: a minute at 40–59 % of heart-rate reserve
counts 1, at ≥ 60 % counts 2."

- **The curve:** the same points Strain integrates (the local day's heart rate, sorted) with the same `rhr` and
  `maxHR`. Each interval runs from a point to the next, capped at 5 minutes, at the point's reserve
  `clamp((bpm − rhr)/(maxHR − rhr), 0, 1)`: weight 1 for `0.40 ≤ hrr < 0.60`, 2 for `hrr ≥ 0.60`. The day's last
  point credits nothing; `maxHR ≤ rhr` credits nothing.
- **Average-only workouts:** a visible workout with `avg_hr` and fewer than two of the day's samples in its window
  counts its duration clipped to the day at its average's weight; overlapping ones count the time once at the higher
  weight, and a curve interval whose point lies in such a workout's window is replaced by it. No samples and no
  average: 0.
- **Rounding:** the fractional minutes summed, rounded once, half away from zero.
- **`hr_minutes_awake`:** the same intervals, unweighted, whose point lies outside the day's main night
  `[sleep_start, sleep_end)` (all of them without a measured night).

## What to compute
Per vector `heart_zone_minutes` and `hr_minutes_awake`. Times are minutes after the local day's midnight; rhr 60,
maxHR 190 unless given.
