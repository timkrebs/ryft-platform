-- D381: version each goal-profile write for conditional replacement and opt-out.
-- The table-level grants in 0047 already cover this column for ryft_api.
ALTER TABLE nutrition.user_goal_profiles
    ADD COLUMN version uuid NOT NULL DEFAULT gen_random_uuid();

-- Rotate on every settings replacement, including identical writes by older API revisions.
-- The trigger runs under the writer's existing table access and RLS policy without another grant.
CREATE FUNCTION nutrition.rotate_goal_profile_version() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    NEW.version := gen_random_uuid();
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION nutrition.rotate_goal_profile_version() FROM PUBLIC;
CREATE TRIGGER rotate_goal_profile_version BEFORE UPDATE OF settings ON nutrition.user_goal_profiles
FOR EACH ROW EXECUTE FUNCTION nutrition.rotate_goal_profile_version();
