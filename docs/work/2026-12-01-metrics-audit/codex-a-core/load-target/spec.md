# Training load (Fitness), the rated workout, Foster's session load, the strain target (documented)

Copied from SCORING.md → Session RPE, Training load (Fitness), Strain target. Not from code.

**Foster's session load:** `session_rpe_load` = round(round(minutes) × RPE) in arbitrary units (RPE 1–10 in halves).

**Rated workout (Fitness):** "`RatedWorkoutTRIMP(minutes, rpe)` uses the workout's elapsed minutes, including
fractions. Set `i = max(0, rpe / 10 − 0.25) / 0.75`, then compute `minutes × i × 0.64 × exp(1.92 × i)`. Invalid
ratings (outside 1–10) and non-positive durations contribute zero."

**Rated workout (coaching load):** "Banister's TRIMP with `r = RPE / 10` in place of the heart-rate-reserve
fraction, `minutes × r × a × e^(b·r)`, with the heart-rate path's constants for the sex (0.64/1.92 male, 0.86/1.67
female; 0.75/1.795 otherwise)."

**Training load.** "For each part, acute load sums the last 7 local calendar dates. Chronic load sums the last 28 and
divides by 4 for weekly units. Both windows include the selected date. Below 21 data days in the 28-day window,
`state`, `ratio` and the band edges are null. The band is 0.8–1.3 times weekly chronic load. Round acute and weekly
chronic to one decimal before deriving the band, ratio and state. Round the two band edges to one decimal and the
ratio of rounded acute to rounded chronic to two. State is `below`, `optimal` or `above` by comparing rounded acute
with the rounded edges. Equality at either edge is `optimal`. With enough data and rounded chronic of zero, the band
is 0–0, the ratio is null, and state is `optimal` at zero acute load and `above` at positive acute load. The
arithmetic is decimal, not binary: every rounding rounds half up."

**Strain target** for day D, from D's recovery and the training load of D − 1. "In tenths of a strain point, exact
integers: `min = 40 + recovery`, `max = 80 + recovery`. `recovery_high` ≥ 67, `recovery_medium` 34–66,
`recovery_low` < 34. Form: adding in tenths the parts whose `state` is not null: `acute` = their `acute_7d`,
`chronic` = their `chronic_28d_weekly`. `form = chronic − acute`. `null` when neither part has a state.
`form_state`: with `chronic` 0, `neutral` at `acute` 0, else `fatigued`; otherwise edges `round1(0.8 · chronic)` and
`round1(1.3 · chronic)` with integer half-up rounding: `fatigued` above the upper edge, `fresh` below the lower edge,
`neutral` on or between them. Shift: `fatigued` −15 tenths; `fresh` +10 tenths only with `recovery_high`; otherwise
0. Then both ends are clamped to 0–210 tenths. `reasons`: the recovery reason, then `load_above_usual` (fatigued) or
`load_below_usual` (fresh and shifted)."

## What to compute
Per vector the fields it asks for, with the working.
