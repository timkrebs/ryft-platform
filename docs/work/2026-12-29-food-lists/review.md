# Review, round 1 (2026-12-29)

## code-reviewer: no blockers
- **Should fix (CR1).** The cursor is base64 of (µs eating time, food ID) plus a non-secret tag. It travels in the URL query, and Google's request log keeps full URLs: diary data in GCP logs. Fix: seal it, update D476/API.md.
- Nit CR2: API.md says market "two capital letters … else 422", but the server is case-insensitive (and lower-cases language); `limit=+5` is accepted by Atoi.
- Nit CR3: "two pages never repeat or skip a food when nothing changes" is not strictly true: the 90-day window moves with time.
- Nit CR4: `FoodListQuery` registered in contractTypes without JSON tags: a PascalCase snapshot of a query string. Drop it.
- Nit CR5: the measured test's Seq Scan check errors 41 times on one bad plan; check once.
- Nit CR6: the API.md example cursor decodes to text `recent`; generate a real-looking one.
- Checked sound: SQL types/NULL keyset, µs round-trip, fixtures vs constraints, ordering assertions, RLS, plan choice, handler 422/404, numbers.

## security-privacy-reviewer: no blockers, no privacy-policy change
- **Should fix (SP1)** = CR1: the cursor holds a µs eating time readable by a base64 decode, against D476 §5/API.md "no eating times"; the URL reaches Google's request log with the IP. Fix: seal with `internal/sealed`, or document.
- **Should fix (SP2).** The tag is not secret: anyone knowing a user ID can build a valid cursor. Harmless (RLS scopes rows); sealing fixes it.
- Nit SP3: D476 §7 should say the lists follow D442 (erase after withdrawal) when it lands.
- Nit SP4: the window uses created_at, a re-saved meal restarts it (behaviour, not privacy).
- Nit SP5: 0133's 2 s SHARE lock is documented; fine.
- Verified sound: tenant isolation, input limits, gates, logging, `plain` launch control, no diary side channel.

## Lead's calls
- CR1/SP1/SP2: fixed differently: the cursor now holds only an offset (version, kind, offset, tag; 14 bytes), no
  time and no food ID, so there is nothing to seal and no key dependency (D476 §6).
- CR2, CR3, CR5, CR6, SP3: fixed (API.md wording, example cursor and error text, one Seq Scan check, D476 §7).
- Round 2 (code-reviewer on the offset cursor): clean; two doc nits fixed.

## Measurement (CI run 52608476272, PostgreSQL 17.12, `go test -race`)
Seed: heavy account 13,140 items (1,603 in the 90-day window), 150 favourites, 60 custom foods; 67,140 items in all
(50 other accounts). p50 / p95 over 40 runs, page of 20, `language=de-DE`.

| List | Page | SQL execution | `FoodList` wall clock (race) | Indexes in the plan |
| --- | --- | --- | --- | --- |
| recent | 1 | 1.78 / 1.87 ms | 7.43 / 8.09 ms | nutrition_items_user_recent, nutrition_meals_day, foods_id_owner_user_id_key, food_names_pkey |
| recent | 2 | 1.93 / 2.91 ms | 7.71 / 8.45 ms | same |
| favorites | 1 | 0.45 / 0.54 ms | 6.33 / 6.98 ms | foods_id_owner_user_id_key, food_names_pkey |
| favorites | 2 | 0.50 / 0.79 ms | 6.27 / 7.01 ms | same |
| custom | 1 | 0.30 / 0.38 ms | 3.79 / 4.44 ms | nutrition_foods_owner, foods_id_owner_user_id_key, food_names_pkey |
| custom | 2 | 0.40 / 0.46 ms | 3.73 / 4.05 ms | same |

No sequential scan of `meal_items`. `food_favorites` is read without its index at this size (one account's rows).
The rest of the wall clock is the shared selection enrichment (portions and nutrients batch) and the race detector.
No cache needed. The numbers were printed by a temporary failing commit, removed again in the next commit.

- CR4: declined: `TestContractTypesComplete` requires every model struct registered; the snapshot stays.
- SP4: kept: the window is the documented `last_used_portion` window; a re-saved meal is a new entry.
