# Audit fixes P1: RYFT Age inputs (RFT-173: B-14, B-3, B-4, B-15)

2 December 2026 · platform-lead · from `origin/main` a629381 · findings:
`docs/work/2026-12-01-metrics-audit/findings-b-body.md` (#298) · decision D339 · model 2026.12.1 · no migration.

`age.enabled` stays off until this PR is deployed and every account is rescored.

| # | Ticket | Owner | Done when |
|---|---|---|---|
| 1 | B-14: no heart rate → no heart-zone keys; API and RYFT Age read the keys only from rows ≥ 2026.12.1 | Codex draft, lead | the 6 + 6 vector gives 420/week, −2.39, `measured`; a no-HR day stores neither key |
| 2 | B-15: a minute inside an average-only workout is not also counted from a sample interval | Codex draft, lead | the 00:01–23:59 vector gives 2,878 (was 2,886); a random-day property: ≤ 2 × the day |
| 3 | B-3: `details.rhr_carried`; RYFT Age counts only own readings | Codex draft, lead | 70/·/62/· gives 2 days → `missing` (was 4, `measured`, 66) |
| 4 | B-4: `details.sleep_in_bed_only`; RYFT Age: time in bed, `estimated` like a check-in, source `apple_health` | Codex draft, scoring-scientist rule | 6.5 h in bed only → 390 min, 0 years, `estimated` (was 351, +0.24, `measured`) |
| 5 | 2026.12.1, changelog EN/DE, goldens, D339, RYFT_AGE/SCORING/API docs | Codex draft, lead; changelog text checked by the scoring-scientist | `go test ./...`, golden guard, API doc checks green |
| 6 | Review | code-reviewer (read-only) | findings in `review.md`, blockers fixed and re-verified |

**Owner after the merge:** `deploy.yml` (no migration) → the one-off rescore job, OPERATIONS → Rescoring → Every
account on GCP (`--args=rescore,-days,400`), `model_version` 2026.12.1 in `rescore done` → only then `age.enabled`.

**Rollback:** revert the PR. An older image ignores the two new `details` keys and reads the heart-zone keys of rows
≥ 2026.11.3 again; the rows rescored under 2026.12.1 then lack the keys on days without heart rate, which the older
reader treats as missing (it never invents a 0).
