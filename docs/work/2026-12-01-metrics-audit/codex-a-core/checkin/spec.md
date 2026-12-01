# Check-in recovery (documented formula)

Copied from SCORING.md → Check-in recovery. Not from code. Every constant is a RYFT heuristic.

| Part | Formula |
| --- | --- |
| `wellness_absolute` | `(0.65·quality + 0.35·freshness − 1) / 9 · 100` (1/1 → 0, 10/10 → 100); quality and freshness are 1–10 |
| `wellness_personal` | from ≥ 5 check-ins in the 14 days before (not the day): `z = (absolute − mean) / max(SD, 6)`, `personal = clamp(50 + 25·z, 0, 100)`; the sample SD of the unrounded prior absolutes |
| `wellness` | `0.7·absolute + 0.3·personal`; `= absolute` without the personal part |
| `duration` | `L` = 450 min, or `User.sleep_base_min` clamped to 360–600 while `sleep_base_source` is `learned` or `manual`. 100 from `L` to `L + 120`; below `L` linear to 40 at 300 min, 40 below; above `L + 120` −10 per hour, floor 75. `sleep_duration_min` = `wake − bed` in whole minutes (truncated) |
| `regularity` | today's sleep midpoint on the local clock against the circular mean of the newest ≤ 7 prior nights, ≥ 3 of them: 100 within 30 min, 50 from 120 min, linear between; `null` with fewer or without a mean direction |
| `n2r` | yesterday's Nutrition-to-Recovery score as is; `null` without one |
| `recovery_score` | `0.50·wellness + 0.30·duration + 0.10·regularity + 0.10·n2r` over the parts present (a `null` part leaves out its weight; the others are scaled up), unrounded parts, rounded, clamped 0–100 |
| `acute_drop` | `z ≤ −1.5`, or quality ≤ 4 and freshness ≤ 4. Reason `checkin_below_usual` when `z ≤ −1.5` (also when both hold), else `checkin_low_quality_and_freshness` |
| `soreness` | zero weight |

Components are reported rounded (half away from zero); the score uses them unrounded.

## What to compute
Per vector: `wellness_absolute`, `wellness_personal` (or null), `wellness`, `duration`, `regularity` (or null),
`recovery_score`, `acute_drop` and its reason, with the working.
