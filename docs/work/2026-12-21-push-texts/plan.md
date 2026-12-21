# Push texts DE/EN and Morning's Recovery fallback (2026-12-21)

Brief: head architect, 21 Dec (owner's bilingual copy revision, platform part). Base `origin/main` c64f6627,
branch `copy/push-texts-1221`. No migration, no decision number, no model or policy version (none given).

## Finding (lead, before the tickets)

`Morning(day, recovery, readiness *int, …)` falls back to Recovery when `readiness == nil`. The fallback is
unreachable at send time. The invariant:

- `scoring/compute_steps.go` `scoreRow` (582–586): `recovery` is set iff `p.rec.Score > 0`; `readinessOf` (481–489)
  sets `readiness` under the same condition, and `Readiness()` always returns a value (clamped 1–100).
- The only writer of `daily_scores.recovery` and `.readiness` is `store.UpsertDailyScore` (`store.go:1508`): one
  statement, both columns from `EXCLUDED`. The only other `UPDATE daily_scores` (ryft_age.go) touches `details` only.
  No migration after 0002 writes either column.
- Since c4066d3d (2026-10-18, "Add readiness score", the day before notify existed) the rule has been the same.
  Rows from before migration 0002 have recovery and NULL readiness, but they are weeks older than "today", and both
  send paths only send for the recipient's local today (`service.go:190`, `:870`).
- `store.MorningScore` (`push.go:739`) reads the stored row at send time; both call sites (`service.go:234`, `:948`)
  pass it unchanged.

So the brief's step 2 does not apply. No new key, no app version gate. A fallback key would not be safe anyway:
`MORNING_SCORE_BODY_BRIEF` is not in every shipped build (API.md "Before a flag moves").

## Tickets

T1 (backend-engineer): tests that hold the invariant, through the real paths
- `scoring`: a pure table test over `scoreRow`: Recovery nil ⇔ Readiness nil (no night, a night, in-bed only,
  no sleep performance, high yesterday strain, calibrating, a recovery of 1).
- `scoring` + Postgres (`RYFT_TEST_POSTGRES_URL`, runs in CI): the day scored in each order the brief names
  (before its strain, before its night, newest first and then the range), each followed by `store.MorningScore`;
  Recovery nil ⇔ Readiness nil, plus no stored row of the user with recovery and no readiness.
- `notify` through `Service.Handle` and `Service.CheckMorning`: Recovery ≠ Readiness, so `loc-args` is the
  readiness and `title-loc-args` the recovery; the payload is logged (`-v`) for the report.
- `Morning`'s doc comment names the invariant and the tests. Behaviour unchanged.

T2 (backend-engineer): the 24 texts
- `Catalog` and `docs/API.md` → Push notifications (both key tables) to the "after" column. Keys, arguments, their
  order, categories, sounds, expiry and routing unchanged. Render tests updated; positional `_PRS`, `PR_BODY_MAX_REPS`
  with 1. API.md changelog: texts only.

Unchanged (acceptance): time windows, quiet hours, dedup and claims, the account guard, frequency; `CheckMorning`.

Review: code-reviewer (read-only) on the diff. Gate: make lint, go vet, go test, make cloudrun-check, make smoke
(no container runtime here, so CI's smoke and test jobs are the proof). Draft PR; the merge waits for the owner's
editorial acceptance.
