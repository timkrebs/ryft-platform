-- Today's strain target, sleep regularity, social jetlag and the athlete status switch (D331, D332).
-- Ships dark: enabled at 0 % with an empty allow-list. Preserve later operator changes.
INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ('today.recommendation', true, 0)
ON CONFLICT (key) DO NOTHING;
