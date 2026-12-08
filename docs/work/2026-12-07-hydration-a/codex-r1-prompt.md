You work in the git worktree you were started in (branch `feat/hydration`). Read `CLAUDE.md` and `AGENTS.md` first,
then `docs/work/2026-12-07-hydration-a/plan.md`: it is the binding design. This run writes **the contract and the
decisions only, no Go, SQL or web code**.

Rules: never write AI attribution text anywhere (no "generated with", no Co-Authored-By, no assistant or model names).
Do not commit, push or create branches; leave the changes in the working tree. Do not touch `deploy/run/config.env`,
`web/content/legal`, or any Sentry or meal-photo file. Brand rule: no other wearable brand's name.

Do:
1. `docs/API.md`:
   - A new section `### Hydration — tags, logs and the daily guide value (D390–D395; served behind the flag, not
     served yet)` under `## Endpoints`, after the Recovery-without-a-watch section and before `### Health`. Cover every
     route in the plan, in the plan's terms: the gates and their order and answers; the tag ownership rule (a scan of
     another account's sticker is a `404` exactly like an unknown tag; offer setup with `PUT`); revision/replay/409
     rules; tombstones and the `changes` feed (cursor opaque, tombstones included, values null, kept until account
     deletion); the export; the goal formula with version `1.0.0`, the breakdown fields and the **test-vector table**
     (the plan's vectors, inputs `body_mass_kg`, `sweat_ml` → `base_ml`, `goal_ml`, `fallback`) and the rounding rule
     (half away from zero; Swift `.rounded()`); where `body_mass_kg` comes from (`GET /v1/me` → `weight_kg`, today's
     value); the sweat source and `none`; the **drink factor table** with the citation; what the daily total counts
     (only RYFT's logs; never the diary's `water` nutrient; HealthKit water from other apps is added on the device, the
     server does not see it; skip own samples by `healthkit_sample_uuid`); "a guide value, not a medical
     recommendation"; the universal link `https://ryftlab.de/h/{tag_id}` (one NDEF URI record; the app generates the
     UUID; the site's fallback page reads nothing). A JSON example with a `<!-- type: model.X -->` marker for every
     shape (`HydrationTagInput`, `HydrationTag`, `HydrationTagList`, `HydrationLogInput`, `HydrationLog`,
     `HydrationLogPatch`, `HydrationChanges`, `HydrationDay`, `HydrationGoal`, `HydrationExportPage`); a tombstone
     example in `HydrationChanges`. Name the model types exactly so; R2 creates them in `internal/model/hydration.go`.
     Read how existing sections mark types and how `make check-api-doc` validates them (`scripts/`), and keep it green
     once R2 adds the types (for now it may fail only on the missing types: say so).
   - The "Screens → endpoints" table: a row for the hydration sticker / quick add.
   - The `GET /v1/config` flag table: `hydration.enabled` off (enabled, 0 %, an empty allow-list; D390, migration
     0104; not served yet), and a paragraph on what it gates, like `age.enabled`'s.
   - The error table: `hydration_tag_limit`, `hydration_conflict`, `revision_conflict` (check whether a code with that
     meaning already exists and reuse it instead) and the 404 rule for hydration (hide the feature, drop nothing local).
   - The Swift mirror section: the new types, following its conventions.
   - A changelog row at the top of `## Changelog`, dated 2026-12-07, following its format.
2. `docs/DECISIONS.md`: append D390–D395 in the file's format (title line with the date and "(M11 Hydration A, owner
   2026-12-07)"; context, decision, consequences, what the owner can reverse):
   - D390 the data model, ownership `(user_id, tag_id)`, gates matching the diary, the flag seeded off, tombstones that
     drop the values, the per-account change sequence and why (no timestamp cursor), DELETE of an unknown log id writes
     a tombstone, revive of a deleted tag, the 100-tag cap.
   - D391 the goal formula: 33 ml/kg + sweat, 2,500 ml fallback, version 1.0.0, the weight source, round half away from
     zero, a guide value. Source: the owner's formula (2026-12-07); as a plausibility check cite EFSA NDA Panel,
     "Scientific Opinion on Dietary Reference Values for water", EFSA Journal 2010;8(3):1459 (adequate total water
     intake 2.5 L/day men, 2.0 L/day women, about 80 % from drinks): 70 kg gives 2,310 ml of drinks, and 2,500 ml
     equals the men's total-water value, so the fallback errs high for most people. Say that.
   - D392 the drink factors with the Maughan et al. 2016 citation (from the plan) and why every current type is 1.0.
   - D393 the `/h/*` universal link, the static sticker page in both languages on one URL, no analytics, no tag read.
   - D394 sweat compensation: reuse of N2R's sweat estimate (rate × workout time, one shared pure function), 1.0 × the
     estimated loss (not the 1.5 L per kg of N2R's post-workout card: that is rapid rehydration, not a daily guide);
     `0` with `sweat_source: none` when the account is not N2R-enrolled, lacks the pilot or current consent.
   - D395 reserved for the build calls R2 makes; write it as "D395 — Hydration A's build calls" with a placeholder
     list R2 fills in.
3. `docs/SCORING.md`: a short "Hydration guide value (1.0.0)" section: formula, vectors' location
   (`backend/internal/hydration/testdata/goal_vectors.json`), factors, D391/D392/D394.

Return a short list of the files changed and anything in the plan you found contradicted by the code or docs.
