-- The rescore's sleep-base reconciliation (scoring.ReconcileLearnedBase, D340) decides once per scoring model: the
-- model version it ran for and its outcome, written in the statement that sets or resets the base. A retried or a
-- concurrent rescore of the same rollout reuses the decision instead of learning again from rows it scored itself
-- with the new base (Codex #311 r2). NULL: not reconciled yet. A later model version reconciles afresh.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS sleep_base_reconciled_model   text,
    ADD COLUMN IF NOT EXISTS sleep_base_reconciled_outcome text
        CHECK (sleep_base_reconciled_outcome IN ('applied', 'kept', 'insufficient', 'reset'));
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_sleep_base_reconciled_pair') THEN
        ALTER TABLE users ADD CONSTRAINT users_sleep_base_reconciled_pair
            CHECK ((sleep_base_reconciled_model IS NULL) = (sleep_base_reconciled_outcome IS NULL));
    END IF;
END $$;

-- scoring writes the decision with the base (0013's columns); it reads users through its table grant (0009).
GRANT UPDATE (sleep_base_reconciled_model, sleep_base_reconciled_outcome) ON users TO ryft_scoring;
