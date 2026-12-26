-- D469: ingest upserts identity fields and refreshes last_seen_at (store.EnsureUser).
-- Keep SELECT for the account gates and row locks. New fields require an explicit grant.
-- Rollback in a new migration: GRANT INSERT, UPDATE ON public.users TO ryft_ingest;
SET LOCAL lock_timeout = '2s';

REVOKE INSERT, UPDATE ON public.users FROM ryft_ingest;
GRANT INSERT (id, name, email, provider, last_seen_at),
      UPDATE (name, email, provider, last_seen_at)
ON public.users TO ryft_ingest;
