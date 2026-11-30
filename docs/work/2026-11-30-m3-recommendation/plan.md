# M3 strain target + status switch (RFT-145, RFT-166) — plan, 2026-11-30

Brief: head-architect, 2026-11-30. D331 (M3), D332 (status). Migrations 0081 (flag), 0082 (status periods); renumbered from 0080/0081 after #283 took 0079/0080.

## Tickets
1. **Contract PR** (#281, `docs/m3-recommendation-contract`): API.md sections, changelog, Swift mirror, D331, D332,
   SCORING.md specs with pinned vectors, the privacy-text lines for the January version (in D332).
   Accept: `make check-api-doc` green, Swift mirror compiles, code-reviewer + security-privacy-reviewer findings closed.
2. **Implementation PR** (`feat/m3-recommendation`, stacked on 1): Codex drafts from `.codex-prompt.md`, the lead
   reviews behaviour. Accept: every SCORING.md vector a test; paint semantics tested on Postgres; deletion, export
   and merge cover the table; flag off = fields null, non-normal PUT 404; consent gate 403 until a version names it;
   `go vet`, `go test`, `make lint`, `make cloudrun-check`, `make check-api-doc` green; CI green.

## Risks
- Codex breaks invariants that compile: paint overlap, the D − 1 load, the null rules, logging a status. Review those first.
- Parallel sessions edit API.md and DECISIONS.md: conflicts in the changelog and the Swift `DailyScore`; rebase before merge.
- Social jetlag reads 28 nights per request: one batched query, bounded by the existing lookback.

## Rollback
Contract: docs. Implementation: flag `today.recommendation` off stops every effect; migrations additive.

## Needs the user
- Merge #281, then the implementation PR (no Terraform, no secrets).
- After merge: testers on the allow-list (`PUT /v1/admin/flags/today.recommendation`) only once the January privacy
  version names the status (until then a non-normal status is refused by consent anyway; the target works).
