-- Direct connections (D451). Ingest checks the current sharing permissions under the link lock before
-- writing a record. Only the permission list becomes readable. RLS and the api-only token grants stay as is.
-- Locks: GRANT changes the catalog only, with no table scan or rewrite. Bound the wait as in 0042.
-- Rollback: re-pin the previous ingest image, then REVOKE SELECT (permissions) ON connections FROM ryft_ingest.
SET LOCAL lock_timeout = '5s';

GRANT SELECT (permissions) ON connections TO ryft_ingest;
