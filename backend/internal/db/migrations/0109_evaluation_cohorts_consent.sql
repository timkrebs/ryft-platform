-- Keep this list in sync with model.NutritionPilotPolicyVersions() (D432).
CREATE OR REPLACE FUNCTION nutrition.nutrition_pilot_policy_versions() RETURNS text[]
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog AS $$
    SELECT ARRAY['2026-12-17']::text[]
$$;
REVOKE ALL ON FUNCTION nutrition.nutrition_pilot_policy_versions() FROM PUBLIC;

-- D432: callers on older API revisions omit the policy. DEFAULT NULL and STRICT
-- give them an empty set during rollout and rollback.
DROP FUNCTION IF EXISTS nutrition.evaluation_cohorts(date);
CREATE OR REPLACE FUNCTION nutrition.evaluation_cohorts(since date, serving_policy text DEFAULT NULL)
RETURNS TABLE(dimension text,cohort text,accounts bigint,predictions bigint,mae double precision,bias double precision,
    mape double precision,hrv_correlation double precision,brier double precision,attribution_precision double precision,recovery double precision)
LANGUAGE sql STABLE STRICT SECURITY DEFINER SET search_path=pg_catalog AS $$
    WITH expanded AS (
        SELECT e.*,c.dimension,c.cohort,
            e.n2r_score-avg(e.n2r_score) FILTER(WHERE e.hrv_delta IS NOT NULL) OVER subject AS score_centered,
            e.hrv_delta-avg(e.hrv_delta) FILTER(WHERE e.n2r_score IS NOT NULL) OVER subject AS hrv_centered,
            count(*) FILTER(WHERE e.n2r_score IS NOT NULL AND e.hrv_delta IS NOT NULL) OVER subject AS paired
        FROM nutrition.model_evaluation_logs e
        JOIN public.feature_flags f ON f.key='nutrition.enabled' AND f.enabled
        CROSS JOIN LATERAL (VALUES ('all','all'),('goal',e.goal),('wearable',e.workout_source),('sport',e.sport),('model',e.model_version)) c(dimension,cohort)
        WHERE e.day>=greatest(since,current_date-90)
          -- flags.Bucket: the first four SHA-256 bytes as an unsigned big-endian integer.
          AND (e.user_id=ANY(f.allow_user_ids) OR
               ('x' || substr(encode(sha256(convert_to(f.key || ':' || e.user_id::text, 'UTF8')), 'hex'), 1, 8))::bit(32)::bigint % 100 < f.rollout_pct)
          AND serving_policy = ANY(nutrition.nutrition_pilot_policy_versions())
          -- Match currentConsentSQL: compare the version only after selecting the current grant.
          AND serving_policy=(
              SELECT g.policy_version FROM public.consents g
              WHERE g.user_id=e.user_id AND g.kind='health_processing' AND g.revoked_at IS NULL
              ORDER BY g.granted_at DESC,g.id DESC LIMIT 1)
        WINDOW subject AS (PARTITION BY e.user_id,c.dimension,c.cohort)
    )
    SELECT e.dimension,e.cohort,count(DISTINCT e.user_id),count(*),
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE energy_bias IS NOT NULL)>=10 THEN avg(abs(energy_bias)) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE energy_bias IS NOT NULL)>=10 THEN avg(energy_bias) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE weight_ape IS NOT NULL)>=10 THEN avg(weight_ape) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE paired>=3 AND n2r_score IS NOT NULL AND hrv_delta IS NOT NULL)>=10
             THEN corr(score_centered,hrv_centered) FILTER(WHERE paired>=3) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE red_probability IS NOT NULL AND red_outcome IS NOT NULL)>=10
             THEN avg(power(red_probability-red_outcome::integer,2)) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE confounder_attributed AND reported_confounder IS NOT NULL)>=10
             THEN avg(reported_confounder::integer) FILTER(WHERE confounder_attributed) END,
        CASE WHEN count(DISTINCT e.user_id) FILTER(WHERE intervention_recovered IS NOT NULL)>=10
             THEN avg(intervention_recovered::integer) END
    FROM expanded e
    GROUP BY e.dimension,e.cohort HAVING count(DISTINCT e.user_id)>=10 ORDER BY e.dimension,e.cohort
$$;
REVOKE ALL ON FUNCTION nutrition.evaluation_cohorts(date,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.evaluation_cohorts(date,text) TO ryft_api;
