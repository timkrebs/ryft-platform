-- Provenance for two numbers coaching learns from (#314 Codex r1, D375).
--
-- 1. The learned caffeine half-life and its watermark (nutrition.n2r_profiles, 0046) record the N2R version whose
--    verified exposures tuned them. NULL: learned by an older version from pairs that may be partial subtotals. The
--    API reads a calibration only when its version is in the verified list and otherwise starts from the prior, so
--    the live tick no longer inherits legacy learning. The stamp alone cannot tell that during a rollout: an old pod
--    that tunes a row a new pod already stamped writes the half-life and the watermark and leaves the stamp.
--    calibration_verified_through is the watermark the stamping write set. The API honours the calibration only when
--    the stamp is verified AND calibration_verified_through equals last_calibrated_day; the old code only tunes when
--    it moves the watermark forward, so any old write breaks the match and the row reads as the prior until a new
--    pod tunes it again. ryft_api reads and writes both columns through its table grant (0046).
ALTER TABLE nutrition.n2r_profiles
    ADD COLUMN IF NOT EXISTS calibration_version text,
    ADD COLUMN IF NOT EXISTS calibration_verified_through date;

COMMENT ON COLUMN nutrition.n2r_profiles.calibration_verified_through IS
    'last_calibrated_day as the verified tuner (calibration_version) wrote it; a different last_calibrated_day means an older writer moved the watermark since, and the calibration is not read as verified.';

-- 2. Whether a workout's stored strain was measured from heart rate (a sampled curve or the workout's average) or
--    is the zero scoring writes when there is none. NULL: scored before this column, read by the older rule (a stored
--    zero counts as measured only with an average heart rate on the row). scoring writes it with the strain.
ALTER TABLE workouts
    ADD COLUMN IF NOT EXISTS strain_measured boolean;

GRANT UPDATE (strain_measured) ON workouts TO ryft_scoring;
