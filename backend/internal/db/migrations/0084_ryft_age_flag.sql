-- RYFT Age (D336): GET /v1/age and every read and write of ryft_age_weeks.
-- Ships dark: enabled at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('age.enabled', true, 0)
ON CONFLICT (key) DO NOTHING;
