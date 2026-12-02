# P2 · Core scores: in-bed-only nights first (RFT-176, RFT-177, RFT-183)

2 December 2026 · platform-lead · package P2 of the root plan `docs/work/2026-12-02-audit-fixes/plan.md` (root
repository). Findings: `docs/work/2026-12-01-metrics-audit/findings-a-core.md` A-07, A-24, A-05, A-10, A-23, A-01.

One PR, one model version (`2026.12.3`), one commit per finding, in this order. A-07 must be review-clean by
8 December; any other finding that is not is reverted out of the PR and follows after the beta opens (1 January).
No model version changes between 13 December and 1 January.

| # | Finding | Ticket | Decision | Rule | Vector (test) |
| --- | --- | --- | --- | --- | --- |
| 1 | A-07 | RFT-176 | D340 | in-bed-only sleep stays as estimated Sleep, enters neither Recovery nor Readiness, nor `W`, nor the learned base; `targetRecovery` on the wearable-night rule | R2/P3: 475 min in bed only → recovery `null`, readiness `null` (before 89/89) |
| 2 | A-24 + A-05 + A-10 | RFT-177 | D341 | history window = 30 calendar days; debt weighs by calendar night; planner 7 calendar days; texts | D2 42 (was 60), D5 0 (was 126), planner, rescore independence |
| 3 | A-23 | — | D342 | overnight HRV, respiratory rate, SpO₂ from one source: the night's sleep winner, else the source with most samples | Watch 3×42 + ring 24×70: 70 or 42 by winner (was 66.9) |
| 4 | A-01 | RFT-183 | D343 | Banister by sex (0.64/1.92 m, 0.86/1.67 f, 0.75/1.795 otherwise); scale unchanged | S1: 14.4 m, 15.3 f, 14.9 midpoint |

**Owner of the draft:** Codex (`.codex-prompt.md`, deleted before the PR); the lead owns the result.
**Verification:** hand recomputation of S1 and R2/P3; scoring-scientist on each rule and the changelog text;
api-contract-owner on API.md; code-reviewer on the diff. CI is the test bed for the Postgres-backed tests (golden
files, engine tests) and `make smoke`: this session cannot start a database.

**Needs the owner (after merge, in order):** `deploy.yml` rolls the services; then the one-off Cloud Run rescore job
per `docs/OPERATIONS.md` → Rescoring → Every account on GCP with `--args=rescore,-days,455`.

**Rollback:** revert the PR and redeploy; the rescore with the older image restores the old numbers.
