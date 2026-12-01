# Strain, TRIMP, zones, average-heart-rate fallback (documented formula)

Copied from the product documentation (ARCHITECTURE.md → Scoring, and the public science page), not from code.

> **Strain (0–21).** Heart-rate reserve `HRR = (HR − RHR) / (maxHR − RHR)` per sample,
> integrated over time (gaps > 5 min credit nothing — the watch was off). Intensity
> `i = max(0, HRR − 0.25) / 0.75` so sitting earns nothing; TRIMP per minute is
> Banister's `i · 0.64 · e^(1.92 i)`; score `21 · (1 − e^(−TRIMP/80))`. Calibration:
> sitting all day ≈ 0, an hour's brisk walk ≈ 2, a 60-min run at 75 % HRR ≈ 14, a
> two-hour race effort ≈ 20. Each workout gets its own strain over its window; if a
> workout has no HR samples the average HR × duration is used.

> **Strain detail.** Integration also yields minutes in five HRR zones (50–60, 60–70,
> 70–80, 80–90, ≥ 90 %).

Science page: "Gaps of more than 5 minutes between samples count nothing: the watch was off." HRR is clamped to 0..1.
The strain score is shown with one decimal (rounded half away from zero).

Banister's published TRIMP weighting, as the product docs quote it elsewhere: `0.64 · e^(1.92 · x)` for men,
`0.86 · e^(1.67 · x)` for women, where x is the heart-rate-reserve fraction.

## What to compute
For each vector compute what the documentation above says: `trimp` (2 decimals), `strain` (one decimal),
`zone_minutes` (five numbers, minutes in 50–60, 60–70, 70–80, 80–90, ≥ 90 % HRR) and `minutes` (usable heart-rate
minutes). Samples are given as `[minute_offset, bpm]`. Where a vector lists `variants`, compute each variant as
described. Where the documentation is ambiguous for a vector, say so, give each reading's result, and name the
reading you consider the documented one.
