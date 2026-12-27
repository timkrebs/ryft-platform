-- A random value per sign-in and installation. NULL identifies legacy clients.
-- Existing table privileges cover api writes and notify reads (0015).
-- Keep the nullable column on rollback. Upgrade notify before api and iOS.
SET LOCAL lock_timeout = '2s';
ALTER TABLE public.push_tokens ADD COLUMN push_nonce uuid;
