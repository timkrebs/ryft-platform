-- D451: date the permission list so a delayed notice cannot undo a newer exchange after reconnect.
-- Ingest reads the list before writing data and reads and updates its timestamp when applying notices.
-- RLS and api-only token grants are unchanged.
-- Locks: briefly ACCESS EXCLUSIVE on connections. A nullable column without a default needs no scan
-- or rewrite. Bound the lock wait as in 0042.
-- Rollback: re-pin the previous api and ingest images. Leave the nullable column in place, then
-- REVOKE SELECT (permissions, permissions_at), UPDATE (permissions_at) ON connections FROM ryft_ingest.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections ADD COLUMN IF NOT EXISTS permissions_at timestamptz;
GRANT SELECT (permissions, permissions_at), UPDATE (permissions_at) ON connections TO ryft_ingest;
