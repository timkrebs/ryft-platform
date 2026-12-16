## D437 — Show the personal usual range per day driver (2026-12-16)

Use the 20th and 80th percentiles (Hyndman–Fan type 7, linear interpolation) to show where a driver falls against
the person's recent history. The middle 60% is robust to a single sick night or long-haul flight and needs no
normality assumption for bounded or skewed measures like sleep performance and strain. Recovery keeps its
existing z-scores.

Each driver's window is the 30 calendar days before its value. This means day − 30 through day − 1 for HRV,
resting HR, sleep performance and respiratory rate. Previous-day strain uses the value from day − 1 and the
window day − 31 through day − 2. Require 14 usable days for a range and position. Compare HRV only with matching
metrics, reading legacy rows as SDNN. Exclude carried resting HR from the day's value and the window (D434).
Keep in-bed-only nights out of the sleep performance history and allow the current estimate. Classify relative
to the rounded bounds, with equality within the range.

The day-detail route reads at most 32 `daily_scores` rows for the caller in one optional query. The requested day's
driver values and eligibility flags come from the score served in the same response. An error or deadline omits
`score.drivers` while preserving the 200 response. A never-scored placeholder returns an empty array, and the list
route omits the field. The model version and stored scores stay as they are.
