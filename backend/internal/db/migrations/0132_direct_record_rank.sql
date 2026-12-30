-- D468 step 3 (follow-up F3): a ranked direct record (store.DirectRecord.ReplaceOverlap, Garmin sleep and HRV)
-- carries its own rank, so an older copy never replaces a newer one and a provisional night never replaces a final
-- one, whether or not the record's inbox row is still there (PurgeInbox removes processed rows after their keep).
--   record_version      the inbox row's version when the record was applied: for a night
--                       rank << 40 | change time (connect.NightRank*), for HRV the change time (0 without one).
--   record_received_at  the inbox row's receipt (of two equal versions the later arrival wins, as in the inbox).
-- The store writes both on the rows of ranked records only; HealthKit rows and other providers' direct rows keep
-- NULL, and so do the ranked rows the backfill below cannot place. Nullable, no default: adding them rewrites nothing.
--
-- Rows applied before 0132: where the record's inbox row is still there, processed and without an error (its latest
-- revision is the one applied; a revision dropped stale leaves the row 'dropped', the rows on disk being an earlier
-- revision's), its version and receipt are copied, exactly. Otherwise nothing is known: the rows stay NULL and the
-- store ranks them as the lowest version of their rank (a night by record_state; HRV 0) received at -infinity. That
-- never blocks a copy with a known change time, or any later copy of equal version, for ever; a provisional copy
-- still never replaces a final night. It cannot tell an older final with a change time from the unknown one stored,
-- which is the behaviour before 0132 for exactly those rows (cap 1: the pilot account only).
--
-- The backfill runs in this file's transaction, under the ADD COLUMN locks: it is bounded to the accounts with a
-- processed Garmin inbox row (the per-user indexes lead with user_id) and, on samples, to the direct types, and the
-- statement_timeout makes a slow run fail the migrate job (everything rolls back) instead of holding the locks.
--
-- Grants: the table-wide grants of 0009 cover the new columns (ryft_ingest SELECT, INSERT, UPDATE; ryft_scoring
-- SELECT; ryft_api SELECT, DELETE); ryft_notify's column grants (0015, 0100) do not include them.
-- Rollback in a new migration: drop the two columns on each table (the store must be reverted first). An old image
-- running before that keeps the value on rows it upserts (ranked as before 0132 by it), harmless.
SET LOCAL statement_timeout = '10s';
SET LOCAL lock_timeout = '2s';

ALTER TABLE sleep_segments
    ADD COLUMN IF NOT EXISTS record_version     bigint,
    ADD COLUMN IF NOT EXISTS record_received_at timestamptz;

ALTER TABLE samples
    ADD COLUMN IF NOT EXISTS record_version     bigint,
    ADD COLUMN IF NOT EXISTS record_received_at timestamptz;

-- A rerun changes nothing (only NULL rows are set, from the same inbox rows).
UPDATE sleep_segments s SET record_version = i.version, record_received_at = i.received_at
FROM provider_inbox i
WHERE i.provider = 'garmin' AND i.kind = 'sleep' AND i.state = 'processed' AND i.error IS NULL
  AND s.user_id IN (SELECT DISTINCT user_id FROM provider_inbox WHERE provider = 'garmin' AND state = 'processed')
  AND s.user_id = i.user_id AND s.origin = 'direct' AND s.vendor = i.provider
  AND s.record_id = i.kind || ':' || i.record_id AND s.record_version IS NULL;

UPDATE samples s SET record_version = i.version, record_received_at = i.received_at
FROM provider_inbox i
WHERE i.provider = 'garmin' AND i.kind IN ('sleep', 'hrv') AND i.state = 'processed' AND i.error IS NULL
  AND s.user_id IN (SELECT DISTINCT user_id FROM provider_inbox WHERE provider = 'garmin' AND state = 'processed')
  AND s.type IN ('hrv_rmssd', 'respiratory_rate', 'spo2')
  AND s.user_id = i.user_id AND s.origin = 'direct' AND s.vendor = i.provider
  AND s.record_id = i.kind || ':' || i.record_id AND s.record_version IS NULL;
