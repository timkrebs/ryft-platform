-- The account's RYFT Age erase revision (D348, the architect's review of #303, item 2). Under lockApply, PATCH /v1/me
-- advances it in every transaction that erases the account's weekly rows (store.eraseAgeAfterProfileChange). GET /v1/age
-- reads it with the profile in its snapshot, and the save writes weeks only while it still stands under the lock
-- (store.SaveRyftAgeWeeks): a series of PATCHes that ends on the profile the read saw (a weight set, the Apple Health
-- weight deleted, the weight cleared) erased twice, and the read's weeks must not come back. A counter, no health value.
-- Additive: a constant default, no rewrite (as 0073). The revision before this one never reads it; rollback leaves it.
-- The services' table-level grants on users cover the new column (0009).
-- 0091: 0086 to 0090 are held by other open work; the migrator applies by set.
-- The migrator runs this in a transaction. Bound the wait for the lock on users (D116).
SET LOCAL lock_timeout = '5s';

ALTER TABLE users ADD COLUMN IF NOT EXISTS age_rev bigint NOT NULL DEFAULT 0;
