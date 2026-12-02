# Journal behaviour impact — specification (copied from the documentation)

For each behavior, over the entry days of the last 90 days whose morning after is scored:

| Metric | Statistic |
| --- | --- |
| recovery | mean(yes) − mean(no), points |
| HRV | (mean(yes) − mean(no)) ÷ mean(no) × 100, % (nights with HRV only) |
| sleep performance | mean(yes) − mean(no), points |

A behavior is **unlocked** with at least **5** yes and **5** no days with a scored recovery; HRV and sleep performance
need 5 + 5 of their own and are `null` otherwise. One decimal (half away from zero).

## Task

For each vector print: unlocked (true/false), and for each metric the delta (or null). The interval is not asked.
