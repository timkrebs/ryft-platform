-- The owner's Garmin inventory check, part 1 (read only, as ryft_ingest). One account (psql variable uid, set on
-- stdin by check.sh, never an argument), local wake days 2026-12-24 .. 2026-12-30 in the account's zone. Every read
-- is bounded by the account and by those days' windows: sleep segments ending d-1 20:00 .. d 13:00, samples
-- starting in a day's span (d-1 20:00 .. d 20:00) or in its scoring window, deliveries received 24 .. 30 Dec.
-- Counts, yes/no and closed labels only: never a value, an id, a source name or a payload.
--
-- The night and its window are scoring's (backend/internal/scoring, model 2026.12.5 at c7fee8e4):
--   SplitDay: segments ending in NightWindow (d-1 20:00 .. d 13:00); DedupSleepSources: one source, the most
--   asleep time, then the most time, then the name in byte order; SplitNight: blocks split at a pause of 60 min,
--   the main block has the most sleep (SummarizeSleep, the first on a tie), another block ending at or after
--   10:00 is a morning nap; overnightWindow: night start - 1 h .. night end + 2 h, without a night 20:00 .. 13:00;
--   SamplesBetween: start_at >= from AND start_at < to.
-- A Garmin night summary (RMSSD, end after start, value > 0) belongs to the wake day of its end; its start is
-- checked against that day's window. Five-minute points (end = start) count one by one, by their start.
-- `unknown`: two or more sleep sources where one has in-bed data only (scoring ranks it by the union of its
-- in-bed intervals, not computed here): no window is guessed for that day.
\set VERBOSITY terse
\set SHOW_CONTEXT never
\pset footer off
BEGIN TRANSACTION READ ONLY;
SELECT current_setting('transaction_read_only') AS read_only;

\echo '-- per wake day and source: night, HRV by method, respiration, SpO2 (counts; win_* = inside the scoring window)'
WITH u AS (
  SELECT id, tz FROM public.users WHERE id = :'uid'::uuid
), d AS (
  SELECT g.day::date AS day,
         ((g.day::date - 1) + time '20:00') AT TIME ZONE u.tz AS night_from,
         (g.day::date + time '10:00') AT TIME ZONE u.tz AS nap_from,
         (g.day::date + time '13:00') AT TIME ZONE u.tz AS night_to,
         (g.day::date + time '20:00') AT TIME ZONE u.tz AS day_to
  FROM u CROSS JOIN generate_series(date '2026-12-24', date '2026-12-30', interval '1 day') AS g(day)
), seg AS (
  SELECT d.day, d.nap_from, x.source, x.stage, x.start_at, x.end_at,
         CASE WHEN x.origin = 'direct' AND x.vendor = 'garmin' THEN 'garmin-direct'
              WHEN x.origin IS DISTINCT FROM 'direct' THEN 'apple-health' ELSE 'other-direct' END AS class,
         extract(epoch FROM x.end_at - x.start_at) AS secs,
         round(extract(epoch FROM x.end_at - x.start_at) / 60) AS mins
  FROM d JOIN public.sleep_segments x
    ON x.user_id = (SELECT id FROM u) AND x.end_at >= d.night_from AND x.end_at < d.night_to
), src AS (
  SELECT day, source,
         coalesce(sum(secs) FILTER (WHERE secs > 0 AND stage IN ('deep', 'rem', 'core', 'asleep')), 0) AS asleep,
         coalesce(sum(secs) FILTER (WHERE secs > 0), 0) AS total,
         bool_or(secs > 0 AND stage = 'inbed') AS has_inbed
  FROM seg GROUP BY day, source
), src_n AS (
  SELECT day, count(*) AS n, bool_or(asleep = 0 AND has_inbed) AS inbed_only
  FROM src GROUP BY day
), win_src AS (
  SELECT DISTINCT ON (day) day, source
  FROM src ORDER BY day, asleep DESC, total DESC, source COLLATE "C" ASC
), wseg AS (
  SELECT s.*,
         max(s.end_at) OVER (PARTITION BY s.day ORDER BY s.start_at, s.end_at
                             ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev_end
  FROM seg s JOIN win_src w ON w.day = s.day AND w.source = s.source
), bseg AS (
  SELECT *, sum(CASE WHEN prev_end IS NULL OR start_at - prev_end >= interval '60 minutes' THEN 1 ELSE 0 END)
              OVER (PARTITION BY day ORDER BY start_at, end_at ROWS UNBOUNDED PRECEDING) AS block
  FROM wseg
), blk AS (
  SELECT day, block, max(end_at) AS block_end, min(nap_from) AS nap_from,
         coalesce(sum(mins) FILTER (WHERE mins > 0 AND stage IN ('deep', 'rem', 'core', 'asleep')), 0) AS asleep_min,
         coalesce(sum(mins) FILTER (WHERE mins > 0 AND stage = 'inbed'), 0) AS inbed_min
  FROM bseg GROUP BY day, block
), main AS (
  SELECT DISTINCT ON (day) day, block
  FROM blk
  ORDER BY day, (CASE WHEN asleep_min = 0 AND inbed_min > 0 THEN floor(inbed_min * 0.9) ELSE asleep_min END) DESC, block
), night AS (
  SELECT b.day, min(b.start_at) FILTER (WHERE b.mins > 0) AS start_at, max(b.end_at) FILTER (WHERE b.mins > 0) AS end_at,
         min(b.class) AS class
  FROM bseg b JOIN blk k ON k.day = b.day AND k.block = b.block JOIN main m ON m.day = b.day
  WHERE k.block = m.block OR k.block_end < k.nap_from
  GROUP BY b.day
), w AS (
  SELECT d.*,
         CASE WHEN n.n >= 2 AND n.inbed_only THEN 'unknown'
              WHEN nt.start_at IS NULL THEN 'fallback' ELSE 'sleep' END AS kind,
         CASE WHEN n.n >= 2 AND n.inbed_only THEN 'unknown'
              WHEN nt.start_at IS NULL THEN 'none' ELSE nt.class END AS night_source,
         coalesce(nt.start_at - interval '1 hour', d.night_from) AS w_from,
         coalesce(nt.end_at + interval '2 hours', d.night_to) AS w_to
  FROM d LEFT JOIN src_n n ON n.day = d.day LEFT JOIN night nt ON nt.day = d.day
), smp AS (
  SELECT x.type, x.start_at, x.end_at,
         CASE WHEN x.origin = 'direct' AND x.vendor = 'garmin' THEN 'garmin-direct'
              WHEN x.origin IS DISTINCT FROM 'direct' THEN 'apple-health' ELSE 'other-direct' END AS class,
         (x.type = 'hrv_rmssd' AND x.origin = 'direct' AND x.vendor = 'garmin'
          AND x.end_at > x.start_at AND x.value > 0) AS summary,
         (x.end_at = x.start_at) AS point
  FROM public.samples x
  WHERE x.user_id = (SELECT id FROM u)
    AND x.type IN ('hrv_rmssd', 'hrv_sdnn', 'respiratory_rate', 'spo2')
    AND (EXISTS (SELECT 1 FROM w WHERE x.start_at >= least(w.night_from, w.w_from) AND x.start_at < w.day_to)
         OR EXISTS (SELECT 1 FROM w WHERE x.end_at >= w.night_from AND x.end_at < w.day_to))
), cell AS (
  SELECT w.day, w.kind, w.night_source, c.class, s.type, s.summary, s.point,
         -- the wake day the sample is stored on: a summary by its end, everything else by its start
         CASE WHEN s.summary THEN s.end_at >= w.night_from AND s.end_at < w.day_to
              ELSE s.start_at >= w.night_from AND s.start_at < w.day_to END AS on_day,
         (s.start_at >= w.w_from AND s.start_at < w.w_to) AS in_win
  FROM w CROSS JOIN (VALUES ('garmin-direct'), ('apple-health')) AS c(class)
  LEFT JOIN smp s ON s.class = c.class
)
SELECT day AS wake_day, class AS source, kind AS window, min(night_source) AS night_source,
       CASE WHEN count(*) FILTER (WHERE on_day AND type = 'hrv_rmssd') > 0 THEN 'yes' ELSE 'no' END AS rmssd,
       count(*) FILTER (WHERE on_day AND type = 'hrv_rmssd') AS rmssd_n,
       CASE WHEN class = 'apple-health' THEN 'n/a'
            ELSE (count(*) FILTER (WHERE on_day AND summary))::text END AS summary_n,
       CASE WHEN class = 'apple-health' THEN 'n/a' WHEN kind = 'unknown' THEN 'unknown'
            ELSE (count(*) FILTER (WHERE on_day AND summary AND in_win))::text END AS summary_in_win_n,
       count(*) FILTER (WHERE on_day AND type = 'hrv_rmssd' AND point) AS rmssd_points_n,
       CASE WHEN count(*) FILTER (WHERE on_day AND type = 'hrv_sdnn') > 0 THEN 'yes' ELSE 'no' END AS sdnn,
       count(*) FILTER (WHERE on_day AND type = 'hrv_sdnn') AS sdnn_n,
       count(*) FILTER (WHERE on_day AND type = 'respiratory_rate') AS resp_n,
       count(*) FILTER (WHERE on_day AND type = 'spo2') AS spo2_n,
       CASE WHEN kind = 'unknown' THEN 'unknown'
            ELSE (count(*) FILTER (WHERE in_win AND type = 'hrv_rmssd' AND NOT summary))::text END AS win_rmssd_points_n,
       CASE WHEN kind = 'unknown' THEN 'unknown'
            ELSE (count(*) FILTER (WHERE in_win AND type = 'hrv_sdnn'))::text END AS win_sdnn_n,
       CASE WHEN kind = 'unknown' THEN 'unknown'
            ELSE (count(*) FILTER (WHERE in_win AND type = 'respiratory_rate'))::text END AS win_resp_n,
       CASE WHEN kind = 'unknown' THEN 'unknown'
            ELSE (count(*) FILTER (WHERE in_win AND type = 'spo2'))::text END AS win_spo2_n
FROM cell
GROUP BY day, class, kind
ORDER BY day, class;

\echo '-- Garmin deliveries by ARRIVAL day (local receipt date, not the wake day), kind and state (counts)'
WITH u AS (
  SELECT id, tz FROM public.users WHERE id = :'uid'::uuid
), a AS (
  SELECT g.day::date AS day, k.kind,
         (g.day::date + time '00:00') AT TIME ZONE u.tz AS from_at,
         (g.day::date + 1 + time '00:00') AT TIME ZONE u.tz AS to_at
  FROM u CROSS JOIN generate_series(date '2026-12-24', date '2026-12-30', interval '1 day') AS g(day)
  CROSS JOIN (VALUES ('sleep'), ('hrv')) AS k(kind)
)
SELECT a.day AS arrival_day, a.kind,
       count(i.kind) AS received_n,
       count(i.kind) FILTER (WHERE i.state = 'pending') AS pending_n,
       count(i.kind) FILTER (WHERE i.state = 'held') AS held_n,
       count(i.kind) FILTER (WHERE i.state = 'processed') AS processed_n,
       count(i.kind) FILTER (WHERE i.state = 'dropped') AS dropped_n,
       count(i.kind) FILTER (WHERE i.state = 'failed' AND i.error = 'parse') AS failed_parse_n,
       count(i.kind) FILTER (WHERE i.state = 'failed' AND i.error = 'expired') AS failed_expired_n,
       count(i.kind) FILTER (WHERE i.state = 'failed' AND i.error IS DISTINCT FROM 'parse'
                             AND i.error IS DISTINCT FROM 'expired') AS failed_other_n
FROM a LEFT JOIN public.provider_inbox i
  ON i.provider = 'garmin' AND i.user_id = (SELECT id FROM u) AND i.kind = a.kind
 AND i.received_at >= a.from_at AND i.received_at < a.to_at
GROUP BY a.day, a.kind
ORDER BY a.day, a.kind;

ROLLBACK;
