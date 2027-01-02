# P0-a: #432 on current main, erasure tested for meals, water and the training import (2026-12-31)

Receipt 12:37 CET. Main 6b47f4f4 merged into #432 (head 4d1ad6e9) by merge commit 369d774c; no rebase, no force push.

## Merge
- Conflicts: admin route table + its test (erasure route and Garmin backfill route both kept), docs/API.md admin table
  (both rows), generated package map (scripts/pkgmap.sh rewrote it).
- Main brought no new user table since 4d1ad6e9: 0126 (notify grants), 0127 (push_tokens.push_nonce, table kept),
  0132 (record_version/record_received_at on samples and sleep_segments, both erased whole). No erasure row needed.

## New tests (test-engineer, backend/cmd/api/erase_p0_test.go)
- TestP0WithdrawalErasesDiaryWaterAndImportOfThatAccountOnly
- TestP0RegrantRestoresNothingAndReplaysNothing
- TestP0ExportAnswersAfterTheErasure
- TestP0PendingErasureNeverBlocksExportOrDeletion

## Finding for #522 (not fixed here)
None of the policy lists for the food diary, hydration or the training import name 2026-12-31 on this branch: under
the 12-31 version every such write is refused until #522 adds the version to all three lists. The drink test adds
12-31 to the hydration list itself.
