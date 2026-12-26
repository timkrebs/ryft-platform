-- Lands after 0124: Migrate applies every file not yet in schema_migrations, so 0123 runs on a database that has 0124.
-- D468 step 3b: the delivery state per connection and kind (GET /v1/me/connections, Connection.deliveries). The api
-- reads, per account, the latest non-dropped inbox row per (provider, kind) with its state and attempts (pending
-- versus processing), its received_at, and the newest processed_at. Column grants add up: with 0042 and 0067 the
-- api reads id, user_id, provider, state, received_at, kind, attempts and processed_at. payload, record_id,
-- payload_sha256, error, version, revision and consent_id stay unreadable; the api still writes nothing of the
-- inbox but hold_released_at (0124). RLS unchanged (provider_inbox_services covers ryft_api).
-- Locks: GRANT takes a brief lock on the catalog row of provider_inbox only; no scan, no rewrite. Idempotent.
-- Roll back (after the api no longer reads the columns):
-- REVOKE SELECT (kind, attempts, processed_at) ON public.provider_inbox FROM ryft_api;
SET LOCAL lock_timeout = '5s';

GRANT SELECT (kind, attempts, processed_at) ON public.provider_inbox TO ryft_api;
