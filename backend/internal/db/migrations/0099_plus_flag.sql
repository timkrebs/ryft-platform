-- RYFT Plus (D362): the purchase surface and app purchase routes.
-- Ships dark: enabled at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('plus.enabled', true, 0)
ON CONFLICT (key) DO NOTHING;
