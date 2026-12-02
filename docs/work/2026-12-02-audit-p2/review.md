# P2 review (PR #311, model 2026.12.3)

2 December 2026. Three read-only reviews of the four Codex commits (`b41afdde` A-07, `e1261450` A-24/A-05/A-10,
`d4d10f8b` A-23, `57b36a22` A-01). Lead's hand checks: S1 male 92.07 → 14.4, female 104.73 → 15.3, midpoint
99.27 → 14.9; R2/P3 475 min in bed → 427 asleep, performance 89, before recovery 89 / readiness 89, after null/null;
D2 42, D5 0.

## scoring-scientist

All four rules implemented as written; R2/P3, S1 (three sexes), D2, D5 recompute; each vector test fails on the
parent (read); RYFT Age unchanged; `affects` correct.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | blocker | golden files still 2026.12.2 (`TestGoldenManifest`) | regenerate from CI's Postgres run |
| 2 | should | `user.Sex` used without the profile-body consent check (D310) in scoring and the Fitness RPE read | fix: sex only while the consent names profile body |
| 3 | should | Nutrition `strain_budget.go` compares workout TRIMP with the male reference; women's and midpoint refuel targets move | document in D343 "what moves"; per-sex reference is the owner's call |
| 4 | should | science page :27 "stay empty" overclaims when a resting HR exists | fix with the scientist's sentence |
| 5 | should | API.md :2237/2238/2282 still "scored days" | fix |
| 6 | should | MORNING_SCORE push needs a recovery; phone-only accounts stop getting it | document in D340 |
| 7 | should | changelog text ("wearable night", "Mittelwert") | replace (scientist's text, edited) |
| 8 | nit | science page: midpoint wording, scale open on the female curve | fix |
| 9 | nit | SCORING "What is left alone" heading; version row "rescore 455 days" | fix |

## api-contract-owner

Additive only; `sleep_estimated` correct on DailyScore/SleepSummary and the Swift mirror; `check-api-doc`'s tests pass.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | should | :2196 readiness sentence misleading | fix with the given text |
| 2 | should | :2237/2238 stale "scored days" | fix (same as scientist 5) |
| 3 | should | changelog: `baseline_days` lower / `calibrating` more often after a gap | fix |
| 4 | should | changelog: stored rows change only when rescored; `state` calibrating when readiness null; learned base | fix |
| 5 | should | `sleep_estimated` absent semantics (never false/null; old rows) | fix |
| 6 | should | "wearable night" undefined at :2582/:2591 | fix |
| n | nit | example timestamp moved 05:12 → 04:55 for no reason; carried resting HR; `state` in example; :1151 | fix |

For the iOS lead: `recovery`/`readiness` can be `null` on a phone-only in-bed night; show "no score", not 0 or
yesterday's; `state` is `calibrating` whenever `readiness` is null (not "N nights to go"); with `recovery.checkin`
on, the check-in fills the ring; strain target can be null (fixed band); label sleep as estimated when
`sleep_estimated` is true.

## code-reviewer

Rules sound; walk terminates; SQL valid on PG 11+; `overnightMean` deterministic; outbox untouched.

| # | Level | Finding | Disposition |
| --- | --- | --- | --- |
| 1 | blocker | golden files (same as scientist 1) | CI |
| 2 | should | no runtime test that only `details->>'sleep_in_bed_only'` (not other detail keys) triggers re-scoring | add a Postgres store test |
| 3 | should | a sex change re-scores nothing; Fitness RPE uses the current sex at once | document in API.md (recompute after a sex change, as after max HR) |
| 4 | nit | wearable-night `EXISTS` per row in `DailyScores` | accepted (bounded, indexed) |
| 5 | nit | stale comment `cmd/api/syncstatus.go:167` | fix |
