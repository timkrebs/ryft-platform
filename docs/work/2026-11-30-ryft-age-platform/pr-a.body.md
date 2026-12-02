RFT-141 · RYFT Age, deliverable 2 (PR A). Contract: #290 (D334). From `main`, not stacked; merge after #290.

## What changes
- **Heart-zone minutes per day** (`internal/scoring/heart_zone.go`). They come from the same de-duplicated heart-rate points, the same capped intervals and the same resting and maximum heart rate as strain:
  - a minute at 40–59 % of heart-rate reserve counts 1, at 60 % or more counts 2;
  - a visible average-only workout that the samples don't cover counts its length, clipped to the day, at its average;
  - the total is rounded once.
- **`hr_minutes_awake`:** heart-rate minutes outside the main night. It tells "few active minutes" from "few heart-rate minutes"; `hr_minutes` includes the night.
- **Storage:** two new `daily_scores.details` keys, `heart_zone_minutes` and `hr_minutes_awake`, next to `zone_minutes` (which keeps its five zones). They are also typed optional `DailyScore.heart_zone_minutes` and `hr_minutes_awake` on both day routes.
- **Consent (D311's mechanism):** both are stored only while all three hold:
  - the pass's grant is still current under `lockApply`;
  - its version is in `model.NamesRyftAge` (empty until the January privacy version);
  - the birth year makes the account certainly 18 on that day (`model.RyftAgeAdult`, 19 calendar years).
  They are served only while the current consent names RYFT Age.
- **Model 2026.11.3**, `affects: []`: no constant moves and no stored score changes. The goldens differ in `model_version` only. Changelog EN/DE and `docs/SCORING.md` are included.
- **Shared with PR B, identical hunks:** `model.NamesRyftAge` and `RyftAgeAdult` (`internal/model/account.go` and its tests), `store/age_error.go`, the consent helper in `cmd/api/main.go`, and the day-write gate in `store.go`. Whichever PR merges second merges `main` cleanly.

## The `limited` threshold (D334)
A counted day is heart-rate covered when `hr_minutes_awake ≥ 300`. Heart-zone minutes are `limited` when fewer than half the counted days are covered. That rule lives in PR B; this PR stores its input.

The basis:
- a watch worn only in bed leaves about 60 awake minutes;
- one worn all day gives 480 or more, even at one sample every 10 minutes.

It is a RYFT heuristic, to be checked on the owner's own two weeks before testers. Moving it moves a label, never a stored number.

## Tests
- All D334 pins: 45/55/65 %, the 40/60/39.2 % edges, a sparse day at 300 and 295, a night-only watch, sampled and average-only runs across midnight, partly and fully covered workouts, a hidden duplicate.
- The adult edges for birth years 2007 and 2008.
- The store write gate: a naming grant, no grant, a grant changed between the pass and the write.
- The day-route serving rule.
- Postgres-backed suites run in CI only: a scratch Postgres needed an approval this headless run could not get.

## On merge
`deploy.yml`: the migrate job runs and finds no new migration; `scoring` and `api` roll. Nothing visible changes: no privacy version names RYFT Age, so no account stores or sees the new values.

## Needs you
1. After the deploy: the routine rescore for the model bump (`docs/OPERATIONS.md` → Rescoring), per account with its own token, 400 days:
   `curl -fsS -X POST https://api.ryftlab.de/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" -H 'Content-Type: application/json' -d "{\"from\":\"$(date -v-399d +%F)\",\"to\":\"$(date +%F)\"}"`
2. The rescore that fills the keys runs once the January privacy version (which names RYFT Age) is in force. Same command.
