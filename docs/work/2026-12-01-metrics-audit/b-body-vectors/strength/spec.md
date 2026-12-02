# Strength: estimated one-rep max, set load, session load, volume, records — specification (copied from the documentation)

**Per set** (completed sets only):

| Load type | Set load before the scale |
| --- | --- |
| `weight`, `bodyweight` | `reps × (weight / e1RM)² × muscleFactor`, intensity capped at 1 |
| `time` | `duration_sec / 60 × 0.5 × muscleFactor` |
| `distance` | `distance_m / 100 × 0.4 × muscleFactor` |

- **Weight** is the bar for `weight` exercises; for `bodyweight` ones body weight × `bodyweight_factor` plus any added
  load (a belt), minus any assistance (`assist_kg`), never below 0. Body weight is given in each vector.
- **e1RM** is Epley, `weight × (1 + reps/30)`, with reps capped at **12**: the athlete's best over the completed
  working sets of that exercise in the **90 days** before the session's history ends, the session's own sets always
  included (so intensity never exceeds 1). In the vectors, `history` lists earlier working sets with their age in days
  before the session's end; the session's own working sets also count.
- **Unilateral** exercises log reps per side: × 2. **Warm-up** sets count × 0.25 and never set records.
- **muscleFactor** = (Σ primary muscle mass + ½ Σ secondary) × the exercise's **load factor**. Muscle mass, relative to
  the quads:

  | quads, glutes | hamstrings | chest, lats | lower_back, upper_back | adductors, traps | front_delts, triceps | side_delts, biceps, calves, abs | rear_delts, obliques | forearms |
  | --- | --- | --- | --- | --- | --- | --- | --- | --- |
  | 1.0 | 0.8 | 0.7 | 0.6 | 0.4 | 0.35 | 0.3 | 0.25 | 0.2 |

  Load factor by kind: barbell 1.0, dumbbell and kettlebell 0.9, machine 0.8, cable 0.7, bodyweight 0.32, cardio 0.3.
  A vector may give its own `load_factor`, which then wins.

**Per session**: `muscular_trimp = Σ set load × 0.6`, one decimal; `strain` is that alone on the strain scale
(`21 · (1 − e^(−TRIMP/80))`, one decimal); `volume_kg` is Σ reps × weight of the completed working sets (both sides
when unilateral).

**Records** for a `weight` exercise (from all completed working sets, oldest first; the first set to reach a value
keeps it): `e1rm` (Epley as above, one decimal), `max_weight`, `max_reps` and `max_volume` (reps × kg in one set, one
decimal). For `bodyweight` ones: `max_reps` (and `max_weight` of added load). An assisted set holds no record.

## Task

For each session vector, print each exercise's e1RM reference, each set's load before the scale, the session's
muscular_trimp, strain and volume_kg. For each `records` vector, print the records (kind, value, which set index).
