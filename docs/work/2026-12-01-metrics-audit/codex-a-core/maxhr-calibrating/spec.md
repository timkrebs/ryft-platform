# Maximum heart rate and the calibrating reason (documented)

Copied from SCORING.md → Max heart rate, Calibrating and its reason. Not from code.

**Max heart rate.** `default`: 190 when nothing is known. `estimated`: `round(208 − 0.7 · age)` (Tanaka),
age = this year − `birth_year`, taken when the birth year is sent (not every January). `manual`: what the user set.
"35 years (183.5) rounds up to 184."

**Calibrating reason.** W = days in the window with data (0–30), H = of them days with an overnight HRV, R = days
with a resting HR. In this order:
1. `min(H, R) >= 7`: `null`, not calibrating;
2. the day brings a signal its window never had (`H == 0` and the day has an HRV, or `R == 0` and it has a resting
   HR): `short_history`;
3. `W >= 7`, `H == 0` and the day has no HRV either: `no_hrv`;
4. `W >= 7`, `R == 0` and the day has no resting HR either: `no_rhr`;
5. otherwise `short_history`.

## What to compute
Per vector the max HR, or the reason.
