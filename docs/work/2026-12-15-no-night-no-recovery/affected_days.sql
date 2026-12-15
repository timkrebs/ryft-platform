-- D434: how many recent days were scored with a recovery although they had no night, and how many
-- carry a resting HR from the day before. Read-only, aggregates only: no user id, no day, no value.
-- Run it as the owner against production (a read-only role is enough), before the 2026.12.4 rescore,
-- and again after it: then days_scored_without_night counts only rows not rescored yet, and
-- rescored_days_marked_no_night the days the new model left without a recovery.
--
-- "No night" as scoring.HasNight reads it from the stored row: no sleep segment of the night
-- (details.sleep_start is set exactly when there is one, awake or in-bed-only included), no
-- overnight HRV and no overnight breathing rate.
BEGIN TRANSACTION READ ONLY;

SELECT
  count(*) FILTER (WHERE no_night AND recovery IS NOT NULL)                     AS days_scored_without_night,
  count(DISTINCT user_id) FILTER (WHERE no_night AND recovery IS NOT NULL)      AS accounts_scored_without_night,
  count(*) FILTER (WHERE no_night AND recovery IS NOT NULL AND recovery < 34)   AS of_them_red,
  count(*) FILTER (WHERE rhr_carried)                                           AS days_with_carried_rhr,
  count(DISTINCT user_id) FILTER (WHERE rhr_carried)                            AS accounts_with_carried_rhr,
  count(*) FILTER (WHERE model_version = '2026.12.4' AND no_night_key)          AS rescored_days_marked_no_night,
  count(*)                                                                      AS days_in_window,
  count(DISTINCT user_id)                                                       AS accounts_in_window
FROM (
  SELECT user_id, recovery, model_version,
         details->>'sleep_start' IS NULL AND COALESCE(hrv_ms, 0) <= 0 AND COALESCE(resp_rate, 0) <= 0 AS no_night,
         COALESCE(details->>'rhr_carried' = 'true', false)                                AS rhr_carried,
         COALESCE(details->>'no_night' = 'true', false)                                   AS no_night_key
  FROM daily_scores
  WHERE day >= current_date - 30
) d;

ROLLBACK;
