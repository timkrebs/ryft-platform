# Baselines, recovery, readiness, its penalty and the state word (documented formula)

Copied from ARCHITECTURE.md → Scoring, SCORING.md → Calibrating, and the public science page. Not from code.

**Baselines.** "Each overnight signal is compared to the last 30 scored days before it. HRV is compared in log space
(it is log-normally distributed). With fewer than 7 days the row is flagged `calibrating` and a population SD is used
instead of yours." Population spreads: "0.18 in ln HRV, 3.5 bpm, 1.0 breath/min". `calibrating = baseline_days < 7`
where `baseline_days = min(H, R)`, H = days in the window with an HRV, R = days with a resting HR. The HRV baseline
shown is "the geometric mean", one decimal. Science page: "z = (x − mean_30) / σ_30 … For resting heart rate and
respiratory rate, higher is worse, so their z-score is flipped."

**Recovery (1–100).** "Sub-scores map a z-score through `100 / (1 + e^(-1.2 z))` (z=0 → 50, +1 → 77, −1 → 23).
Weights: HRV 0.45, resting HR 0.25 (lower is better), sleep performance 0.25, respiratory rate 0.05 (higher is worse).
Missing signals drop out and the weights renormalise. Bands: ≥67 green, 34–66 yellow, <34 red." Science page: "Last
night's sleep performance (0–100) enters as it is. Recovery is the weighted mean of the sub-scores that exist, rounded
and kept between 1 and 100." API: `recovery` is `null` when there is no signal at all.

**Readiness (1–100) and state.** "`round(0.6 · recovery + 0.4 · sleep performance)`, minus an overreach penalty when
yesterday's strain was above 14 on a recovery below 50 — 0 points at strain 14 ramping linearly to 10 at strain 21.
Without a night of sleep, readiness is recovery alone; without recovery it is `null`. `state` is the word under the
greeting: `balanced` ≥ 67, `strained` 34–66, `depleted` < 34, `calibrating` while fewer than 7 nights of baseline
exist or there is no readiness." Science page: `P = round(10 · (strain_yesterday − 14) / 7)`. Readiness is clamped
to 1–100. Rounding is half away from zero.

## What to compute
Per vector: the baseline mean/SD used for each signal, each z and sub-score (2 decimals), `recovery`, `readiness`,
`penalty`, `state`, and where asked the displayed HRV baseline. Use the sample SD (n − 1) for a personal baseline.
Say where the documentation leaves a vector undetermined.
