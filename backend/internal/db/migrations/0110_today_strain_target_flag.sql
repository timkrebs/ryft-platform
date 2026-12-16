-- D433: DailyScore.strain_target has its own per-account gate.
-- Ships dark at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('today.strain_target', true, 0)
ON CONFLICT (key) DO NOTHING;
