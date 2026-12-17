-- The erasure of an account's health data after a withdrawal runs by itself (D442). The job is a mark on the
-- withdrawn consent row: a withdrawal under a policy version that says so sets erase_due_at in the transaction that
-- sets revoked_at; the erasure sets erased_at in the transaction that erases; a failed try records erase_attempted_at, so the
-- api's tick tries the account that waited longest first. Additive: three nullable columns and a partial index.
-- Rows that exist now have no job (no backfill). Rollback re-pins the old images: an older api ignores the columns, and a
-- pending job runs when a newer api serves again. ryft_api already has table-wide UPDATE on consents (0017), and the
-- other roles read the whole table.
SET LOCAL lock_timeout = '5s';

ALTER TABLE public.consents
    ADD COLUMN IF NOT EXISTS erase_due_at       timestamptz,
    ADD COLUMN IF NOT EXISTS erase_attempted_at timestamptz,
    ADD COLUMN IF NOT EXISTS erased_at          timestamptz;

-- The pending jobs: the tick lists accounts from here, and a grant checks for a job of its account.
CREATE INDEX IF NOT EXISTS consents_erase_pending ON public.consents (erase_attempted_at NULLS FIRST, erase_due_at, user_id)
    WHERE erase_due_at IS NOT NULL AND erased_at IS NULL;
