# #342 round 3 (last): Codex r2 findings and the owner's retention

Base head `c9e200ff`. Codex writes, the lead checks hunks and ships. Prompt: `codex-r3-prompt.md`. Decision D396.

| # | Finding (Codex r2) | Fix | Test | State |
| --- | --- | --- | --- | --- |
| 1 | Backup repair can bring back an erased sticker preset (OPERATIONS 5985) | tag erasure metadata kept across restore; full snapshot export (`scripts/sql/hydration_restore_export.sql`); repair writes the replacement or a tombstone | `TestHydrationRestorePreservesReplacementPreset` | fixed |
| 2 | Queued delete can erase a preset written after recovery (store 232) | repair lifts revisions past both copies; snapshot-only rows become tombstones | `TestHydrationRecoveryRejectsQueuedRevisions` | fixed |
| 3 | Hydration accepts consent to a policy that omits it (api 60) | `model.NamesHydration` (2026-12-08) plus the current-policy check; DELETE/export exempt | `TestHydrationConsentMustNameHydration` | fixed |
| 4 | Unknown-ID log delete creates state while dark (store 344) | tombstone only with `eligible_at` or current eligibility, cap 1,000 `unknown_delete` markers; else 204, no write | `TestHydrationUnknownLogDeleteEligibilityAndCap` | fixed |
| R | Owner 2026-12-07: prune tombstones after 90 days | `prune_hydration` via api tick; `pruned_seq` → `409 hydration_sync_reset`; `revision_floor` | `TestHydrationRetentionTickAndCursor` | fixed |

Lead's hunk review: no assertion removed (only signature changes and the `newHydrationRig` wrapper). Local: vet,
lint, cloudrun-check, check-api-doc, pkgmap green; the Postgres suites ran first in CI (Codex's sandbox and this
machine have no test Postgres).
