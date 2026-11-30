-- D327: the iat of the access token that registered the binding. One account at
-- a time is signed in on an install, so a registration whose token is older than
-- another account's binding of the same install or token was sent before its
-- account signed out there, and is ignored. NULL: unknown (apikey mode, a
-- binding from before this migration or from an older revision), never ordered.
-- A nullable column without a default is a catalog change: the ACCESS EXCLUSIVE
-- lock is held for an instant, in its own file so 0079's build does not hold it.
ALTER TABLE push_tokens ADD COLUMN IF NOT EXISTS auth_iat timestamptz;
