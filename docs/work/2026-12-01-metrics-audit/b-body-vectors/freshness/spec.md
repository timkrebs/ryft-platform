# Muscle freshness — specification (copied from the documentation)

A working set has a completion time strictly before `t`, belongs to a completed session, and is outside the warm-up.
Reps, weight and intensity are outside this calculation. A unilateral set counts once. Each primary muscle gets weight
`w = 1` and each secondary muscle gets `w = 0.5`. A muscle in both lists gets the primary weight once. A set of a
`cardio` exercise weighs `× 0.3`. It still counts in `sets_7d`.

```text
F_m(t) = Σ w × exp(−(t − completed_at) / τ_m), for t − 14 × 24 h < completed_at < t
τ_m = 24 h + 24 h × muscleMass[m]
K = 10 / ln(2.5) ≈ 10.9136
freshness = clamp(round(100 × exp(−F_m / K)), 0, 100)
```

Muscle mass, relative to the quads:

| quads, glutes | hamstrings | chest, lats | lower_back, upper_back | adductors, traps | front_delts, triceps | side_delts, biceps, calves, abs | rear_delts, obliques | forearms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1.0 | 0.8 | 0.7 | 0.6 | 0.4 | 0.35 | 0.3 | 0.25 | 0.2 |

Rounding is half away from zero. The rounded score determines `state`: 80–100 is `fresh`, 50–79 is `recovering`, and
0–49 is `fatigued`. `sets_7d` counts each working set that loads the muscle once, including secondary load, over the
open interval `(t − 7 × 24 h, t)`.

## Task

Each vector gives the sets as `hours_before_t` (age of the set at t), `primary`, `secondary`, `kind`, `warmup`. For the
muscles listed in `ask`, print freshness, state and sets_7d.
