# RYFT Age — specification (copied from the project documentation, not from code)

## Formula

```
delta_years = (1 / 0.1) · Σ w_i · ln(R_i)
age         = max(18, calendar_age + delta_years)
```

`R_i` is input i's published ratio at the user's value; `10 · w_i · ln R_i` is that input's years.

| Input | 0 years at | `ln R` | `w` |
|---|---|---|---|
| Resting HR `r` (bpm) | ≤ 60 | 60–70: `(r−60)/10 · ln 1.08`; above 70: `ln 1.08 + (r−70)/20 · (ln 1.33 − ln 1.08)`, no cap | 0.7066 |
| Steps a day `s` | 8,000 | `(min(s, 9000) − 8000)/1000 · ln 0.88`, no floor | 0.4773 |
| Sleep `h` (hours, main night) | 6.0–9.0 | below 6: `(6−h) · ln 1.20`; above 9: `(h−9) · ln 1.34` | 0.8790 |
| Heart-zone minutes a week | < 115 | linear between 115 → 0, 245 → `ln 0.76`, 418 → `ln 0.71`, 500 → `ln 0.68`; flat from 500 | 0.6950 |
| VO₂max (optional) | the expected value `79.9 − 0.39·age − 13.7·female − 0.127·weight_lb` | `(measured − expected)/3.5 · ln 0.88`, no cap | 1.0 |
| Sleep regularity (optional): SD of the midpoint in minutes, capped at 120 | ≤ 30 | linear between 30 → 0, 60 → `ln 1.16`, 90 → `ln 1.52`, 120 → `ln 2.11` | 1.0 |

`weight_lb = weight_kg × 2.2046226`; `female` is 1 for `female`, 0 for `male`.
A missing input counts 0 years.

## Eligibility

Calendar age = year of the window's end E − birth_year. RYFT Age is **unavailable** (nothing computed) while
year(E) − birth_year < 19.

## Confidence

One point for each core input (resting HR, steps, sleep, heart-zone minutes) that is `estimated`, `missing` or
`limited`, and one for a `preliminary` age: 0 → high, 1 → medium, 2 or more → low. VO₂max and regularity never lower it.

## Rounding of what is shown

Age, delta to 0.1 year (half away from zero). The components are shown in tenths that add up exactly to the shown
(rounded) delta: floor each component's years to a tenth, then give the missing tenths, one each, to the components
with the largest remainders. Only counted (non-missing) components take part.

## Tasks per vector kind (see vectors.json)

- `single`: years for that one input = 10 · w · ln R. Report to 4 decimals.
- `totals`: each of the four core inputs' years and their sum (delta). Report to 4 decimals.
- `vo2`: expected VO₂max and the years. 4 decimals.
- `age`: age = max(18, calendar_age + delta).
- `eligibility`: available true/false and calendar age.
- `confidence`: the label.
- `rounding`: given the unrounded component years (null = missing) and nothing else: compute delta = sum, the
  shown delta, and the shown tenths per component.
