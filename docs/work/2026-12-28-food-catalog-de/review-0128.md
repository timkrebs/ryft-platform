# Review log — migration 0128 (food search ranking)

| # | Source | Finding | Owner | State |
|---|---|---|---|---|
| R1 | code-reviewer | test may pass vacuously (no dish floor) and never proves 0128 fixed it: require ≥1,000 dish codes, assert before < after plain-first count, before plan has no names index | database-engineer | fixed (the 0061 plan assertion was dropped by the lead: it is logged only, since the planner may pick an index on the small BLS table) |
| R2 | code-reviewer | `dish` EXISTS runs per name row before DISTINCT ON: move to outer query (once per candidate), log a broad p95 | database-engineer | fixed |
| R3 | code-reviewer | collides with #505 in ci.yml/ARCHITECTURE.md: fold to one step after the first merges | lead (after #505) | deferred |
| N1 | code-reviewer | test dish rule: bool_or over all BLS sources | database-engineer | fixed |
| N2 | code-reviewer | superuser test skips ryft_api grant/RLS | — | accepted (grant unchanged) |
| N3 | code-reviewer | header: API custom-food writes also wait for the index build | database-engineer | fixed |
| CI1 | CI round 1 | narrow search still seq-scanned (110→122 ms): UNION row source + enable_seqscan=off | database-engineer | fixed (round 2: 76.7→31.4 ms) |
| R4 | re-review | nutrition_performance_test explains the inner query without the function's SET clauses | lead | fixed |
| R5 | re-review | header: a later CREATE OR REPLACE drops enable_seqscan | lead | fixed |
| R6 | re-review | timing assertion not fully deterministic (~2.4× margin) | — | accepted |
| N4 | code-reviewer | index check weak (any names index in any run) | database-engineer | fixed (median run's plan) |
