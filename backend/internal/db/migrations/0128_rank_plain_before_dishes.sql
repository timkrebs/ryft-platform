-- D473: plain foods before prepared dishes, compound spellings, and an index-able narrow search.
--
-- Why. On the full BLS 4.0 import (2,050 of 7,140 foods are prepared dishes: BLS codes X… and
-- Y…), a dish outranked the first plain food in the top 10 for jogurt, joghurt, kaese and
-- spagetti; "haferflocken" found no plain oats in its top 5, because BLS spells the compound
-- "Hafer Flocken"; and a narrow multi-word query read no nutrition_names_* index (p95 26 ms on
-- the OFF batch), because the tsquery came from a CROSS JOINed CTE and one arm of the names OR
-- read f.food_type, so the OR was no restriction on food_names alone.
--
-- What changed against 0061's body (everything else is 0061's, character for character):
--  1. A food is a dish when it has a `bls` source whose external_id starts with X or Y: an
--     EXISTS on nutrition.food_sources (index nutrition_sources_food) on c.id in the final
--     ORDER BY, so once per candidate food (not per name row), and only for foods that are
--     neither lifted nor exact. The final ORDER BY gets a new FIRST key, then 0061's keys
--     follow unchanged (tier, favourite, recent, match, staple,
--     market, language, quality, completeness, lexical, fuzzy, id):
--       0  a staple-group member lifted to tiers 10/9/6/5 (BLS rows carry no group key, so
--          this keeps the staple ranking of 0059/0061 exactly), or match 7 (exact name, also
--          for a dish: "Broccoliauflauf" still finds itself first), or a plain food with a
--          real match (match >= 2)
--       1  a dish with a real match (match 2..6)
--       2  a plain food with a fuzzy-only match (match 1)
--       3  a dish with a fuzzy-only match
--     The brief's 3 levels had one fuzzy level for both; splitting it keeps "plain before dish"
--     also among fuzzy-only hits (a typo such as "brokkoli" reaches broccoli and broccoli dishes
--     only by trigram, where quality or completeness would otherwise decide). For a catalog
--     without BLS dishes the key is 0 exactly where 0061's tier is >= 2 and 2 exactly where it
--     is 1, so the order there is 0061's.
--     Favourites and recent use do NOT beat the dish demotion: they rank inside a key, as they
--     ranked inside a tier before. A favourite dish that matches only by prefix comes after
--     the plain foods with a real match; its exact name (match 7) still puts it in key 0.
--  2. Compound spelling: when length($1) >= 4, replace(n.normalized,' ','') equal to
--     replace($1,' ','') is match 7 ("haferflocken" = "hafer flocken"), and a compact prefix is
--     match 6. nutrition.Normalize already turns hyphens and all punctuation into one space, so
--     removing spaces is the whole compact form. It is also a new candidate arm, served by the
--     new expression index nutrition_names_compact. This is the only change in which foods
--     qualify, and it can raise an existing candidate's match to 6 or 7.
--  3. The narrow search. The tsqueries are written inline as expressions of $1, $2 and $6 (the
--     same expressions the `terms` CTE held; the CTE is gone). RETURN QUERY EXECUTE … USING
--     plans once with the values as constants, so they fold to constants. The names arms are
--     no longer one OR on a scan of food_names: a CTE `hits` is the UNION of one branch per arm,
--     each a plain index condition on food_names alone, giving the primary key
--     (food_id,source_id,language,label) of every name row that some arm reaches:
--       normalized LIKE $1||'%' (nutrition_names_prefix), normalized_brand LIKE $1||'%' (_brand),
--       document @@ the query (_document), normalized % $1 when length($1)>=3 (_trgm),
--       the compact LIKE when length($1)>=4 (_compact), and, when $6<>'': normalized=$6 and
--       normalized LIKE $6||'%' when length($6)>=3 (_prefix), document @@ the alternate when $6
--       has a space (_document).
--     A branch whose constant guard is false plans as nothing. UNION removes duplicates on the
--     key, so each name row appears once, as in 0061's single scan. candidates joins hits back
--     to food_names on that key and then to foods, and computes 0061's CASEs on those rows only:
--     on the BLS import the single scan spent ~100 ms evaluating trigram and tsquery filters on
--     all ~16k rows (CI run of PR #507). The alias arms lose their `f.food_type='generic'`; the
--     rule "a row that only an alias arm reaches must be a generic food" is a separate AND
--     condition: generic, or reached by a primary arm. With A = the primary arms (prefix,
--     brand, document, trigram), B = the alias arms, G = generic, C = compact: 0061 is
--     A OR (G AND B); this is (A OR C OR B) AND (G OR A OR C), the first factor being "the row
--     is in hits". With C false that is A OR (G AND B) again (A, B and G are never NULL: NOT
--     NULL columns, LIKE and @@ on non-null values; the alternate tsquery's NULL is guarded by
--     strpos as before). The match CASE keeps f.food_type='generic' on levels 3 and 2 as
--     before, and lexical is ts_rank with the same tsquery, so no match level, tie-break or
--     label choice moves (other than by C).
--     The function also runs with enable_seqscan off (a SET clause, so only for its own query;
--     it resets on return). On ~16k name rows a seq scan of food_names costs about as much as a
--     bitmap scan by the planner's model, which charges the trigram and tsquery tests like a
--     plain comparison; in fact they are what costs (~6 us a row). Every table the query reads
--     has an index for its access path (food_names: the five above and the primary key; foods:
--     its primary key; food_sources: nutrition_sources_food; meal_items:
--     nutrition_items_food_recent; food_favorites: its primary key), so the setting only
--     takes the seq-scan alternative away. Rollback of this part alone: a new migration with
--     ALTER FUNCTION nutrition.search_foods_v2(text,text,text,integer,integer,text) RESET enable_seqscan.
--     A later CREATE OR REPLACE of this function replaces its SET clauses: repeat SET enable_seqscan=off
--     there, or the setting is silently gone. Measured in CI (PR #507): narrow p95 76.7 ms on 0061,
--     81.7 ms on this body with seq scans allowed, 31.4 ms with them off; broad "milch" 53.5 → 25.3 ms.
--
-- The index. The migrate runner applies each file in one transaction (internal/db.migrateTo,
-- locked()), so CREATE INDEX CONCURRENTLY cannot run here. A plain CREATE INDEX IF NOT EXISTS
-- holds a SHARE lock on nutrition.food_names for the build: about 10^5 short text keys, a
-- second or two. Searches go on; every write to food_names waits for the build, the ETL's and
-- the API's own custom-food writes (POST of a custom food or recipe names it there), so those
-- requests stall for that time and then proceed. The runner's lock_timeout (5 s, internal/db)
-- bounds only this file's wait to GET the lock: if an open write transaction (an ETL batch, an
-- API write) holds food_names for longer, the CREATE INDEX fails with lock_not_available, the
-- whole file rolls back (function unchanged, no index), the migrate job fails before the
-- services roll, and a rerun applies it. While this file waits for the lock, new writers queue
-- behind it, so a stall of up to 5 s plus the build is the worst case for a custom-food write.
--
-- Same signature, result type and grants: an older API binary keeps calling it unchanged.
-- Rollback is a new migration that re-applies 0061's body (never an edit of 0061 or of this
-- file); it may leave nutrition_names_compact in place (0061 never reads it) or drop it.
CREATE INDEX IF NOT EXISTS nutrition_names_compact
    ON nutrition.food_names ((replace(normalized, ' ', '')) text_pattern_ops);

DO $$
DECLARE extension_schema text;
BEGIN
    SELECT n.nspname INTO STRICT extension_schema
    FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_trgm';
    EXECUTE replace($definition$
CREATE OR REPLACE FUNCTION nutrition.search_foods_v2(text,text,text,integer,integer,text)
RETURNS TABLE(id uuid,label text,brand text,food_type text,quality text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog SET enable_seqscan=off AS $search$
BEGIN
    RETURN QUERY EXECUTE $query$
WITH scope AS (SELECT nutrition.account() AS user_id), hits AS (
    -- One branch per names arm, each an index condition on food_names alone; UNION dedups the key.
    SELECT food_id,source_id,language,label FROM nutrition.food_names WHERE normalized LIKE $1::text || '%'
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names WHERE normalized_brand LIKE $1 || '%'
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names
    WHERE document @@ (plainto_tsquery('pg_catalog.simple',$1) ||
        plainto_tsquery(CASE split_part($2,'-',1) WHEN 'de' THEN 'pg_catalog.german'::regconfig
            WHEN 'en' THEN 'pg_catalog.english'::regconfig ELSE 'pg_catalog.simple'::regconfig END,$1))
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names
    WHERE length($1)>=3 AND normalized OPERATOR(@trgm@.%) $1
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names
    WHERE length($1)>=4 AND replace(normalized,' ','') LIKE replace($1,' ','') || '%'
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names WHERE $6::text<>'' AND normalized=$6
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names
    WHERE $6<>'' AND length($6)>=3 AND normalized LIKE $6 || '%'
    UNION
    SELECT food_id,source_id,language,label FROM nutrition.food_names
    WHERE $6<>'' AND strpos($6,' ')>0 AND document @@ (CASE WHEN strpos($6,' ')>0 THEN plainto_tsquery('pg_catalog.english',$6) ||
        plainto_tsquery('pg_catalog.german',$6) || plainto_tsquery('pg_catalog.simple',$6) END)
), candidates AS MATERIALIZED (
    SELECT DISTINCT ON (f.id) f.id,n.label,f.brand,f.food_type,f.quality,f.completeness,
           f.is_canonical_staple,f.canonical_group_key,f.food_form,
           CASE WHEN n.normalized=$1 OR (length($1)>=4 AND replace(n.normalized,' ','')=replace($1,' ','')) THEN 7
                WHEN n.normalized LIKE $1 || '%' OR
                    (length($1)>=4 AND replace(n.normalized,' ','') LIKE replace($1,' ','') || '%') THEN 6
                WHEN n.normalized_brand LIKE $1 || '%' THEN 5
                WHEN n.document @@ (plainto_tsquery('pg_catalog.simple',$1) ||
                    plainto_tsquery(CASE split_part($2,'-',1) WHEN 'de' THEN 'pg_catalog.german'::regconfig
                        WHEN 'en' THEN 'pg_catalog.english'::regconfig ELSE 'pg_catalog.simple'::regconfig END,$1)) THEN 4
                WHEN f.food_type='generic' AND $6<>'' AND n.normalized=$6 THEN 3
                WHEN f.food_type='generic' AND ((length($6)>=3 AND n.normalized LIKE $6 || '%') OR
                    (strpos($6,' ')>0 AND n.document @@ (CASE WHEN strpos($6,' ')>0 THEN plainto_tsquery('pg_catalog.english',$6) ||
                        plainto_tsquery('pg_catalog.german',$6) || plainto_tsquery('pg_catalog.simple',$6) END))) THEN 2
                ELSE 1 END AS match,
           CASE WHEN n.language=$2 THEN 2 WHEN n.language=split_part($2,'-',1) THEN 1 ELSE 0 END AS language_rank,
           NOT n.alias AS preferred_label,
           ts_rank(n.document,plainto_tsquery('pg_catalog.simple',$1) ||
               plainto_tsquery(CASE split_part($2,'-',1) WHEN 'de' THEN 'pg_catalog.german'::regconfig
                   WHEN 'en' THEN 'pg_catalog.english'::regconfig ELSE 'pg_catalog.simple'::regconfig END,$1)) AS lexical,
           @trgm@.similarity(n.normalized,$1) AS fuzzy,$3=ANY(f.markets) AS preferred_market,
           (f.is_canonical_staple AND translate(f.canonical_group_key,'_-','  ') IN ($1,$6)) AS group_match,
           (f.is_canonical_staple AND length($1)>=4 AND strpos($1,' ')=0 AND n.normalized LIKE $1 || '%') AS prefix_match
    FROM hits h
    JOIN nutrition.food_names n ON n.food_id=h.food_id AND n.source_id=h.source_id
        AND n.language=h.language AND n.label=h.label
    JOIN nutrition.foods f ON f.id=n.food_id CROSS JOIN scope
    WHERE f.status='active' AND scope.user_id IS NOT NULL
      AND (f.owner_user_id IS NULL OR f.owner_user_id=scope.user_id)
      -- A row that only an alias arm reaches must be a generic food (the 0061 rule, outside the names OR).
      AND (f.food_type='generic' OR n.normalized LIKE $1 || '%' OR n.normalized_brand LIKE $1 || '%'
           OR n.document @@ (plainto_tsquery('pg_catalog.simple',$1) ||
               plainto_tsquery(CASE split_part($2,'-',1) WHEN 'de' THEN 'pg_catalog.german'::regconfig
                   WHEN 'en' THEN 'pg_catalog.english'::regconfig ELSE 'pg_catalog.simple'::regconfig END,$1))
           OR (length($1)>=3 AND n.normalized OPERATOR(@trgm@.%) $1)
           OR (length($1)>=4 AND replace(n.normalized,' ','') LIKE replace($1,' ','') || '%'))
    ORDER BY f.id,match DESC,language_rank DESC,preferred_label DESC,lexical DESC,fuzzy DESC,n.label
), staple_groups AS (
    -- Broad: the query names the group, or is a single-word prefix of a staple that no staple
    -- matches exactly. An exact variant name (Vollmilch, Milch 1,5 Prozent) is specific.
    SELECT DISTINCT canonical_group_key FROM candidates WHERE group_match
       OR (prefix_match AND NOT EXISTS (SELECT FROM candidates e WHERE e.is_canonical_staple AND e.match=7))
), recent AS (
    SELECT i.food_id,count(*) AS uses,max(i.created_at) AS last_used
    FROM nutrition.meal_items i JOIN scope ON i.user_id=scope.user_id
    WHERE i.food_id IN (SELECT id FROM candidates) AND i.created_at>=statement_timestamp()-interval '90 days'
    GROUP BY i.food_id
)
SELECT c.id,c.label,c.brand,c.food_type,c.quality FROM candidates c CROSS JOIN scope
LEFT JOIN staple_groups USING (canonical_group_key)
LEFT JOIN nutrition.food_favorites fav ON fav.user_id=scope.user_id AND fav.food_id=c.id
LEFT JOIN recent ON recent.food_id=c.id
-- D473: plain before dishes first; favourites and recent rank inside a key, never across it.
-- The dish EXISTS (a BLS source coded X or Y) runs once per candidate food, and only when the
-- food is neither lifted nor exact: 0 + dish for a real match, 2 + dish for a fuzzy-only one.
ORDER BY CASE WHEN (staple_groups.canonical_group_key IS NOT NULL AND (c.is_canonical_staple OR c.food_form IS NOT NULL))
                   OR c.match=7 THEN 0
              ELSE CASE WHEN c.match>=2 THEN 0 ELSE 2 END +
                   (EXISTS (SELECT FROM nutrition.food_sources s WHERE s.food_id=c.id AND s.provider='bls'
                            AND left(s.external_id,1) IN ('X','Y')))::integer END,
    CASE WHEN staple_groups.canonical_group_key IS NOT NULL AND c.is_canonical_staple THEN 10
              WHEN staple_groups.canonical_group_key IS NOT NULL AND c.food_form IN ('whole','raw','whole_raw','whole_food') THEN 9
              WHEN c.match=7 THEN 7
              WHEN staple_groups.canonical_group_key IS NOT NULL AND c.food_form='cultivar' THEN 6
              WHEN staple_groups.canonical_group_key IS NOT NULL AND c.food_form IS NOT NULL THEN 5
              WHEN c.match>=4 THEN 4 WHEN c.match>=2 THEN 2 ELSE 1 END DESC,
    (fav.food_id IS NOT NULL) DESC, recent.uses DESC NULLS LAST, recent.last_used DESC NULLS LAST,
    c.match DESC,c.is_canonical_staple DESC,c.preferred_market DESC,c.language_rank DESC,
    CASE c.quality WHEN 'verified' THEN 3 WHEN 'source_reported' THEN 2 WHEN 'user_reported' THEN 1 ELSE 0 END DESC,
    c.completeness DESC,c.lexical DESC,c.fuzzy DESC,c.id
LIMIT least(greatest($4,0),51) OFFSET least(greatest($5,0),1000)
    $query$ USING $1,$2,$3,$4,$5,$6;
END;
$search$
    $definition$, '@trgm@', quote_ident(extension_schema));
END $$;
REVOKE ALL ON FUNCTION nutrition.search_foods_v2(text,text,text,integer,integer,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION nutrition.search_foods_v2(text,text,text,integer,integer,text) TO ryft_api;
