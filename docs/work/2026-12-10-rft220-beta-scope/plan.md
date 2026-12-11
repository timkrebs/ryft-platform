# RFT-220 · The beta ships the core (platform)

Brief: head architect, 2026-12-10 (scope: owner, 2026-12-10). Decision **D433**
(`docs/decisions/D433-strain-target-gate.md`). Migration **0110** (PR 1 seeds the flag row). New flag
**`today.strain_target`**.

## Tickets, in order (one PR each, each from `origin/main`)

| # | PR | Scope row | Owner | Acceptance |
|---|---|---|---|---|
| 1 | `api: the strain target on its own gate` | 3 | Codex (or backend-engineer), lead verifies | `DailyScore.strain_target` is served iff `today.strain_target` is on for the account, whatever `today.recommendation` says; absent row = off; regularity, social jetlag, the status switch, the brief, the decision log and `COACH_GUARDRAIL` stay behind `today.recommendation`; 0110 seeds the row dark (enabled, 0 %, empty allow-list, `ON CONFLICT DO NOTHING`); `/v1/config` serves the key; API.md flags table, changed sentences, JSON example, changelog, Swift mirror; tests for on/off/absent and both flags crossed |
| 2 | `ops: the beta's flags` | all rows + "Out for now" | Codex (or backend-engineer), lead verifies | `scripts/beta_flags.py` (dry run by default, `--apply` to write) sets every server flag to the scope tables through the admin routes, keeps the allow-list where the table says so, prints before/after, touches no other key; a test per job (coaching, N2R refresh, photo dispatch, guardrail push) that a 0 % flag runs nothing for a non-allow-listed account; OPERATIONS.md names the script |
| 3 | `legal: privacy 2026-12-17 for the beta's scope` | 4, rule 7 | Codex (or web-engineer), lead verifies | the 2026-12-17 draft keeps the check-in and the core, drops coach brief/note, photo meal log and provider, nutrition pilot, diary, hydration, GPS, strap; text ported only; `status: draft`; the naming lists in `internal/model` match the text and a write of an out feature under 2026-12-17 is refused (test); #364/#365 behaviour kept |

**Amendment (owner, 2026-12-10, D433):** `nutrition.enabled` is off for every account, the owner's three included.
Ticket 2's script sets it to 0 % with an empty allow-list and names the removed user IDs before and after; its job
tests also cover the flag on for no account at all.

## Review classes
1 consent and withdrawal (PR 3), 4 once only (PR 2's jobs), 7 flags, rollouts and config (PR 1, PR 2). Each tested.

## Risks and rollback
- PR 1: the allow-listed coach testers lose `strain_target` until the owner turns `today.strain_target` on (PR 2's
  script). Rollback, the same every time: the old `/v1/config` still reports every stored flag
  (`today.strain_target: true` while the old day routes serve no target to a coach-off account), so the
  **precondition for any API revert** is `today.strain_target` off for every account (0 %, an empty allow-list),
  **read back from `GET /v1/admin/flags`**, whoever set the flag and however many times PR 2's script ran. In order:
  (1) optionally restore a saved `$restore` file; (2) put `today.strain_target` at 0110's state, after every
  restore of a flags snapshot (a file from a later script run can hold it on); (3) read it back, and revert only
  once it is off; (4) revert the PR; (5) read it back again, then verify `/v1/config` and a scored day for a
  coach-off account (`null`), and an allow-listed coach tester's day that qualifies for a target (a recovery, 7 or
  more nights of baseline, no status period other than normal) has its target. A `null` target on a day a status
  period covers (a sick day) is correct. OPERATIONS → Feature flags → Rolling back #374. Migration 0110 stays.
- PR 2: the script is the owner's; a dry run is the default. Rollback: the script prints the before state as the
  exact admin `PUT` bodies to restore.
- PR 3: text only and the naming lists; #363 is redone on top afterwards (head architect).

## Needs the owner
- Run PR 2's script after PR 1 is deployed (dry run, then `--apply`).
- Approve PR 3's text; the smoke account's consent to 2026-12-17 before #363 publishes.
