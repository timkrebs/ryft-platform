# Sleep regularity and social jetlag (documented formula)

Copied from SCORING.md → Sleep regularity and social jetlag. Not from code.

Input: for each day, the main night stored with it (local start and end). A night is placed on the **wall clock of
its own day**: minutes from that day's local midnight, so 23:00 the evening before is −60 and 07:00 is 420; its
length is end − start on the wall clock. A day without a night, or with end ≤ start, has none.

**Sleep regularity** for D, over the nights of D − 7 … D: each pair of consecutive days that both have a night is a
pair (at most 7). For a pair, `mismatch = min(1440, |A| + |B| − 2·|A ∩ B|)` minutes, where A and B are the two nights'
intervals on their own clocks, and `agreement = 1 − mismatch / 1440`. `sleep_regularity = round(200 · mean(agreement)
− 100)`, rounded half away from zero, clamped to 0–100. `null` with fewer than 4 pairs. This approximates the Sleep
Regularity Index (Phillips et al. 2017: the chance of being in the same state 24 h apart, scaled −100–100) from the
main window only.

**Social jetlag** for D, over the nights of D − 27 … D: a night is a **weekend night** when its day (the day it ends
on) is a Saturday or a Sunday, else a weekday night. Its midpoint is `start + (end − start) / 2` on the wall clock,
taken modulo 1440 into 0 ≤ m < 1440 (fractional minutes kept). Each group's midpoint is the circular mean (the angle of
the mean unit vector; no mean when its length is below 1e-6). `social_jetlag_min = round(min(d, 1440 − d))` with
`d = |weekend − weekday|`. `null` with fewer than 2 weekend or 5 weekday nights, or without a mean in either group.
It is Wittmann et al. (2006)'s MSF − MSW with the weekend standing in for free days and without the sleep-debt
correction.

## What to compute
Per vector `sleep_regularity` or `social_jetlag_min` (or null), with the working. D is the day given.
