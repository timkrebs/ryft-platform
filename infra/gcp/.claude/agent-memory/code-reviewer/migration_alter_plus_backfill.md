---
name: migration-alter-plus-backfill
description: Watch for migrations that ALTER a big table and backfill it in the same file; each migration file is one transaction, so the UPDATE runs while ACCESS EXCLUSIVE is held
metadata:
  type: feedback
---
Flag any migration file that does `ALTER TABLE samples|sleep_segments ... ADD COLUMN` and then an `UPDATE ... FROM` backfill in the same file.
**Why:** backend/internal/db/db.go `locked()` runs each migration file in one transaction, so the ALTER's ACCESS EXCLUSIVE lock is held for the whole backfill. samples has no index on record_id or origin (only (user_id,type,start_at), (user_id,end_at) on sleep, and partial hk_id), so the backfill scans while every reader waits. Seen in 0132 (garmin-backfill F3, 2026-12-29).
**How to apply:** suggest moving the backfill to its own migration file, or making the join use an index-leading predicate.
