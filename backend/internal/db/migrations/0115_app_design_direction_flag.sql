-- D439: app.design_direction is the app's switch for RYFT · Direction and its kill switch.
-- Ships dark at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('app.design_direction', true, 0)
ON CONFLICT (key) DO NOTHING;
