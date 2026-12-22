-- Direct connections (D452). Keep screened deliveries in the inbox until RFT-110 can apply them.
-- A held row retains its payload for at most 14 days from receipt and is no longer pending.
-- Locks: one short ACCESS EXCLUSIVE lock. NOT VALID checks new writes without a scan or rewrite.
-- No new grants or RLS changes. Rollback: disable receipt and let held rows purge
-- (or delete them) before reverting ingest and restoring both 0042 checks. Never requeue held rows.
SET LOCAL lock_timeout = '5s';

ALTER TABLE provider_inbox
    DROP CONSTRAINT provider_inbox_state_check,
    DROP CONSTRAINT provider_inbox_payload_state,
    ADD CONSTRAINT provider_inbox_state_check
        CHECK (state IN ('pending', 'processed', 'dropped', 'failed', 'held')) NOT VALID,
    ADD CONSTRAINT provider_inbox_payload_state
        CHECK (state IN ('pending', 'failed', 'held') OR payload IS NULL) NOT VALID;
