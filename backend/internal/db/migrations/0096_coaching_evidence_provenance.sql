-- Provenance for two numbers coaching learns from (#314 Codex r1, D375).
--
-- 1. The learned caffeine half-life and its watermark (nutrition.n2r_profiles, 0046) record the N2R version whose
--    verified exposures tuned them. NULL: learned by an older version from pairs that may be partial subtotals. The
--    API reads a calibration only when its version is in the verified list and otherwise starts from the prior, so
--    the live tick no longer inherits legacy learning, and the old code (which never writes this column) cannot
--    stamp a value it tuned during the rollout as verified. ryft_api reads and writes it through its table grant (0046).
ALTER TABLE nutrition.n2r_profiles
    ADD COLUMN IF NOT EXISTS calibration_version text;

-- 2. Whether a workout's stored strain was measured from heart rate (a sampled curve or the workout's average) or
--    is the zero scoring writes when there is none. NULL: scored before this column, read by the older rule (a stored
--    zero counts as measured only with an average heart rate on the row). scoring writes it with the strain.
ALTER TABLE workouts
    ADD COLUMN IF NOT EXISTS strain_measured boolean;

GRANT UPDATE (strain_measured) ON workouts TO ryft_scoring;
