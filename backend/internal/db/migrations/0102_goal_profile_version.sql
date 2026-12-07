-- D381: version each goal-profile write for conditional replacement and opt-out.
-- The table-level grants in 0047 already cover this column for ryft_api.
ALTER TABLE nutrition.user_goal_profiles
    ADD COLUMN version uuid NOT NULL DEFAULT gen_random_uuid();
