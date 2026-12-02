# Part A: Codex blind recomputation against the production functions

Codex (`task --fresh --effort high`, one round per directory) read only `spec.md` and `vectors.json` of each
directory below and computed every vector from the documented formula. The lead ran the production functions on the
same vectors (a scratch test in `internal/scoring`, not committed; `go test -run TestAuditPartA -v`, origin/main
`a629381`). The Codex transcripts are summarised here; its JSON lines are quoted where they differ.

**How blind it was.** The brief asked for the specs in `/tmp/ryft-audit/a-core/`, outside the repository. In this
session writing to `/tmp` (mkdir and Write) and to `.claude/` was refused, and the Codex companion starts Codex at the
repository root whatever the working directory. So the specs live here, Codex was given their paths and told to read
nothing else and run no repository code, and its transcripts show it read only the two files each time. Blindness
rests on that instruction, not on isolation (Codex's read-only sandbox could read the disk from `/tmp` as well).

| Directory | Vectors | Agree | Differ | Differences |
| --- | --- | --- | --- | --- |
| `strain` | 10 (+4 variants) | 6 | 4 | S5, S7 (gap > 5 min), S10 (one sample), S9 (undefined in the doc) |
| `recovery-readiness` | 12 | 9 | 3 | R7 (flat history), R8 (first night, no history), R5 (null vs 0, wording only) |
| `sleep` | 18 | 14 | 4 | D2 (debt decay over a missing night), P3 (in-bed 90 %: 427 vs 428), Q3/L2 (doc ambiguous, code takes one reading) |
| `sleep-regularity` | 13 | 13 | 0 | |
| `checkin` | 9 | 9 | 0 | |
| `load-target` | 10 | 10 | 0 | F1 (30 min at RPE 0.5): Codex null, code 0, both "no load" |
| `heart-zone` | 8 | 5 | 3 | H5, H6, H8: `hr_minutes_awake` of an average-only workout |
| `maxhr-calibrating` | 11 | 11 | 0 | |

## The differences

| Vector | Documented reading (Codex) | Production | Finding |
| --- | --- | --- | --- |
| S5: two samples 10 min apart at 75 % HRR | 0 minutes, strain 0.0 ("gaps > 5 min credit nothing") | 5 minutes, TRIMP 7.67, strain 1.9 (`strainInterval` caps the interval at 5 min) | A-03 |
| S7: samples 10 min apart at HRR 0.25, 0.5, 0.5 | 0 minutes | 10 minutes, 5 in zone 50–60, strain 0.5 | A-03 |
| S10: a 30-min workout with one heart-rate sample and avg 150 | "no HR samples" → the sample's curve (0) | the average's load: 30 min, TRIMP 35.13, strain 7.5 (`workoutLoad`: fewer than two samples) | A-04 |
| S9: max HR = resting HR | undefined (division by zero) | 0, nothing credited | A-04 (doc gap only) |
| R8: first night of an account, HRV 70, RHR 50, sleep 100 | undetermined (no mean, no z) | z = 0 → sub-scores 50, recovery 63, readiness 78 | A-06 |
| R7: eight exactly equal nights | undetermined (SD 0) | population SD (0.18, 3.5) stands in: HRV 55 → 65.4, recovery 68 | A-06 |
| D2: newest night without sleep, the one before 60 min short | 42 (0.7 per calendar night) | 60 (the decay counts nights with sleep only) | A-05 |
| P3: in-bed only, 475 min | 427.5 → 428 | 427 (`int(0.9 × in bed)` truncates) | A-08 |
| H5/H6/H8: `hr_minutes_awake` of average-only workouts | 45 / 90 / 40 ("the same intervals") | 0 (only heart-rate sample intervals count) | A-15 |
| L2: planner 70 % bedtime | 23:55 or 23:54 (doc does not say where it rounds) | 23:55 (rounds the share of the unrounded time in bed) | A-15 |

## The calibration sentences (ARCHITECTURE.md → Strain; science page)

rhr 60, max 190, one sample a minute; Codex and production agree to the decimal.

| Sentence | Input used | Strain |
| --- | --- | --- |
| "sitting all day ≈ 0" | 16 h at HRR 0.077 | **0.0** |
| "an hour's brisk walk ≈ 2" | 60 min at 40 % HRR / at 35 % HRR | **2.8** / **1.7** |
| "a 60-min run at 75 % HRR ≈ 14" | 60 min at 75 % HRR | **14.4** (female coefficients: 15.3; Banister with the reserve itself: 16.4) |
| "a two-hour race effort ≈ 20" | 120 min at 85 % HRR | **20.4** |
