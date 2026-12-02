-- The instant from which a plan's linear progression scores an attempt against the weight the plan showed (D349, the
-- architect's review of #305, finding 1). NextTargetKG replays every attempt of a plan exercise on each read; an attempt
-- that started before this instant keeps the rule it was shown under (compared with the unrounded target, the deload
-- 10 % off it), one from it on is compared with the shown, 2.5 kg-rounded weight. So no target a user has already seen
-- moves when the rule changes.
-- now() is stable, so the ADD gives every existing plan (built-ins included) the migration's one instant, as a fast
-- default (no rewrite). The default then becomes -infinity: a plan made later has no legacy attempts, even one
-- re-created or restored by import after its sessions (code review of the fix round). Server-only: never in the API,
-- never written by a handler, the import or the seed.
-- Additive. The revision before this one (the rollback target) never reads it; rollback leaves it.
-- The services' table-level grants on plans cover the new column (0011).
-- 0092: 0086 to 0090 are held by other open work, 0091 is on main; the migrator applies by set.
-- The migrator runs this in a transaction. Bound the wait for the lock on plans (D116).
SET LOCAL lock_timeout = '5s';

ALTER TABLE plans ADD COLUMN IF NOT EXISTS progression_as_shown_from timestamptz NOT NULL DEFAULT now();
ALTER TABLE plans ALTER COLUMN progression_as_shown_from SET DEFAULT '-infinity';
