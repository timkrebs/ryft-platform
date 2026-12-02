# Resting energy estimate and net-energy confidence — specification (copied from the documentation)

## Resting estimate

Henry's 2005 Oxford weight-only equations give MJ per day, with weight `W` in kg and age equal to the score day's
year minus birth year.

| Age | Male | Female |
| --- | --- | --- |
| 18–29 | `0.0669 × W + 2.28` | `0.0546 × W + 2.33` |
| 30–59 | `0.0592 × W + 2.48` | `0.0407 × W + 2.90` |
| 60 and older | `0.0563 × W + 2.15` | `0.0424 × W + 2.38` |

For unspecified, missing or unknown sex, take the mean of the two equations for the age band. The estimate requires
age 18 or older, a birth year and a positive weight (otherwise: no estimate, `null`). Multiply by `239.006` kcal/MJ.
For today, multiply by the elapsed fraction of the day (given in the vector as `elapsed`, already computed; clamp it to
0..1). Past days use the full estimate (elapsed = 1). Round the resulting estimate to whole kcal, with halves rounded
away from zero.

## Net energy and its confidence

Net energy is intake minus the sum of active and resting energy, when all three are known; otherwise net and
confidence are `null`. Intake is rounded to whole kcal (halves away from zero) and is known only when the diary is
enabled and the day has a logged meal.

Confidence (only with all three totals): count the unmet conditions among (a) measured resting energy (an estimate
does not meet it), (b) at least two meals and (c) a finished day. 0 unmet → `high`, 1 → `medium`, 2 or more → `low`.
Then drop confidence one step, to a minimum of `low`, if any logged item lacks kcal (`intake_complete` false).

A measured resting total takes precedence over the estimate.

## Task

For each `resting` vector print the kcal (or null). For each `net` vector print intake, resting used, its source
(`measured`/`estimated`), net and confidence (or nulls).
