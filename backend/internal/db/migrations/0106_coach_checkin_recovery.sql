-- D423: recompute retained check-in recovery for recommendations without
-- Nutrition-to-Recovery. The notification role reads the report and history
-- in its existing snapshot under the policies from 0100.
GRANT SELECT (sleep_base_source) ON public.users TO ryft_notify;
GRANT SELECT (bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,perceived_freshness,components)
    ON public.recovery_checkins TO ryft_notify;
