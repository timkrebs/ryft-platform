-- RFT-216. Run this SELECT in the Supabase SQL editor. Only aggregate counts
-- leave the query. A local day is an account/date pair. For each shape, count
-- the later-created row once regardless of how many earlier rows it matches.
WITH RECURSIVE visible AS NOT MATERIALIZED (
    SELECT w.user_id, w.id, w.start_at, w.end_at, w.activity, w.source, w.distance_m, w.created_at,
           (w.start_at AT TIME ZONE u.tz)::date AS local_day
    FROM public.workouts w
    JOIN public.users u ON u.id = w.user_id
    WHERE w.source <> 'ryft-session'
      AND NOT EXISTS (SELECT 1 FROM public.deleted_users d WHERE d.id = w.user_id)
      AND NOT EXISTS (
          SELECT 1 FROM public.workouts p
          WHERE p.user_id = w.user_id AND p.id = w.duplicate_of AND p.duplicate_of IS NULL
      )
), pairs AS (
    SELECT a.user_id, a.id AS a_id, b.id AS b_id, a.local_day, b.local_day AS b_day,
           CASE WHEN (a.created_at, a.id) < (b.created_at, b.id) THEN b.id ELSE a.id END AS newer_id,
           CASE WHEN (a.created_at, a.id) < (b.created_at, b.id) THEN b.local_day ELSE a.local_day END AS newer_day,
           greatest(a.created_at, b.created_at) AS newer_created,
           a.source = b.source AS same_source, a.activity = b.activity AS same_activity,
           a.activity = 'other' OR b.activity = 'other' AS either_other,
           b.start_at - a.start_at <= interval '120 seconds'
               AND a.end_at - b.end_at BETWEEN interval '-120 seconds' AND interval '120 seconds' AS close_ends,
           b.start_at - a.start_at <= interval '1 second'
               AND a.end_at - b.end_at BETWEEN interval '-1 second' AND interval '1 second'
               AND (abs(a.distance_m - b.distance_m) <= 1.0 OR (a.distance_m IS NULL AND b.distance_m IS NULL)) AS fingerprint,
           least(a.end_at, b.end_at) - b.start_at AS overlap,
           least(a.end_at - a.start_at, b.end_at - b.start_at) AS shorter,
           b.start_at - a.end_at AS gap
    FROM visible a
    JOIN visible b ON b.user_id = a.user_id
        AND b.start_at >= a.start_at AND (a.start_at, a.id) < (b.start_at, b.id)
        AND b.start_at <= a.end_at + interval '120 seconds'
), classified AS (
    SELECT *,
        CASE
            WHEN same_source AND same_activity AND close_ends AND 2 * overlap >= shorter
                THEN CASE WHEN fingerprint THEN 'same_source_fingerprint' ELSE 'same_source_ambiguous' END
            WHEN same_source AND same_activity AND NOT close_ends AND overlap > interval '0'
                 AND 2 * overlap >= shorter THEN 'same_source_outside_120s'
            WHEN same_source AND NOT same_activity AND overlap > interval '0'
                THEN 'same_source_other_activity'
            WHEN NOT same_source AND (same_activity OR either_other) AND shorter > interval '0'
                 AND 5 * overlap >= 4 * shorter THEN 'cross_source_not_hidden'
            WHEN same_source AND same_activity AND gap BETWEEN interval '0' AND interval '120 seconds'
                THEN 'back_to_back_parts'
        END AS shape
    FROM pairs
), extras AS (
    SELECT shape, user_id, newer_id, newer_day,
        CASE WHEN shape = 'same_source_fingerprint' THEN
            CASE WHEN newer_created < timestamptz '2026-11-05 00:00:00+00' THEN 'before' ELSE 'after' END
        ELSE '' END AS period
    FROM classified
    WHERE shape IS NOT NULL
), shapes(shape, period) AS (
    VALUES ('same_source_fingerprint', 'before'), ('same_source_fingerprint', 'after'),
           ('same_source_ambiguous', ''),
           ('same_source_outside_120s', ''), ('same_source_other_activity', ''),
           ('cross_source_not_hidden', ''), ('back_to_back_parts', '')
), candidate_pairs AS (
    -- For the maximum, group D146 and D147 candidates whose starts share a local day.
    SELECT user_id, a_id, b_id FROM classified
    WHERE local_day = b_day AND shape IN ('same_source_fingerprint', 'same_source_ambiguous', 'cross_source_not_hidden')
), edges AS (
    SELECT user_id, a_id AS src, b_id AS dst FROM candidate_pairs
    UNION ALL
    SELECT user_id, b_id, a_id FROM candidate_pairs
), reachable(user_id, root, id) AS (
    SELECT user_id, src, src FROM edges
    UNION
    SELECT r.user_id, r.root, e.dst
    FROM reachable r JOIN edges e ON e.user_id = r.user_id AND e.src = r.id
), group_sizes AS (
    SELECT count(*) AS copies FROM reachable GROUP BY user_id, root
)
SELECT s.shape, s.period, count(DISTINCT e.user_id) AS accounts,
       count(DISTINCT (e.user_id, e.newer_day)) FILTER (WHERE e.user_id IS NOT NULL) AS local_days,
       count(DISTINCT (e.user_id, e.newer_id)) FILTER (WHERE e.user_id IS NOT NULL) AS extra_copies,
       0::bigint AS max_visible_copies
FROM shapes s
LEFT JOIN extras e ON e.shape = s.shape AND e.period = s.period
GROUP BY s.shape, s.period
UNION ALL
SELECT 'largest_visible_copy_group', '', 0, 0, 0,
       coalesce(max(copies), CASE WHEN EXISTS (SELECT 1 FROM visible) THEN 1 ELSE 0 END)
FROM group_sizes
ORDER BY shape, period;
