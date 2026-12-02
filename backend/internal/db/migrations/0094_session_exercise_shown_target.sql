-- The target the app displayed during a session, for progression on read.
-- The table grants and RLS policies from 0011 cover this column.
ALTER TABLE session_exercises
    ADD COLUMN shown_target_kg numeric CHECK (shown_target_kg > 0 AND shown_target_kg <= 500);
