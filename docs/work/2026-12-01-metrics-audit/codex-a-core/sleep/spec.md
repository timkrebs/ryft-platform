# Sleep: totals, need, debt, performance, quality, efficiency, stages, consistency, naps, planner (documented)

Copied from ARCHITECTURE.md → Scoring, SCORING.md → Sleep, API.md (DailyScore, SleepSummary) and the public science
page. Not from code. Rounding is half away from zero unless stated.

**Need.** "`need = base + min(60, 3 · yesterday's strain) + min(60, 0.3 · debt) − yesterday's naps (≤ 90)`, each term
stored, where debt is the shortfall over the last 7 nights with 0.7/day decay." SCORING: "strain: `min(60, 3 ·
yesterday's strain)`, rounded; debt: `min(60, 0.3 · debt)`, rounded; debt as before (7 nights, 0.7/day decay); nap
credit: yesterday's naps, at most 90. Each top-up is rounded on its own." Science page: "Debt is the shortfall over the
last 7 nights, each night counting 0.7 times the one after it." API: `sleep_debt_min` is the "Decayed shortfall of the 7
nights before last night" (whole minutes).

**Performance.** "`performance = actual / need`, capped at 100" (a whole percentage). "If a source records only
`inbed` (old firmware), 90 % of it counts as asleep."

**Efficiency, stages.** "efficiency = asleep / in bed" (whole percentage); "stage percentages (deep/light/rem sum to
exactly 100 by largest remainder, awake is a share of time in bed)". `in_bed_min`: "Recorded time in bed; without an
`inbed` record, the span start→end; never less than asleep + awake."

**Quality.** "`quality = round(0.6 · performance + 0.2 · efficiency + 0.2 · restorative)`. Restorative is
`min(100, (deep + REM) / asleep / 0.40 · 100)`; without stages it equals performance." Labels: good ≥ 80, fair ≥ 60,
poor below.

**Consistency.** "`100 − 0.5 · (σ bedtime + σ wake time)`, minutes, population standard deviation on a noon-to-noon
axis (23:30 and 00:30 are an hour apart), clamped to 0–100, over the 7 nights ending on D (D's own included) with at
least 5 having data; else null." Pins in the docs: "± 15 min around the same times → 85, ± 45 min → 55".

**Naps.** "Pauses under 30 min join one nap; a nap counts from 20 min asleep; the day's total is capped at 90 min."

**Planner.** "time in bed = need ÷ efficiency, with efficiency the mean of the last 7 nights, 90 without any and never
below 85; bedtimes `wake − share · in bed` for 100, 85 and 70 %." Times are to the whole minute.

## What to compute
Per vector, the fields it asks for. Say where the documentation leaves a vector undetermined, and give each reading.
